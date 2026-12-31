package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	. "github.com/JuxtaRYCT/wa/internal/model"
	"github.com/JuxtaRYCT/wa/internal/store"
	"go.mau.fi/util/jsontime"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var errOffline = errors.New("not connected to WhatsApp")

// Do runs one request. Everything that WhatsApp must know about needs a connection.
func (r *Real) Do(ctx context.Context, q Req) (Res, error) {
	switch q.Do {
	case "state":
		r.mu.Lock()
		defer r.mu.Unlock()
		return Res{Text: r.state.Text, ID: r.meLocked(), Names: []string{r.state.Who}}, nil
	case "relink":
		r.relink()
		return Res{}, nil
	case "setting":
		return Res{}, r.st.SetFact(q.Text, q.Who)
	case "leave_chat": // a window shows something else now
		r.mu.Lock()
		delete(r.active, q.Who)
		r.mu.Unlock()
		return Res{}, nil
	}
	if q.Do == "link_phone" {
		code, err := r.cli.PairPhone(ctx, q.Text, true, whatsmeow.PairClientChrome, "Chrome (macOS)")
		return Res{Text: code}, err
	}
	if r.cli == nil || !r.cli.IsLoggedIn() {
		if !local[q.Do] {
			return Res{}, errOffline
		}
	}
	chat, me := parse(q.Chat), r.me()
	who := parse(q.Who)
	if q.Do != "add_contact" && strings.HasPrefix(q.Do, "group") && q.Chat != "" && chat.Server != types.GroupServer {
		return Res{}, errors.New("this is not a group")
	}
	switch q.Do {
	// ---- Reading ----
	case "open":
		r.mu.Lock()
		r.active[q.Who] = q.Chat
		r.mu.Unlock()
		if KindOf(q.Chat) == Person {
			r.cli.SubscribePresence(ctx, chat)
		} else if KindOf(q.Chat) == Channel {
			r.cli.NewsletterSubscribeLiveUpdates(ctx, chat)
		}
		return Res{}, nil
	case "read":
		return Res{}, r.read(ctx, q.Chat)
	case "unread":
		r.set(chat, "marked", true)
		at, key := r.last(q.Chat)
		return Res{}, r.cli.SendAppState(ctx, appstate.BuildMarkChatAsRead(chat, false, at, key))
	case "played":
		m, err := r.need(q)
		if err != nil {
			return Res{}, err
		}
		return Res{}, r.cli.MarkRead(ctx, []string{q.ID}, time.Now(), parse(m.KeyChat), parse(m.KeyBy), types.ReceiptTypePlayed)
	case "typing":
		state, media := types.ChatPresenceComposing, types.ChatPresenceMediaText
		if q.Text == "recording" {
			media = types.ChatPresenceMediaAudio
		} else if q.Text == "" {
			state = types.ChatPresencePaused
		}
		return Res{}, r.cli.SendChatPresence(ctx, chat, state, media)
	case "presence":
		r.mu.Lock()
		r.online = q.On
		r.mu.Unlock()
		r.presence(q.On)
		return Res{}, nil
	case "older":
		return r.older(ctx, q.Chat)
	case "download":
		path, err := r.download(ctx, q.Chat, q.ID)
		return Res{Text: path}, err
	case "avatar":
		path, err := r.avatar(ctx, q.Who, q.On)
		return Res{Text: path}, err

	// ---- Writing ----
	case "text":
		m := &waE2E.ExtendedTextMessage{Text: &q.Text}
		if q.Options["preview"] != "no" {
			r.preview(ctx, m)
		}
		return r.post(ctx, q, &waE2E.Message{ExtendedTextMessage: m}, "")
	case "file":
		p, err := prepare(ctx, q.Path, q.Options["kind"], q.Options["hd"] == "yes")
		if err != nil {
			return Res{}, err
		}
		if p.kind == "sticker" {
			r.keepSticker(p, true)
		}
		m, handle, err := r.upload(ctx, q.Chat, p, q.Text, q.Options["once"] == "yes")
		if err != nil {
			return Res{}, err
		}
		return r.post(ctx, q, m, handle)
	case "sticker":
		var raw []byte
		r.st.DB.QueryRow(`SELECT raw FROM stickers WHERE hash = ?`, q.ID).Scan(&raw)
		m := &waE2E.Message{}
		if proto.Unmarshal(raw, m); m.GetStickerMessage() == nil {
			return Res{}, errors.New("this sticker is gone")
		}
		m = &waE2E.Message{StickerMessage: m.StickerMessage}
		m.StickerMessage.ContextInfo = nil
		r.st.DB.Exec(`UPDATE stickers SET used = ? WHERE hash = ?`, now(), q.ID)
		return r.post(ctx, q, m, "")
	case "sticker_favorite":
		return Res{}, r.favorite(ctx, q.ID, q.On)
	case "sticker_get": // the picture of a sticker that is only known by name
		return r.stickerFile(ctx, q.ID)
	case "sticker_pack":
		return r.stickerPack(ctx, q.Text)
	case "place":
		lat, e1 := strconv.ParseFloat(strings.TrimSpace(q.Options["lat"]), 64)
		lon, e2 := strconv.ParseFloat(strings.TrimSpace(q.Options["lon"]), 64)
		if e1 != nil || e2 != nil || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			return Res{}, errors.New("latitude and longitude look like 48.39 and -4.49")
		}
		m := &waE2E.LocationMessage{DegreesLatitude: &lat, DegreesLongitude: &lon}
		if q.Text != "" {
			m.Name = &q.Text
		}
		if a := q.Options["address"]; a != "" {
			m.Address = &a
		}
		return r.post(ctx, q, &waE2E.Message{LocationMessage: m}, "")
	case "contact":
		var cards []*waE2E.ContactMessage
		people := r.st.People()
		for _, j := range q.People {
			c := people[j]
			c.JID = j
			cards = append(cards, &waE2E.ContactMessage{DisplayName: proto.String(strings.TrimPrefix(c.Name(), "~")), Vcard: proto.String(vcard(c))})
		}
		if len(cards) == 1 {
			return r.post(ctx, Req{Chat: q.Chat, Quote: q.Quote, From: q.From}, &waE2E.Message{ContactMessage: cards[0]}, "")
		}
		return r.post(ctx, Req{Chat: q.Chat, Quote: q.Quote, From: q.From}, &waE2E.Message{ContactsArrayMessage: &waE2E.ContactsArrayMessage{DisplayName: proto.String(fmt.Sprintf("%d contacts", len(cards))), Contacts: cards}}, "")
	case "poll":
		if q.Text == "" || len(q.IDs) < 2 || len(q.IDs) > 12 {
			return Res{}, errors.New("a poll needs a question and 2 to 12 answers")
		}
		n := 1
		if q.On {
			n = 0
		}
		return r.post(ctx, q, r.cli.BuildPollCreation(q.Text, q.IDs, n), "")
	case "vote":
		m, err := r.need(q)
		if err != nil {
			return Res{}, err
		}
		vote, err := r.cli.BuildPollVote(ctx, r.info(m), q.IDs)
		if err != nil {
			return Res{}, err
		}
		if _, err = r.cli.SendMessage(ctx, parse(m.KeyChat), vote); err == nil {
			r.st.Batch(func(tx store.Tx) error { store.SetVote(tx, q.Chat, q.ID, me, q.IDs, now()); return nil })
			r.send(News{Kind: "chat", Chat: q.Chat, ID: q.ID})
		}
		return Res{}, err
	case "event":
		from, _ := strconv.ParseInt(q.Options["from"], 10, 64)
		to, _ := strconv.ParseInt(q.Options["to"], 10, 64)
		if q.Text == "" || from == 0 {
			return Res{}, errors.New("an event needs a name and a time")
		}
		e := &waE2E.EventMessage{Name: &q.Text, StartTime: &from, ExtraGuestsAllowed: proto.Bool(q.On), IsCanceled: proto.Bool(false)}
		if to > 0 {
			e.EndTime = &to
		}
		if t := q.Options["about"]; t != "" {
			e.Description = &t
		}
		if t := q.Options["place"]; t != "" {
			e.Location = &waE2E.LocationMessage{Name: &t}
		}
		if t := q.Options["link"]; t != "" {
			e.JoinLink = &t
		}
		return r.post(ctx, q, &waE2E.Message{EventMessage: e, MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: random(32)}}, "")
	case "answer_event":
		return Res{}, r.answerEvent(ctx, q)
	case "react":
		m, err := r.need(q)
		if err != nil {
			return Res{}, err
		}
		if KindOf(q.Chat) == Channel {
			err = r.cli.NewsletterSendReaction(ctx, chat, m.ServerID, q.Text, "")
		} else if q.Chat == StatusChat { // a heart for a status goes to its author
			_, err = r.cli.SendMessage(ctx, parse(m.Sender), &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: r.key(m), Text: &q.Text, SenderTimestampMS: proto.Int64(time.Now().UnixMilli())}})
		} else {
			_, err = r.cli.SendMessage(ctx, parse(m.KeyChat), r.cli.BuildReaction(parse(m.KeyChat), parse(m.KeyBy), m.ID, q.Text))
		}
		if err == nil {
			r.st.Batch(func(tx store.Tx) error { store.SetReaction(tx, q.Chat, q.ID, me, q.Text, now()); return nil })
			r.send(News{Kind: "chat", Chat: q.Chat, ID: q.ID})
		}
		return Res{}, err
	case "edit":
		return Res{}, r.rewriteMine(ctx, q)
	case "revoke":
		m, err := r.need(q)
		if err != nil {
			return Res{}, err
		}
		by := types.EmptyJID
		if !m.Mine {
			by = parse(m.KeyBy) // as an admin
		}
		if _, err = r.cli.SendMessage(ctx, parse(m.KeyChat), r.cli.BuildRevoke(parse(m.KeyChat), by, m.ID)); err != nil {
			return Res{}, err
		}
		r.edit(q.Chat, q.ID, func(o *Msg) {
			*o = Msg{Chat: o.Chat, ID: o.ID, Sender: o.Sender, Mine: o.Mine, At: o.At, Kind: "gone", State: o.State, KeyChat: o.KeyChat, KeyBy: o.KeyBy}
		})
		r.send(News{Kind: "chat", Chat: q.Chat, ID: q.ID})
		return Res{}, nil
	case "delete":
		for _, id := range q.IDs {
			if m := r.st.Message(q.Chat, id); m != nil && m.Kind != "system" && m.State != Failed {
				if err := r.cli.SendAppState(ctx, deleteForMe(m)); err != nil {
					return Res{}, err
				}
			}
			r.st.Delete(q.Chat, id)
		}
		r.send(News{Kind: "chat", Chat: q.Chat})
		return Res{}, nil
	case "star":
		for _, id := range q.IDs {
			m := r.st.Message(q.Chat, id)
			if m == nil {
				continue
			}
			if err := r.cli.SendAppState(ctx, appstate.BuildStar(parse(m.KeyChat), parse(m.KeyBy), id, m.Mine, q.On)); err != nil {
				return Res{}, err
			}
			r.edit(q.Chat, id, func(o *Msg) { o.Starred = q.On })
		}
		r.send(News{Kind: "chat", Chat: q.Chat})
		return Res{}, nil
	case "pin_message":
		m, err := r.need(q)
		if err != nil {
			return Res{}, err
		}
		kind, until := waE2E.PinInChatMessage_PIN_FOR_ALL, now()+q.N
		if !q.On {
			kind, until = waE2E.PinInChatMessage_UNPIN_FOR_ALL, 0
		}
		_, err = r.cli.SendMessage(ctx, parse(m.KeyChat), &waE2E.Message{PinInChatMessage: &waE2E.PinInChatMessage{Key: r.key(m), Type: &kind, SenderTimestampMS: proto.Int64(time.Now().UnixMilli())},
			MessageContextInfo: &waE2E.MessageContextInfo{MessageAddOnDurationInSecs: proto.Uint32(uint32(q.N))}})
		if err == nil {
			r.st.Batch(func(tx store.Tx) error { store.SetPin(tx, q.Chat, q.ID, until); return nil })
			r.send(News{Kind: "chat", Chat: q.Chat, ID: q.ID})
		}
		return Res{}, err
	case "keep":
		m, err := r.need(q)
		if err != nil {
			return Res{}, err
		}
		kind := waE2E.KeepType_KEEP_FOR_ALL
		if !q.On {
			kind = waE2E.KeepType_UNDO_KEEP_FOR_ALL
		}
		if _, err = r.cli.SendMessage(ctx, parse(m.KeyChat), &waE2E.Message{KeepInChatMessage: &waE2E.KeepInChatMessage{Key: r.key(m), KeepType: &kind, TimestampMS: proto.Int64(time.Now().UnixMilli())}}); err == nil {
			r.edit(q.Chat, q.ID, func(o *Msg) {
				if o.Kept = q.On; q.On {
					o.Expires = 0
				}
			})
			r.send(News{Kind: "chat", Chat: q.Chat, ID: q.ID})
		}
		return Res{}, err
	case "forward":
		return Res{}, r.forward(ctx, q)
	case "retry":
		return Res{}, r.again(ctx, q)

	// ---- Chats ----
	case "pin":
		if err := r.cli.SendAppState(ctx, appstate.BuildPin(chat, q.On)); err != nil {
			return Res{}, err
		}
		n := int64(0)
		if q.On {
			n = time.Now().UnixMilli()
		}
		r.set(chat, "pinned", n)
	case "mute":
		if KindOf(q.Chat) == Channel {
			if err := r.cli.NewsletterToggleMute(ctx, chat, q.N != 0); err != nil {
				return Res{}, err
			}
		} else if err := r.cli.SendAppState(ctx, appstate.BuildMute(chat, q.N != 0, time.Duration(max(q.N, 0))*time.Second)); err != nil {
			return Res{}, err
		}
		n := q.N
		if n > 0 {
			n += now()
		}
		r.set(chat, "muted", n)
	case "archive":
		at, key := r.last(q.Chat)
		if err := r.cli.SendAppState(ctx, appstate.BuildArchive(chat, q.On, at, key)); err != nil {
			return Res{}, err
		}
		if r.set(chat, "archived", q.On); q.On {
			r.set(chat, "pinned", 0)
		}
	case "lock":
		if err := r.cli.SendAppState(ctx, appstate.PatchInfo{Type: appstate.WAPatchRegularLow, Mutations: []appstate.MutationInfo{{Index: []string{appstate.IndexLock, q.Chat}, Version: 7, Value: &waSyncAction.SyncActionValue{LockChatAction: &waSyncAction.LockChatAction{Locked: &q.On}}}}}); err != nil {
			return Res{}, err
		}
		r.set(chat, "locked", q.On)
	case "clear":
		at, key := r.last(q.Chat)
		stars := "1"
		if q.On { // keep the starred ones
			stars = "0"
		}
		rng := &waSyncAction.SyncActionMessageRange{LastMessageTimestamp: proto.Int64(at.Unix())}
		if key != nil {
			rng.Messages = []*waSyncAction.SyncActionMessage{{Key: key, Timestamp: proto.Int64(at.Unix())}}
		}
		if err := r.cli.SendAppState(ctx, appstate.PatchInfo{Type: appstate.WAPatchRegularHigh, Mutations: []appstate.MutationInfo{{Index: []string{"clearChat", q.Chat, stars, "0"}, Version: 6, Value: &waSyncAction.SyncActionValue{ClearChatAction: &waSyncAction.ClearChatAction{MessageRange: rng}}}}}); err != nil {
			return Res{}, err
		}
		r.st.Clear(q.Chat, q.On, 0)
		r.send(News{Kind: "chat", Chat: q.Chat})
	case "delete_chat":
		at, key := r.last(q.Chat)
		if err := r.cli.SendAppState(ctx, appstate.BuildDeleteChat(chat, at, key, true)); err != nil {
			return Res{}, err
		}
		r.st.DeleteChat(q.Chat)
	case "timer":
		if err := r.cli.SetDisappearingTimer(ctx, chat, time.Duration(q.N)*time.Second, time.Now()); err != nil {
			return Res{}, err
		}
		r.set(chat, "timer", q.N)
		r.set(chat, "timer_set", now())
		if chat.Server != types.GroupServer {
			r.system(q.Chat, r.cli.GenerateMessageID(), now(), r.timerText(me, uint32(q.N)))
		}
	case "label":
		if err := r.cli.SendAppState(ctx, appstate.BuildLabelChat(chat, q.ID, q.On)); err != nil {
			return Res{}, err
		}
		r.st.PutLabel(q.ID, q.Chat, "", q.On)
	case "label_message":
		if err := r.cli.SendAppState(ctx, appstate.BuildLabelMessage(chat, q.ID, q.IDs[0], q.On)); err != nil {
			return Res{}, err
		}
		r.st.PutLabel(q.ID, q.Chat, q.IDs[0], q.On)
	case "label_edit":
		id := q.ID
		if id == "" {
			top := 0
			for _, l := range r.st.Labels() {
				n, _ := strconv.Atoi(l.ID)
				top = max(top, n)
			}
			id = strconv.Itoa(top + 1)
		}
		if err := r.cli.SendAppState(ctx, appstate.BuildLabelEdit(id, q.Text, int32(q.N), q.On)); err != nil {
			return Res{}, err
		}
		r.st.SetLabel(Label{ID: id, Name: q.Text, Color: int(q.N)}, q.On)

	// ---- People ----
	case "check":
		digits := onlyDigits(q.Text)
		if len(digits) < 7 {
			return Res{}, errors.New("write the number with the country code, like +91 98765 43210")
		}
		found, err := r.cli.IsOnWhatsApp(ctx, []string{"+" + digits})
		if err != nil {
			return Res{}, err
		}
		if len(found) == 0 || !found[0].IsIn {
			return Res{}, errors.New("+" + digits + " is not on WhatsApp")
		}
		return Res{ID: r.canon(found[0].JID)}, nil
	case "add_contact":
		first, _, _ := strings.Cut(q.Text, " ")
		value := &waSyncAction.ContactAction{FullName: &q.Text, FirstName: &first, SaveOnPrimaryAddressbook: proto.Bool(true)}
		if lid, err := r.cli.Store.LIDs.GetLIDForPN(ctx, who); err == nil && !lid.IsEmpty() {
			value.LidJID = proto.String(lid.String())
		}
		if err := r.cli.SendAppState(ctx, appstate.PatchInfo{Type: appstate.WAPatchCriticalUnblockLow, Mutations: []appstate.MutationInfo{{Index: []string{"contact", q.Who}, Version: 2, Value: &waSyncAction.SyncActionValue{ContactAction: value}}}}); err != nil {
			return Res{}, err
		}
		r.person(Contact{JID: q.Who, Full: q.Text, First: first})
	case "person":
		return r.about(ctx, q.Who)
	case "block":
		action := events.BlocklistChangeActionUnblock
		if q.On {
			action = events.BlocklistChangeActionBlock
		}
		if _, err := r.cli.UpdateBlocklist(ctx, who, action, ""); err != nil {
			return Res{}, err
		}
		r.blocked()
	case "quiet":
		if err := r.cli.SendAppState(ctx, appstate.PatchInfo{Type: appstate.WAPatchRegularHigh, Mutations: []appstate.MutationInfo{{Index: []string{"userStatusMute", q.Who}, Version: 7, Value: &waSyncAction.SyncActionValue{UserStatusMuteAction: &waSyncAction.UserStatusMuteAction{Muted: &q.On}}}}}); err != nil {
			return Res{}, err
		}
		r.st.SetQuiet(q.Who, q.On)

	// ---- Groups and communities ----
	case "group":
		g, err := r.refreshGroup(chat)
		return Res{Group: g}, err
	case "group_create", "community_create":
		n := whatsmeow.ReqCreateGroup{Name: q.Text, Participants: r.keysOf("", q.People)}
		n.IsParent = q.Do == "community_create"
		if q.Chat != "" {
			n.LinkedParentJID = chat
		}
		g, err := r.cli.CreateGroup(ctx, n)
		if err != nil {
			return Res{}, err
		}
		info := r.group(g)
		r.st.Batch(func(tx store.Tx) error {
			store.SetGroup(tx, info)
			store.Touch(tx, info.JID, info.Name, now())
			return nil
		})
		if about := q.Options["about"]; about != "" {
			r.cli.SetGroupTopic(ctx, g.JID, "", "", about)
		}
		if q.Path != "" {
			if err := r.groupPhoto(ctx, g.JID, q.Path); err != nil {
				r.send(News{Kind: "toast", Text: "The picture did not work: " + err.Error()})
			}
		}
		r.send(News{Kind: "chats"})
		return Res{ID: info.JID, Group: info}, nil
	case "group_add", "group_remove", "group_promote", "group_demote":
		change := map[string]whatsmeow.ParticipantChange{"group_add": whatsmeow.ParticipantChangeAdd, "group_remove": whatsmeow.ParticipantChangeRemove, "group_promote": whatsmeow.ParticipantChangePromote, "group_demote": whatsmeow.ParticipantChangeDemote}[q.Do]
		done, err := r.cli.UpdateGroupParticipants(ctx, chat, r.keysOf(q.Chat, q.People), change)
		if err != nil {
			return Res{}, err
		}
		var res Res
		for _, p := range done {
			if p.Error == 0 {
				continue
			}
			j := r.canon(p.JID)
			if !p.PhoneNumber.IsEmpty() {
				j = r.canon(p.PhoneNumber)
			}
			res.Names = append(res.Names, r.name(j))
			if p.AddRequest != nil { // they only allow contacts to add them: send an invitation
				name := ""
				if g := r.st.Group(q.Chat); g != nil {
					name = g.Name
				}
				r.post(ctx, Req{Chat: j}, &waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{GroupJID: &q.Chat, InviteCode: &p.AddRequest.Code, InviteExpiration: proto.Int64(p.AddRequest.Expiration.Unix()), GroupName: &name, Caption: proto.String("Invitation to join my WhatsApp group")}}, "")
				res.Text = "invited"
			}
		}
		r.refreshGroup(chat)
		return res, nil
	case "group_leave":
		if err := r.cli.LeaveGroup(ctx, chat); err != nil {
			return Res{}, err
		}
		r.set(chat, "left", true)
	case "group_name":
		return Res{}, r.then(chat, r.cli.SetGroupName(ctx, chat, q.Text))
	case "group_about":
		return Res{}, r.then(chat, r.cli.SetGroupTopic(ctx, chat, "", "", q.Text))
	case "group_photo":
		return Res{}, r.groupPhoto(ctx, chat, q.Path)
	case "group_locked":
		return Res{}, r.then(chat, r.cli.SetGroupLocked(ctx, chat, q.On))
	case "group_announce":
		return Res{}, r.then(chat, r.cli.SetGroupAnnounce(ctx, chat, q.On))
	case "group_approval":
		return Res{}, r.then(chat, r.cli.SetGroupJoinApprovalMode(ctx, chat, q.On))
	case "group_admins_add":
		mode := types.GroupMemberAddModeAllMember
		if q.On {
			mode = types.GroupMemberAddModeAdmin
		}
		return Res{}, r.then(chat, r.cli.SetGroupMemberAddMode(ctx, chat, mode))
	case "group_link":
		link, err := r.cli.GetGroupInviteLink(ctx, chat, q.On)
		return Res{Text: link}, err
	case "group_requests":
		all, err := r.cli.GetGroupRequestParticipants(ctx, chat)
		var res Res
		for _, p := range all {
			res.Names = append(res.Names, r.canon(p.JID))
		}
		return res, err
	case "group_answer":
		action := whatsmeow.ParticipantChangeReject
		if q.On {
			action = whatsmeow.ParticipantChangeApprove
		}
		var all []types.JID
		for _, j := range q.People {
			p := parse(j)
			if lid, err := r.cli.Store.LIDs.GetLIDForPN(ctx, p); err == nil && !lid.IsEmpty() {
				p = lid
			}
			all = append(all, p)
		}
		_, err := r.cli.UpdateGroupRequestParticipants(ctx, chat, all, action)
		return Res{}, r.then(chat, err)
	case "peek": // a group or channel behind a link
		if strings.Contains(q.Text, "whatsapp.com/channel/") {
			c, err := r.cli.GetNewsletterInfoWithInvite(ctx, q.Text)
			if err != nil {
				return Res{}, err
			}
			return Res{Info: r.channel(c)}, nil
		}
		g, err := r.cli.GetGroupInfoFromLink(ctx, q.Text)
		if err != nil {
			return Res{}, err
		}
		info := r.group(g)
		info.Members = info.Members[:min(len(info.Members), g.ParticipantCount)]
		return Res{Group: info, Text: strconv.Itoa(max(g.ParticipantCount, len(info.Members)))}, nil
	case "join":
		if strings.Contains(q.Text, "whatsapp.com/channel/") {
			c, err := r.cli.GetNewsletterInfoWithInvite(ctx, q.Text)
			if err != nil {
				return Res{}, err
			}
			return r.Do(ctx, Req{Do: "channel_follow", Chat: c.ID.String()})
		}
		j, err := r.cli.JoinGroupWithLink(ctx, q.Text)
		if err == nil {
			r.refreshGroup(j)
			r.st.Batch(func(tx store.Tx) error { store.Touch(tx, j.String(), "", now()); return nil })
		}
		return Res{ID: j.String()}, err
	case "accept":
		m, err := r.need(q)
		if err != nil {
			return Res{}, err
		}
		if m.Invite == nil || m.Invite.Channel {
			return Res{}, errors.New("this can only be accepted on your phone")
		}
		if err = r.cli.JoinGroupWithInvite(ctx, parse(m.Invite.Group), parse(m.KeyBy), m.Invite.Code, m.Invite.Expires); err == nil {
			r.refreshGroup(parse(m.Invite.Group))
		}
		return Res{ID: m.Invite.Group}, err
	case "community_groups":
		subs, err := r.cli.GetSubGroups(ctx, chat)
		var res Res
		for _, s := range subs {
			res.Names = append(res.Names, s.JID.String()+"\t"+s.Name)
		}
		return res, err
	case "community_link":
		if q.On {
			return Res{}, r.then(who, r.cli.LinkGroup(ctx, chat, who))
		}
		return Res{}, r.then(who, r.cli.UnlinkGroup(ctx, chat, who))

	// ---- Channels ----
	case "channel_follow":
		if err := r.cli.FollowNewsletter(ctx, chat); err != nil {
			return Res{}, err
		}
		if c, err := r.cli.GetNewsletterInfo(ctx, chat); err == nil {
			if c.ViewerMeta == nil || c.ViewerMeta.Role == types.NewsletterRoleGuest {
				c.ViewerMeta = &types.NewsletterViewerMetadata{Role: types.NewsletterRoleSubscriber, Mute: types.NewsletterMuteOn}
			}
			r.channel(c)
		}
		r.set(chat, "left", false)
		return Res{ID: q.Chat}, nil
	case "channel_unfollow":
		if err := r.cli.UnfollowNewsletter(ctx, chat); err != nil {
			return Res{}, err
		}
		r.st.DeleteChat(q.Chat)
	case "channel_create":
		p := whatsmeow.CreateNewsletterParams{Name: q.Text, Description: q.Options["about"]}
		if q.Path != "" {
			photo, err := square(ctx, q.Path)
			if err != nil {
				return Res{}, err
			}
			p.Picture = photo
		}
		c, err := r.cli.CreateNewsletter(ctx, p)
		if err != nil {
			return Res{}, err
		}
		return Res{ID: c.ID.String(), Info: r.channel(c)}, nil

	// ---- Status ----
	case "status_text":
		font := waE2E.ExtendedTextMessage_FontType(q.N >> 32)
		return r.post(ctx, Req{Do: "text", Chat: StatusChat, Text: q.Text}, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: &q.Text, BackgroundArgb: proto.Uint32(uint32(q.N)), TextArgb: proto.Uint32(0xffffffff), Font: &font}}, "")
	case "status_seen":
		m := r.st.Message(StatusChat, q.ID)
		if m == nil || m.Mine {
			return Res{}, nil
		}
		r.st.SeeStatus(q.ID)
		return Res{}, r.cli.MarkRead(ctx, []string{q.ID}, time.Now(), types.StatusBroadcastJID, parse(m.KeyBy))
	case "status_privacy":
		all, err := r.cli.GetStatusPrivacy(ctx)
		var res Res
		for _, p := range all {
			if p.IsDefault {
				res.Text = string(p.Type)
				for _, j := range p.List {
					res.Names = append(res.Names, r.canon(j))
				}
			}
		}
		return res, err

	// ---- You ----
	case "profile_name":
		if err := r.cli.SendAppState(ctx, appstate.BuildSettingPushName(q.Text)); err != nil {
			return Res{}, err
		}
		r.cli.Store.PushName = q.Text
		r.st.SetFact("name", q.Text)
	case "profile_about":
		in := types.SetStatusInput{Text: &q.Text, Duration: jsontime.S(time.Duration(q.N) * time.Second)}
		if err := r.cli.SetStatusMessage(ctx, in); err != nil {
			return Res{}, err
		}
		r.st.SetFact("about", q.Text)
	case "profile_photo":
		photo := []byte(nil)
		if q.Path != "" {
			var err error
			if photo, err = square(ctx, q.Path); err != nil {
				return Res{}, err
			}
		}
		if _, err := r.cli.SetGroupPhoto(ctx, types.EmptyJID, photo); err != nil {
			return Res{}, err
		}
		os.Remove(r.avatarPath(me))
		r.send(News{Kind: "avatar", Who: me})
	case "contact_link":
		link, err := r.cli.GetContactQRLink(ctx, q.On)
		return Res{Text: link}, err
	case "resolve_link":
		t, err := r.cli.ResolveContactQRLink(ctx, q.Text)
		if err != nil {
			return Res{}, err
		}
		r.person(Contact{JID: r.canon(t.JID), Push: t.PushName})
		return Res{ID: r.canon(t.JID), Text: t.PushName}, nil
	case "privacy":
		p, err := r.cli.TryFetchPrivacySettings(ctx, true)
		if err != nil {
			return Res{}, err
		}
		return Res{Names: []string{"last=" + string(p.LastSeen), "online=" + string(p.Online), "profile=" + string(p.Profile), "status=" + string(p.Status), "readreceipts=" + string(p.ReadReceipts), "groupadd=" + string(p.GroupAdd), "calladd=" + string(p.CallAdd), "messages=" + string(p.Messages), "defense=" + string(p.Defense)}}, nil
	case "set_privacy":
		_, err := r.cli.SetPrivacySetting(ctx, types.PrivacySettingType(q.Text), types.PrivacySetting(q.Who))
		return Res{}, err
	case "default_timer":
		return Res{}, r.cli.SetDefaultDisappearingTimer(ctx, time.Duration(q.N)*time.Second)
	case "keep_archived":
		if err := r.cli.SendAppState(ctx, appstate.PatchInfo{Type: appstate.WAPatchRegularLow, Mutations: []appstate.MutationInfo{{Index: []string{"setting_unarchiveChats"}, Version: 4, Value: &waSyncAction.SyncActionValue{UnarchiveChatsSetting: &waSyncAction.UnarchiveChatsSetting{UnarchiveChats: proto.Bool(!q.On)}}}}}); err != nil {
			return Res{}, err
		}
		r.st.SetFact("keep_archived", map[bool]string{true: "1", false: "0"}[q.On])
	case "reject_call":
		r.mu.Lock()
		from := r.calls[q.ID]
		r.mu.Unlock()
		if from.IsEmpty() {
			return Res{}, errors.New("this call is over")
		}
		err := r.cli.RejectCall(ctx, from, q.ID)
		r.callEnd(q.ID, "declined")
		return Res{}, err
	case "logout":
		if err := r.cli.Logout(ctx); err != nil {
			return Res{}, err
		}
		go r.relink()
	default:
		return Res{}, errors.New("unknown request: " + q.Do)
	}
	r.send(News{Kind: "chats"})
	return Res{}, nil
}

// These work without a connection.
var local = map[string]bool{"person": true}

func onlyDigits(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= '0' && c <= '9' {
			return c
		}
		return -1
	}, s)
}
func random(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

func (r *Real) presence(on bool) {
	if r.cli.Store.PushName == "" {
		return
	}
	state := types.PresenceUnavailable
	if on && r.st.Fact("invisible") != "1" {
		state = types.PresenceAvailable
	}
	r.cli.SendPresence(r.ctx, state)
}

func (r *Real) then(group types.JID, err error) error {
	if err == nil {
		r.refreshGroup(group)
	}
	return err
}

func (r *Real) need(q Req) (*Msg, error) {
	if m := r.st.Message(q.Chat, q.ID); m != nil {
		if m.KeyChat == "" {
			m.KeyChat = m.Chat
		}
		if m.KeyBy == "" {
			m.KeyBy = m.Sender
		}
		return m, nil
	}
	return nil, errors.New("this message is not here any more")
}

func (r *Real) info(m *Msg) *types.MessageInfo {
	return &types.MessageInfo{ID: m.ID, ServerID: m.ServerID, Timestamp: time.Unix(m.At, 0), MessageSource: types.MessageSource{Chat: parse(m.KeyChat), Sender: parse(m.KeyBy), IsFromMe: m.Mine, IsGroup: KindOf(m.Chat) == Group}}
}
func (r *Real) key(m *Msg) *waCommon.MessageKey {
	by := parse(m.KeyBy)
	if m.Mine {
		by = types.EmptyJID
	}
	k := r.cli.BuildMessageKey(parse(m.KeyChat), by, m.ID)
	return k
}

// last returns time and key of the newest message, which WhatsApp wants with some changes.
func (r *Real) last(chat string) (time.Time, *waCommon.MessageKey) {
	for _, m := range r.st.Unread(chat, 1) {
		if l := r.st.Last(chat); l != nil && l.Kind != "system" {
			m = l
		}
		if m.KeyChat == "" {
			m.KeyChat, m.KeyBy = m.Chat, m.Sender
		}
		return time.Unix(m.At, 0), r.key(m)
	}
	return time.Now(), nil
}

// keysOf turns people into the addresses that a group uses for them.
func (r *Real) keysOf(group string, people []string) []types.JID {
	known := map[string]string{}
	if g := r.st.Group(group); g != nil {
		for _, m := range g.Members {
			known[m.JID] = m.Key
		}
	}
	var out []types.JID
	for _, j := range people {
		if k := known[j]; k != "" {
			j = k
		}
		out = append(out, parse(j))
	}
	return out
}

// read tells the others that you have read everything in a chat.
func (r *Real) read(ctx context.Context, chat string) error {
	var unread int
	var marked bool
	r.st.Get(chat, "unread", &unread)
	r.st.Get(chat, "marked", &marked)
	if unread == 0 && !marked {
		return nil
	}
	at, key := r.last(chat)
	r.st.Batch(func(tx store.Tx) error {
		store.ReadUpTo(tx, chat, at.Unix())
		store.Set(tx, chat, "unread", 0)
		store.Set(tx, chat, "mentioned", false)
		return store.Set(tx, chat, "marked", false)
	})
	r.send(News{Kind: "chats"})
	if KindOf(chat) == Channel {
		var ids []types.MessageServerID
		for _, m := range r.st.Unread(chat, min(unread, 50)) {
			ids = append(ids, m.ServerID)
		}
		return r.cli.NewsletterMarkViewed(ctx, parse(chat), ids)
	}
	groups := map[string][]*Msg{}
	for _, m := range r.st.Unread(chat, unread) {
		groups[m.KeyBy] = append(groups[m.KeyBy], m)
	}
	for by, all := range groups {
		var ids []string
		for _, m := range all {
			ids = append(ids, m.ID)
		}
		if err := r.cli.MarkRead(ctx, ids, time.Now(), parse(all[0].KeyChat), parse(by)); err != nil {
			return err
		}
	}
	if !marked && len(groups) > 0 { // the receipts already say it to your other devices
		return nil
	}
	return r.cli.SendAppState(ctx, appstate.BuildMarkChatAsRead(parse(chat), true, at, key))
}

// older asks for messages from before the first one that is here.
func (r *Real) older(ctx context.Context, chat string) (Res, error) {
	if KindOf(chat) == Channel {
		p := &whatsmeow.GetNewsletterMessagesParams{Count: 50}
		var first int
		if r.st.DB.QueryRow(`SELECT min(json_extract(body, '$.ServerID')) FROM messages WHERE chat = ?`, chat).Scan(&first) == nil {
			p.Before = first
		}
		all, err := r.cli.GetNewsletterMessages(ctx, parse(chat), p)
		if err != nil {
			return Res{}, err
		}
		r.channelMessages(parse(chat), all)
		return Res{Text: strconv.Itoa(len(all))}, nil
	}
	var id string
	if r.st.DB.QueryRow(`SELECT id FROM messages WHERE chat = ? AND kind != 'system' ORDER BY at, n LIMIT 1`, chat).Scan(&id) != nil {
		return Res{}, nil
	}
	m, err := r.need(Req{Chat: chat, ID: id})
	if err != nil {
		return Res{}, err
	}
	_, err = r.cli.SendPeerMessage(ctx, r.cli.BuildHistorySyncRequest(r.info(m), 50))
	return Res{Text: "asked"}, err
}

// ---- Sending ----

func setContext(m *waE2E.Message, c *waE2E.ContextInfo) {
	inner, _ := unwrap(m)
	switch {
	case inner.ExtendedTextMessage != nil:
		inner.ExtendedTextMessage.ContextInfo = c
	case inner.ImageMessage != nil:
		inner.ImageMessage.ContextInfo = c
	case inner.VideoMessage != nil:
		inner.VideoMessage.ContextInfo = c
	case inner.PtvMessage != nil:
		inner.PtvMessage.ContextInfo = c
	case inner.AudioMessage != nil:
		inner.AudioMessage.ContextInfo = c
	case inner.DocumentMessage != nil:
		inner.DocumentMessage.ContextInfo = c
	case inner.StickerMessage != nil:
		inner.StickerMessage.ContextInfo = c
	case inner.LocationMessage != nil:
		inner.LocationMessage.ContextInfo = c
	case inner.ContactMessage != nil:
		inner.ContactMessage.ContextInfo = c
	case inner.ContactsArrayMessage != nil:
		inner.ContactsArrayMessage.ContextInfo = c
	case inner.PollCreationMessage != nil:
		inner.PollCreationMessage.ContextInfo = c
	case inner.PollCreationMessageV3 != nil:
		inner.PollCreationMessageV3.ContextInfo = c
	case inner.EventMessage != nil:
		inner.EventMessage.ContextInfo = c
	case inner.GroupInviteMessage != nil:
		inner.GroupInviteMessage.ContextInfo = c
	}
}

// post adds what every message can have (an answer, mentions, a timer), shows it at once
// and sends it.
func (r *Real) post(ctx context.Context, q Req, m *waE2E.Message, handle string) (Res, error) {
	c := &waE2E.ContextInfo{}
	if q.Quote != "" {
		from := q.From
		if from == "" {
			from = q.Chat
		}
		if o, err := r.need(Req{Chat: from, ID: q.Quote}); err == nil {
			var raw waE2E.Message
			proto.Unmarshal(r.st.Raw(from, q.Quote), &raw)
			inner, _ := unwrap(&raw)
			inner = proto.Clone(inner).(*waE2E.Message)
			setContext(inner, nil)
			inner.MessageContextInfo = nil
			c.StanzaID, c.Participant, c.QuotedMessage = &o.ID, proto.String(o.KeyBy), inner
			if from != q.Chat {
				c.RemoteJID = &o.KeyChat
			}
		}
	}
	if len(q.People) > 0 {
		for i, k := range r.keysOf(q.Chat, q.People) {
			c.MentionedJID = append(c.MentionedJID, k.String())
			if m.ExtendedTextMessage != nil {
				m.ExtendedTextMessage.Text = proto.String(strings.ReplaceAll(m.ExtendedTextMessage.GetText(), "@"+user(q.People[i]), "@"+k.User))
			}
		}
	}
	if score, _ := strconv.Atoi(q.Options["forwarded"]); score > 0 {
		c.IsForwarded, c.ForwardingScore = proto.Bool(true), proto.Uint32(uint32(score))
	}
	var timer uint32
	var set int64
	r.st.Get(q.Chat, "timer", &timer)
	r.st.Get(q.Chat, "timer_set", &set)
	if timer > 0 {
		c.Expiration, c.EphemeralSettingTimestamp = &timer, &set
	}
	if proto.Size(c) > 0 {
		setContext(m, c)
	}
	return r.deliver(ctx, q.Chat, r.cli.GenerateMessageID(), m, handle)
}

func (r *Real) deliver(ctx context.Context, chat, id string, m *waE2E.Message, handle string) (Res, error) {
	to := parse(chat)
	mine := &Msg{Chat: chat, ID: id, Sender: r.me(), Mine: true, At: now(), KeyChat: chat, KeyBy: r.me(), State: Waiting}
	raw, _ := proto.Marshal(m)
	if r.fill(mine, m) {
		if chat == StatusChat {
			mine.Expires = mine.At + 86400
		}
		r.st.Batch(func(tx store.Tx) error {
			if chat != StatusChat {
				store.Touch(tx, chat, "", mine.At)
			}
			_, err := store.Put(tx, mine, raw)
			return err
		})
		r.send(News{Kind: "chat", Chat: chat, ID: id, On: true})
	}
	res, err := r.cli.SendMessage(ctx, to, m, whatsmeow.SendRequestExtra{ID: id, MediaHandle: handle, Timeout: 60 * time.Second})
	if err != nil {
		r.st.DB.Exec(`UPDATE messages SET state = ? WHERE chat = ? AND id = ?`, Failed, chat, id)
		r.send(News{Kind: "chat", Chat: chat, ID: id})
		return Res{ID: id}, err
	}
	r.edit(chat, id, func(o *Msg) {
		o.State, o.ServerID = max(o.State, Sent), res.ServerID
		if !res.Sender.IsEmpty() {
			o.KeyBy = res.Sender.ToNonAD().String()
		}
		if !res.Chat.IsEmpty() {
			o.KeyChat = res.Chat.ToNonAD().String()
		}
	})
	r.send(News{Kind: "chat", Chat: chat, ID: id})
	return Res{ID: id}, nil
}

func (r *Real) again(ctx context.Context, q Req) error {
	var raw waE2E.Message
	if err := proto.Unmarshal(r.st.Raw(q.Chat, q.ID), &raw); err != nil || proto.Size(&raw) == 0 {
		return errors.New("this message can't be sent again")
	}
	r.st.DB.Exec(`UPDATE messages SET state = ? WHERE chat = ? AND id = ?`, Waiting, q.Chat, q.ID)
	_, err := r.deliver(ctx, q.Chat, q.ID, &raw, "")
	return err
}

func (r *Real) forward(ctx context.Context, q Req) error {
	for _, id := range q.IDs {
		old := r.st.Message(q.Chat, id)
		var raw waE2E.Message
		if old == nil || proto.Unmarshal(r.st.Raw(q.Chat, id), &raw) != nil {
			continue
		}
		if old.Once {
			return errors.New("view-once messages can't be forwarded")
		}
		inner, _ := unwrap(&raw)
		inner = proto.Clone(inner).(*waE2E.Message)
		inner.MessageContextInfo = nil
		if inner.Conversation != nil {
			inner = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: inner.Conversation}}
		}
		if inner.LiveLocationMessage != nil || old.Kind == "poll" || old.Kind == "event" || old.Kind == "gone" {
			return errors.New("this kind of message can't be forwarded")
		}
		if old.Edited && inner.ExtendedTextMessage != nil {
			inner.ExtendedTextMessage.Text = &old.Text
		}
		setContext(inner, nil)
		score := old.Forward + 1
		if old.Mine && old.Forward == 0 {
			score = 0
		}
		for _, to := range q.People {
			if _, err := r.post(ctx, Req{Chat: to, Options: map[string]string{"forwarded": strconv.Itoa(score)}}, proto.Clone(inner).(*waE2E.Message), ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Real) rewriteMine(ctx context.Context, q Req) error {
	m, err := r.need(q)
	if err != nil {
		return err
	}
	if !m.Mine {
		return errors.New("you can only edit your own messages")
	}
	if time.Since(time.Unix(m.At, 0)) > 15*time.Minute && KindOf(q.Chat) != Channel {
		return errors.New("messages can be edited for 15 minutes")
	}
	var raw waE2E.Message
	proto.Unmarshal(r.st.Raw(q.Chat, q.ID), &raw)
	inner, _ := unwrap(&raw)
	inner = proto.Clone(inner).(*waE2E.Message)
	inner.MessageContextInfo = nil
	switch {
	case inner.ImageMessage != nil:
		inner.ImageMessage.Caption = &q.Text
	case inner.VideoMessage != nil:
		inner.VideoMessage.Caption = &q.Text
	case inner.DocumentMessage != nil:
		inner.DocumentMessage.Caption = &q.Text
	default:
		inner = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: &q.Text}}
		if len(q.People) > 0 {
			c := &waE2E.ContextInfo{}
			for _, k := range r.keysOf(q.Chat, q.People) {
				c.MentionedJID = append(c.MentionedJID, k.String())
			}
			inner.ExtendedTextMessage.ContextInfo = c
		}
	}
	if _, err = r.cli.SendMessage(ctx, parse(m.KeyChat), r.cli.BuildEdit(parse(m.KeyChat), m.ID, inner)); err == nil {
		r.rewrite(q.Chat, q.ID, inner, now())
		r.send(News{Kind: "chat", Chat: q.Chat, ID: q.ID})
	}
	return err
}

func (r *Real) answerEvent(ctx context.Context, q Req) error {
	m, err := r.need(q)
	if err != nil {
		return err
	}
	answer := map[string]waE2E.EventResponseMessage_EventResponseType{"going": 1, "not going": 2, "maybe": 3}[q.Text]
	plain, _ := proto.Marshal(&waE2E.EventResponseMessage{Response: &answer, TimestampMS: proto.Int64(time.Now().UnixMilli())})
	own := r.cli.Store.LID
	if parse(m.KeyBy).Server == types.DefaultUserServer {
		own = *r.cli.Store.ID
	}
	text, iv, err := r.cli.DangerousInternals().EncryptMsgSecret(ctx, own.ToNonAD(), parse(m.KeyChat), parse(m.KeyBy), m.ID, whatsmeow.EncSecretEventResponse, plain)
	if err != nil {
		return err
	}
	if _, err = r.cli.SendMessage(ctx, parse(m.KeyChat), &waE2E.Message{EncEventResponseMessage: &waE2E.EncEventResponseMessage{EventCreationMessageKey: r.key(m), EncPayload: text, EncIV: iv}}); err == nil {
		r.st.Batch(func(tx store.Tx) error { store.SetVote(tx, q.Chat, q.ID, r.me(), []string{q.Text}, now()); return nil })
		r.send(News{Kind: "chat", Chat: q.Chat, ID: q.ID})
	}
	return err
}

func deleteForMe(m *Msg) appstate.PatchInfo {
	mine, by := "0", m.KeyBy
	if m.Mine {
		mine = "1"
	}
	if m.Mine || KindOf(m.Chat) != Group {
		by = "0"
	}
	return appstate.PatchInfo{Type: appstate.WAPatchRegularHigh, Mutations: []appstate.MutationInfo{{Index: []string{"deleteMessageForMe", m.KeyChat, m.ID, mine, by}, Version: 3,
		Value: &waSyncAction.SyncActionValue{DeleteMessageForMeAction: &waSyncAction.DeleteMessageForMeAction{DeleteMedia: proto.Bool(true), MessageTimestamp: &m.At}}}}}
}

// ---- Link previews ----

var links = regexp.MustCompile(`https?://[^\s<>"]+`)
var metaTag = regexp.MustCompile(`(?is)<meta\s[^>]*>`)
var attribute = regexp.MustCompile(`(?is)([a-z:-]+)\s*=\s*("([^"]*)"|'([^']*)')`)
var titleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// preview asks the page itself for title and picture, like the phone does.
func (r *Real) preview(ctx context.Context, m *waE2E.ExtendedTextMessage) {
	url := strings.TrimRight(links.FindString(m.GetText()), ".,;:!?)")
	if url == "" || r.st.Fact("previews") == "0" {
		return
	}
	ctx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	get := func(url string, limit int64) ([]byte, string) {
		q, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, ""
		}
		q.Header.Set("User-Agent", "WhatsApp/2")
		res, err := http.DefaultClient.Do(q)
		if err != nil {
			return nil, ""
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, limit))
		return b, res.Header.Get("Content-Type")
	}
	page, kind := get(url, 600_000)
	if !strings.Contains(kind, "html") {
		return
	}
	facts := map[string]string{}
	for _, tag := range metaTag.FindAllString(string(page), 200) {
		a := map[string]string{}
		for _, x := range attribute.FindAllStringSubmatch(tag, 20) {
			a[strings.ToLower(x[1])] = html.UnescapeString(x[3] + x[4])
		}
		if name := strings.ToLower(a["property"] + a["name"]); facts[name] == "" {
			facts[name] = a["content"]
		}
	}
	title := facts["og:title"]
	if t := titleTag.FindSubmatch(page); title == "" && t != nil {
		title = strings.TrimSpace(html.UnescapeString(string(t[1])))
	}
	if title == "" {
		return
	}
	about := facts["og:description"]
	if about == "" {
		about = facts["description"]
	}
	m.MatchedText, m.Title, m.Description = &url, &title, &about
	if pic := facts["og:image"]; strings.HasPrefix(pic, "http") {
		if data, _ := get(pic, 4<<20); len(data) > 0 {
			if f, err := os.CreateTemp("", "wa-*"); err == nil {
				defer os.Remove(f.Name())
				f.Write(data)
				f.Close()
				if img, err := openImage(ctx, f.Name(), filepath.Dir(f.Name())); err == nil {
					m.JPEGThumbnail = asJPEG(flat(fit(img, 300)), 70)
				}
			}
		}
	}
}

// ---- Smaller things ----

func square(ctx context.Context, path string) ([]byte, error) {
	tmp, err := os.MkdirTemp("", "wa-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	img, err := openImage(ctx, path, tmp)
	if err != nil {
		return nil, err
	}
	return asJPEG(flat(crop(fit(img, 1280), 640)), 85), nil
}

func (r *Real) groupPhoto(ctx context.Context, j types.JID, path string) error {
	photo := []byte(nil)
	if path != "" {
		var err error
		if photo, err = square(ctx, path); err != nil {
			return err
		}
	}
	_, err := r.cli.SetGroupPhoto(ctx, j, photo)
	os.Remove(r.avatarPath(j.String()))
	r.send(News{Kind: "avatar", Who: j.String()})
	return err
}

// About is what can be known about a person.
type About struct {
	Contact
	Address, Email, Hours string
	Websites, Kinds       []string
	Shop                  bool
}

func (r *Real) about(ctx context.Context, jid string) (Res, error) {
	a := About{Contact: r.st.People()[jid]}
	a.JID = jid
	if r.cli != nil && r.cli.IsLoggedIn() {
		if all, err := r.cli.GetUserInfo(ctx, []types.JID{parse(jid)}); err == nil {
			for _, u := range all {
				a.About = u.Status
				if u.VerifiedName != nil {
					a.Shop = true
				}
			}
			r.st.Batch(func(tx store.Tx) error { store.SetPerson(tx, Contact{JID: jid, About: a.About}); return nil })
		}
		if a.Shop {
			if b, err := r.cli.GetBusinessProfile(ctx, parse(jid)); err == nil && b != nil {
				a.Address, a.Email = b.Address, b.Email
				for _, k := range b.Categories {
					a.Kinds = append(a.Kinds, k.Name)
				}
			}
		}
	}
	data, err := json.Marshal(a)
	return Res{Data: data}, err
}

func (r *Real) keepSticker(p *prepared, used bool) string {
	hash := short(string(p.data))
	path := filepath.Join(r.st.Dir, "stickers", hash+".webp")
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, p.data, 0o600)
	return path
}

func (r *Real) stickerFile(ctx context.Context, hash string) (Res, error) {
	var raw []byte
	var path string
	r.st.DB.QueryRow(`SELECT raw, path FROM stickers WHERE hash = ?`, hash).Scan(&raw, &path)
	if path != "" {
		return Res{Text: path}, nil
	}
	m := &waE2E.Message{}
	if proto.Unmarshal(raw, m); m.GetStickerMessage() == nil {
		return Res{}, errors.New("this sticker is gone")
	}
	path = filepath.Join(r.st.Dir, "stickers", safeName(short(hash))+".webp")
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := r.save(ctx, m.StickerMessage, path); err != nil {
		return Res{}, err
	}
	r.st.DB.Exec(`UPDATE stickers SET path = ? WHERE hash = ?`, path, hash)
	return Res{Text: path}, nil
}

func (r *Real) favorite(ctx context.Context, hash string, on bool) error {
	var raw []byte
	r.st.DB.QueryRow(`SELECT raw FROM stickers WHERE hash = ?`, hash).Scan(&raw)
	m := &waE2E.Message{}
	proto.Unmarshal(raw, m)
	if s := m.GetStickerMessage(); s != nil {
		index := hash
		if len(s.GetFileSHA256()) > 0 {
			index = hex.EncodeToString(s.GetFileSHA256())
		}
		value := &waSyncAction.StickerAction{URL: s.URL, FileEncSHA256: s.FileEncSHA256, MediaKey: s.MediaKey, Mimetype: s.Mimetype, Height: s.Height, Width: s.Width, DirectPath: s.DirectPath, FileLength: s.FileLength, IsFavorite: &on}
		if err := r.cli.SendAppState(ctx, appstate.PatchInfo{Type: appstate.WAPatchRegularLow, Mutations: []appstate.MutationInfo{{Index: []string{appstate.IndexFavoriteSticker, index}, Version: 7, Value: &waSyncAction.SyncActionValue{StickerAction: value}}}}); err != nil {
			return err
		}
	}
	_, err := r.st.DB.Exec(`UPDATE stickers SET favorite = ? WHERE hash = ?`, on, hash)
	return err
}

func (r *Real) stickerPack(ctx context.Context, link string) (Res, error) {
	id := strings.TrimPrefix(strings.TrimSpace(link), "https://wa.me/stickerpack/")
	if id == "" || strings.ContainsAny(id, "/ ") {
		return Res{}, errors.New("a sticker pack link looks like https://wa.me/stickerpack/…")
	}
	pack, err := r.cli.FetchStickerPack(ctx, id)
	if err != nil {
		return Res{}, err
	}
	for i, s := range pack.Stickers {
		raw, _ := proto.Marshal(&waE2E.Message{StickerMessage: &waE2E.StickerMessage{URL: &s.URL, DirectPath: &s.DirectPath, MediaKey: s.MediaKey, FileEncSHA256: s.EncFileHash, FileSHA256: s.FileHash, FileLength: proto.Uint64(uint64(s.FileSize)), Mimetype: &s.MimeType, Width: proto.Uint32(uint32(s.Width)), Height: proto.Uint32(uint32(s.Height))}})
		r.st.SetSticker(Sticker{Hash: short(string(s.FileHash)), Used: now() - int64(i)}, raw)
	}
	return Res{Text: pack.Name, ID: strconv.Itoa(len(pack.Stickers))}, nil
}
