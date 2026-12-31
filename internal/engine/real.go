package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	. "github.com/JuxtaRYCT/wa/internal/model"
	"github.com/JuxtaRYCT/wa/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/proto/waWeb"
	wastore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// Real is the engine that is connected to WhatsApp.
type Real struct {
	st     *store.Store
	keys   *sqlstore.Container
	cli    *whatsmeow.Client
	log    waLog.Logger
	out    chan News
	ctx    context.Context
	stop   context.CancelFunc
	mu     sync.Mutex
	state  News
	active map[string]string // window -> chat that is open there
	typing map[string]int64
	retry  map[string]chan string // message -> new address of its file
	calls  map[string]types.JID
	online bool
	asked  map[appstate.WAPatchName]time.Time // when your phone was asked for a copy of these settings
}

// NewReal opens the keys of this device and connects.
func NewReal(dir string, log waLog.Logger) (*Real, error) {
	st, err := store.Open(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "keys.db")
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		f.Close()
	}
	ctx, stop := context.WithCancel(context.Background())
	keys, err := openKeys(ctx, path, log)
	if err != nil {
		stop()
		return nil, err
	}
	// This is what your phone shows under linked devices
	wastore.SetOSInfo("wa in the terminal", [3]uint32{0, 1, 0})
	wastore.DeviceProps.PlatformType = waCompanionReg.DeviceProps_DESKTOP.Enum()
	wastore.DeviceProps.RequireFullSync = proto.Bool(true)
	r := &Real{st: st, keys: keys, log: log, out: make(chan News, 1024), ctx: ctx, stop: stop, active: map[string]string{}, typing: map[string]int64{}, retry: map[string]chan string{}, calls: map[string]types.JID{}}
	r.state = News{Kind: "state", Who: Starting}
	if err = r.connect(); err != nil {
		r.setState(Offline, err.Error())
	}
	go r.housekeeping()
	return r, nil
}

func openKeys(ctx context.Context, path string, log waLog.Logger) (*sqlstore.Container, error) {
	db, err := sqlOpen("file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(8000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	c := sqlstore.NewWithDB(db, "sqlite3", log.Sub("keys"))
	return c, c.Upgrade(ctx)
}

func (r *Real) Events() <-chan News { return r.out }
func (r *Real) Store() *store.Store { return r.st }
func (r *Real) Close() {
	r.stop()
	if r.cli != nil {
		r.cli.Disconnect()
	}
	r.st.Close()
	r.keys.Close()
}

func (r *Real) send(e News) {
	select {
	case r.out <- e:
	default: // nobody listens; windows read the store when they open
	}
}

func (r *Real) setState(state, text string) {
	r.mu.Lock()
	r.state = News{Kind: "state", Text: text, Who: state, ID: r.meLocked()}
	e := r.state
	r.mu.Unlock()
	r.send(e)
}
func (r *Real) meLocked() string {
	if r.cli != nil && r.cli.Store.ID != nil {
		return r.cli.Store.ID.ToNonAD().String()
	}
	return ""
}
func (r *Real) me() string { return r.meLocked() }

// connect uses the linked account, or asks for a QR code when there is none.
func (r *Real) connect() error {
	device, err := r.keys.GetFirstDevice(r.ctx)
	if err != nil {
		return err
	}
	r.cli = whatsmeow.NewClient(device, r.log.Sub("wa"))
	r.cli.EnableAutoReconnect = true
	r.cli.AutoTrustIdentity = true
	r.cli.AutomaticMessageRerequestFromPhone = true
	r.cli.EmitAppStateEventsOnFullSync = true
	r.cli.AddEventHandler(r.handle)
	if device.ID == nil {
		codes, err := r.cli.GetQRChannel(r.ctx)
		if err != nil {
			return err
		}
		go r.link(r.cli, codes)
	} else {
		r.setState(Connecting, "")
		r.st.SetFact("me", r.me())
	}
	return r.cli.Connect()
}

func (r *Real) link(cli *whatsmeow.Client, codes <-chan whatsmeow.QRChannelItem) {
	for c := range codes {
		switch c.Event {
		case whatsmeow.QRChannelEventCode:
			r.setState(Unlinked, c.Code)
		case "success":
			r.setState(Connecting, "")
			return
		case "timeout":
			r.setState(Unlinked, "") // the screen offers a new one
			cli.Disconnect()
			return
		default:
			text := "Linking did not work: " + c.Event
			if c.PasskeyRequest != nil {
				text = "Your account asks for a passkey to link devices. A terminal can't do that."
			}
			if c.Error != nil {
				text += ": " + c.Error.Error()
			}
			r.send(News{Kind: "toast", Text: text})
		}
	}
}

// housekeeping lets messages disappear in time.
func (r *Real) housekeeping() {
	for {
		for _, chat := range r.st.Expire(time.Now()) {
			r.send(News{Kind: "chat", Chat: chat})
		}
		select {
		case <-r.ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// ---- Addresses ----

func parse(s string) types.JID { j, _ := types.ParseJID(s); return j }

// canon gives every person one address: the phone number if it is known, otherwise the
// hidden one that WhatsApp uses in groups.
func (r *Real) canon(j types.JID) string {
	if j.IsEmpty() {
		return ""
	}
	j = j.ToNonAD()
	switch j.Server {
	case types.LegacyUserServer, types.HostedServer:
		j.Server = types.DefaultUserServer
	case types.HostedLIDServer:
		j.Server = types.HiddenUserServer
	}
	if j.Server == types.HiddenUserServer && r.cli != nil && r.cli.Store.LIDs != nil {
		if j.User == r.cli.Store.LID.User && r.cli.Store.ID != nil {
			return r.me()
		}
		if pn, err := r.cli.Store.LIDs.GetPNForLID(r.ctx, j); err == nil && !pn.IsEmpty() {
			return pn.ToNonAD().String()
		}
	}
	return j.String()
}

// know remembers that two addresses are the same person.
func (r *Real) know(a, b types.JID) {
	if a.IsEmpty() || b.IsEmpty() {
		return
	}
	if a.Server != types.HiddenUserServer {
		a, b = b, a
	}
	if a.Server == types.HiddenUserServer && b.Server == types.DefaultUserServer {
		if r.st.Merge(a.ToNonAD().String(), b.ToNonAD().String()) {
			r.send(News{Kind: "chats"})
		}
	}
}

func (r *Real) name(jid string) string {
	if jid == r.me() {
		return "You"
	}
	c := r.st.People()[jid]
	c.JID = jid
	return strings.TrimPrefix(c.Name(), "~")
}

// ---- What WhatsApp tells ----

func (r *Real) handle(raw any) {
	defer func() { // a surprise in one message must not end everything
		if p := recover(); p != nil {
			r.log.Errorf("while handling %T: %v", raw, p)
		}
	}()
	switch e := raw.(type) {
	case *events.Connected:
		r.setState(Online, "")
		r.st.SetFact("me", r.me())
		r.mu.Lock()
		on := r.online
		r.mu.Unlock()
		if r.cli.Store.PushName != "" {
			r.st.SetFact("name", r.cli.Store.PushName)
			r.presence(on)
		}
		go r.catchUp()
	case *events.Disconnected, *events.KeepAliveTimeout:
		r.setState(Offline, "")
	case *events.KeepAliveRestored:
		r.setState(Online, "")
	case *events.PairSuccess:
		r.know(e.LID, e.ID)
		r.setState(Connecting, "")
	case *events.LoggedOut:
		r.send(News{Kind: "toast", Text: "This device was unlinked: " + e.Reason.String()})
		go r.relink()
	case *events.TemporaryBan:
		r.setState(Offline, "WhatsApp has blocked this account for now: "+e.String())
	case *events.ClientOutdated:
		r.setState(Offline, "This version is too old for WhatsApp. Update wa.")
	case *events.StreamReplaced:
		r.setState(Offline, "Another program took over this connection.")
	case *events.ConnectFailure:
		r.setState(Offline, "WhatsApp refused the connection: "+e.Reason.String()+" "+e.Message)
	case *events.Message:
		r.message(e)
	case *events.UndecryptableMessage:
		r.undecryptable(e)
	case *events.Receipt:
		r.receipt(e)
	case *events.HistorySync:
		r.history(e.Data)
	case *events.OfflineSyncPreview:
		if e.Messages > 20 {
			r.send(News{Kind: "progress", Text: fmt.Sprintf("Getting %d messages", e.Messages)})
		}
	case *events.OfflineSyncCompleted:
		r.send(News{Kind: "progress"})
		r.send(News{Kind: "chats"})
		time.AfterFunc(20*time.Second, debug.FreeOSMemory) // catching up needs much more than waiting
	case *events.ChatPresence:
		chat, who := r.canon(e.Chat), r.canon(e.Sender)
		text := ""
		if e.State == types.ChatPresenceComposing {
			text = "typing"
			if e.Media == types.ChatPresenceMediaAudio {
				text = "recording"
			}
		}
		r.send(News{Kind: "typing", Chat: chat, Who: who, Text: text})
	case *events.Presence:
		who := r.canon(e.From)
		if e.Unavailable {
			at := int64(0)
			if !e.LastSeen.IsZero() {
				at = e.LastSeen.Unix()
				r.st.SetSeen(who, at)
			}
			r.send(News{Kind: "presence", Who: who, N: at})
		} else {
			r.send(News{Kind: "presence", Who: who, On: true})
		}
	case *events.Picture:
		os.Remove(r.avatarPath(r.canon(e.JID)))
		r.send(News{Kind: "avatar", Who: r.canon(e.JID)})
	case *events.UserAbout:
		r.person(Contact{JID: r.canon(e.JID), About: e.Status})
	case *events.Contact:
		c := Contact{JID: r.canon(e.JID), Full: e.Action.GetFullName(), First: e.Action.GetFirstName()}
		if lid := parse(e.Action.GetLidJID()); !lid.IsEmpty() {
			r.know(lid, e.JID)
		}
		r.person(c)
	case *events.PushName:
		r.person(Contact{JID: r.canon(e.JID), Push: e.NewPushName})
	case *events.BusinessName:
		r.person(Contact{JID: r.canon(e.JID), Business: e.NewBusinessName})
	case *events.PushNameSetting:
		r.st.SetFact("name", e.Action.GetName())
	case *events.JoinedGroup:
		g := r.group(&e.GroupInfo)
		r.st.Batch(func(tx store.Tx) error {
			store.SetGroup(tx, g)
			store.Touch(tx, g.JID, g.Name, max(g.Created, now()))
			return store.Set(tx, g.JID, "left", false)
		})
		r.send(News{Kind: "chats"})
	case *events.GroupInfo:
		r.groupChange(e)
	case *events.Pin:
		n := int64(0)
		if e.Action.GetPinned() {
			n = e.Timestamp.UnixMilli()
		}
		r.set(e.JID, "pinned", n)
	case *events.Mute:
		n := int64(0)
		if e.Action.GetMuted() {
			if n = -1; e.Action.GetMuteEndTimestamp() > 0 {
				n = e.Action.GetMuteEndTimestamp() / 1000
			}
		}
		r.set(e.JID, "muted", n)
	case *events.Archive:
		r.set(e.JID, "archived", e.Action.GetArchived())
	case *events.MarkChatAsRead:
		chat := r.canon(e.JID)
		r.st.Batch(func(tx store.Tx) error {
			if e.Action.GetRead() {
				at := e.Action.GetMessageRange().GetLastMessageTimestamp()
				if at == 0 {
					at = e.Timestamp.Unix()
				}
				store.ReadUpTo(tx, chat, at)
				return store.Set(tx, chat, "marked", false)
			}
			// A mark from before you last read it is over
			_, err := tx.Exec(`UPDATE chats SET marked = 1 WHERE jid = ? AND read_at <= ?`, chat, e.Timestamp.Unix())
			return err
		})
		r.send(News{Kind: "chats"})
	case *events.Star:
		r.st.Batch(func(tx store.Tx) error {
			_, err := store.Update(tx, r.canon(e.ChatJID), e.MessageID, func(m *Msg) { m.Starred = e.Action.GetStarred() })
			return err
		})
		r.send(News{Kind: "chat", Chat: r.canon(e.ChatJID), ID: e.MessageID})
	case *events.DeleteForMe:
		r.st.Delete(r.canon(e.ChatJID), e.MessageID)
		r.send(News{Kind: "chat", Chat: r.canon(e.ChatJID)})
	case *events.ClearChat:
		r.st.Clear(r.canon(e.JID), true, e.Timestamp.Unix())
		r.send(News{Kind: "chat", Chat: r.canon(e.JID)})
	case *events.DeleteChat:
		r.st.DeleteChat(r.canon(e.JID))
		r.send(News{Kind: "chats"})
	case *events.UserStatusMute:
		r.st.SetQuiet(r.canon(e.JID), e.Action.GetMuted())
	case *events.LabelEdit:
		r.st.SetLabel(Label{ID: e.LabelID, Name: e.Action.GetName(), Color: int(e.Action.GetColor())}, e.Action.GetDeleted())
		r.send(News{Kind: "chats"})
	case *events.LabelAssociationChat:
		r.st.PutLabel(e.LabelID, r.canon(e.JID), "", e.Action.GetLabeled())
		r.send(News{Kind: "chats"})
	case *events.LabelAssociationMessage:
		r.st.PutLabel(e.LabelID, r.canon(e.JID), e.MessageID, e.Action.GetLabeled())
	case *events.AppState:
		r.other(e)
	case *events.AppStateSyncComplete:
		if e.Name == appstate.WAPatchCriticalBlock && r.cli.Store.PushName != "" {
			r.st.SetFact("name", r.cli.Store.PushName)
			r.presence(r.online)
		}
		r.send(News{Kind: "chats"})
	case *events.AppStateSyncError:
		r.recoverSettings(e)
	case *events.Blocklist, *events.BlocklistChange:
		go r.blocked()
	case *events.CallOffer:
		_, video := e.Data.GetOptionalChildByTag("video")
		r.call(e.BasicCallMeta, video, !e.GroupJID.IsEmpty(), "ringing")
	case *events.CallOfferNotice:
		r.call(e.BasicCallMeta, e.Media == "video", e.Type == "group", "ringing")
	case *events.CallAccept:
		r.callEnd(e.CallID, "elsewhere")
	case *events.CallReject:
		r.callEnd(e.CallID, "declined")
	case *events.CallTerminate:
		r.callEnd(e.CallID, "missed")
	case *events.NewsletterJoin:
		r.channel(&e.NewsletterMetadata)
		r.send(News{Kind: "chats"})
	case *events.NewsletterLeave:
		r.set(e.ID, "left", true)
	case *events.NewsletterLiveUpdate:
		r.channelMessages(e.JID, e.Messages)
	case *events.MediaRetry:
		r.retried(e)
	}
}

// recoverSettings helps when the pins, mutes and stars on WhatsApp's servers don't add up.
// Then only your phone knows them, and it sends a copy when it is asked.
func (r *Real) recoverSettings(e *events.AppStateSyncError) {
	if !errors.Is(e.Error, appstate.ErrMismatchingLTHash) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.asked == nil {
		r.asked = map[appstate.WAPatchName]time.Time{}
	}
	if time.Since(r.asked[e.Name]) < 6*time.Hour {
		return
	}
	r.asked[e.Name] = time.Now()
	go func() {
		if _, err := r.cli.SendPeerMessage(r.ctx, whatsmeow.BuildAppStateRecoveryRequest(e.Name)); err != nil {
			r.log.Warnf("asking the phone for %s: %v", e.Name, err)
		}
	}()
}

func (r *Real) set(jid types.JID, column string, value any) {
	r.st.Batch(func(tx store.Tx) error { return store.Set(tx, r.canon(jid), column, value) })
	r.send(News{Kind: "chats"})
}
func (r *Real) person(c Contact) {
	r.st.Batch(func(tx store.Tx) error { store.SetPerson(tx, c); return nil })
	r.send(News{Kind: "people", Who: c.JID})
}

// message handles one new message, or a change to an old one.
func (r *Real) message(e *events.Message) {
	i := e.Info
	if i.Chat.Server == types.DefaultUserServer || i.Chat.Server == types.HiddenUserServer {
		if i.IsFromMe {
			r.know(i.Chat, i.RecipientAlt)
		} else {
			r.know(i.Chat, i.SenderAlt)
		}
	} else {
		r.know(i.Sender, i.SenderAlt)
	}
	m := r.base(&i)
	if i.PushName != "" && !i.IsFromMe && m.Sender != "" {
		r.st.Batch(func(tx store.Tx) error { store.SetPerson(tx, Contact{JID: m.Sender, Push: i.PushName}); return nil })
	}
	if r.change(e, m) {
		return
	}
	r.add(e, m, true)
}

func (r *Real) base(i *types.MessageInfo) *Msg {
	return &Msg{Chat: r.canon(i.Chat), ID: i.ID, Sender: r.canon(i.Sender), Mine: i.IsFromMe, At: i.Timestamp.Unix(), KeyChat: i.Chat.ToNonAD().String(), KeyBy: i.Sender.ToNonAD().String(), ServerID: int(i.ServerID), State: Sent}
}

// add stores a message. Live ones also count as unread and can notify.
func (r *Real) add(e *events.Message, m *Msg, live bool) {
	m.Once = e.IsViewOnce
	raw := e.RawMessage
	if raw == nil {
		raw = e.Message
	}
	if !r.fill(m, raw) {
		return
	}
	if m.Chat == StatusChat {
		m.Expires = m.At + 86400
	}
	bytes, _ := proto.Marshal(raw)
	forMe := false
	for _, j := range m.Mentions {
		forMe = forMe || j == r.me()
	}
	forMe = forMe || (m.Quote != nil && m.Quote.Mine)
	isNew, seen := false, false
	err := r.st.Batch(func(tx store.Tx) (err error) {
		if isNew, err = store.Put(tx, m, bytes); err != nil || m.Chat == StatusChat {
			return err
		}
		store.Touch(tx, m.Chat, "", m.At)
		if live && isNew {
			if m.Mine { // who writes has read what was there
				store.ReadUpTo(tx, m.Chat, m.At)
			} else {
				seen = !store.Arrived(tx, m.Chat, m.At, forMe)
				var keep string // WhatsApp keeps chats in the archive unless you changed that
				if tx.QueryRow(`SELECT value FROM facts WHERE key = 'keep_archived'`).Scan(&keep); keep == "0" {
					tx.Exec(`UPDATE chats SET archived = 0 WHERE jid = ?`, m.Chat)
				}
			}
		}
		return nil
	})
	if err != nil {
		r.log.Errorf("storing a message: %v", err)
		return
	}
	if m.Kind == "sticker" {
		s := sha256.Sum256(e.Message.GetStickerMessage().GetFileSHA256())
		r.st.SetSticker(Sticker{Hash: hex.EncodeToString(s[:16])}, bytes)
	}
	if live {
		r.send(News{Kind: "typing", Chat: m.Chat, Who: m.Sender})
		r.send(News{Kind: "chat", Chat: m.Chat, ID: m.ID, On: isNew})
		if isNew && !m.Mine && !seen {
			r.notify(m, forMe)
		}
	}
}

// change handles messages that are about other messages.
func (r *Real) change(e *events.Message, m *Msg) bool {
	msg, _ := unwrap(e.Message)
	key := func(k *waCommon.MessageKey) string { return k.GetID() }
	done := func(id string) bool {
		r.send(News{Kind: "chat", Chat: m.Chat, ID: id})
		return true
	}
	react := func(x *waE2E.ReactionMessage) bool {
		r.st.Batch(func(tx store.Tx) error {
			store.SetReaction(tx, m.Chat, key(x.GetKey()), m.Sender, x.GetText(), m.At)
			return nil
		})
		if x.GetText() != "" && !m.Mine {
			if old := r.st.Message(m.Chat, key(x.GetKey())); old != nil && old.Mine {
				r.notify(&Msg{Chat: m.Chat, Sender: m.Sender, Kind: "text", Text: x.GetText() + " to: " + old.Summary()}, false)
			}
		}
		return done(key(x.GetKey()))
	}
	switch {
	case msg.GetReactionMessage() != nil:
		return react(msg.GetReactionMessage())
	case msg.GetEncReactionMessage() != nil:
		x, err := r.cli.DecryptReaction(r.ctx, e)
		if err == nil {
			x.Key = msg.GetEncReactionMessage().GetTargetMessageKey()
			return react(x)
		}
		return true
	case msg.GetPollUpdateMessage() != nil:
		id := key(msg.GetPollUpdateMessage().GetPollCreationMessageKey())
		vote, err := r.cli.DecryptPollVote(r.ctx, e)
		if err != nil {
			r.log.Warnf("a vote could not be read: %v", err)
			return true
		}
		r.vote(m.Chat, id, m.Sender, vote.GetSelectedOptions(), m.At)
		return done(id)
	case msg.GetEncEventResponseMessage() != nil:
		x := msg.GetEncEventResponseMessage()
		plain, err := r.cli.DangerousInternals().DecryptMsgSecret(r.ctx, e, whatsmeow.EncSecretEventResponse, x, x.GetEventCreationMessageKey())
		var answer waE2E.EventResponseMessage
		if err == nil && proto.Unmarshal(plain, &answer) == nil {
			word := map[waE2E.EventResponseMessage_EventResponseType]string{1: "going", 2: "not going", 3: "maybe"}[answer.GetResponse()]
			r.st.Batch(func(tx store.Tx) error {
				store.SetVote(tx, m.Chat, key(x.GetEventCreationMessageKey()), m.Sender, []string{word}, m.At)
				return nil
			})
		}
		return done(key(x.GetEventCreationMessageKey()))
	case msg.GetPinInChatMessage() != nil:
		p := msg.GetPinInChatMessage()
		until := int64(0)
		if p.GetType() == waE2E.PinInChatMessage_PIN_FOR_ALL {
			length := int64(e.Message.GetMessageContextInfo().GetMessageAddOnDurationInSecs())
			if length == 0 {
				length = 7 * 86400
			}
			until = m.At + length
		}
		r.st.Batch(func(tx store.Tx) error { store.SetPin(tx, m.Chat, key(p.GetKey()), until); return nil })
		if until > 0 {
			r.system(m.Chat, m.ID, m.At, r.name(m.Sender)+" pinned a message")
		}
		return done(key(p.GetKey()))
	case msg.GetKeepInChatMessage() != nil:
		k := msg.GetKeepInChatMessage()
		r.edit(m.Chat, key(k.GetKey()), func(o *Msg) {
			if o.Kept = k.GetKeepType() == waE2E.KeepType_KEEP_FOR_ALL; o.Kept {
				o.Expires = 0
			}
		})
		return done(key(k.GetKey()))
	case msg.GetSecretEncryptedMessage() != nil:
		inner, err := r.cli.DecryptSecretEncryptedMessage(r.ctx, e)
		id := key(msg.GetSecretEncryptedMessage().GetTargetMessageKey())
		if err == nil {
			r.rewrite(m.Chat, id, inner, m.At)
		}
		return done(id)
	case e.IsEdit || msg.GetEditedMessage() != nil:
		id, inner := m.ID, msg
		if p := msg.GetEditedMessage().GetMessage().GetProtocolMessage(); p != nil {
			id, inner = key(p.GetKey()), p.GetEditedMessage()
		} else if p := msg.GetProtocolMessage(); p != nil {
			id, inner = key(p.GetKey()), p.GetEditedMessage()
		}
		r.rewrite(m.Chat, id, inner, m.At)
		return done(id)
	case msg.GetProtocolMessage() != nil:
		p := msg.GetProtocolMessage()
		id := key(p.GetKey())
		switch p.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			r.edit(m.Chat, id, func(o *Msg) {
				*o = Msg{Chat: o.Chat, ID: o.ID, Sender: o.Sender, Mine: o.Mine, At: o.At, Kind: "gone", State: o.State, KeyChat: o.KeyChat, KeyBy: o.KeyBy}
				if m.Sender != o.Sender {
					o.Text = r.name(m.Sender)
				}
			})
			return done(id)
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			r.rewrite(m.Chat, id, p.GetEditedMessage(), m.At)
			return done(id)
		case waE2E.ProtocolMessage_EPHEMERAL_SETTING:
			r.st.Batch(func(tx store.Tx) error {
				store.Set(tx, m.Chat, "timer_set", p.GetEphemeralSettingTimestamp())
				return store.Set(tx, m.Chat, "timer", p.GetEphemeralExpiration())
			})
			r.system(m.Chat, m.ID, m.At, r.timerText(m.Sender, p.GetEphemeralExpiration()))
			return done("")
		}
		return true
	}
	return false
}

func (r *Real) timerText(by string, seconds uint32) string {
	if seconds == 0 {
		return r.name(by) + " turned off disappearing messages"
	}
	return r.name(by) + " turned on disappearing messages. New ones go after " + TimerName(seconds)
}

func (r *Real) edit(chat, id string, change func(*Msg)) {
	if err := r.st.Batch(func(tx store.Tx) error { _, err := store.Update(tx, chat, id, change); return err }); err != nil {
		r.log.Errorf("changing a message: %v", err)
	}
}

// rewrite puts the new words of an edited message into the old one.
func (r *Real) rewrite(chat, id string, inner *waE2E.Message, at int64) {
	fresh := &Msg{Chat: chat, ID: id, At: at}
	if inner == nil || !r.fill(fresh, inner) {
		return
	}
	r.edit(chat, id, func(o *Msg) {
		o.Text, o.Link, o.Mentions, o.Edited = fresh.Text, fresh.Link, fresh.Mentions, true
		if fresh.Event != nil {
			o.Event = fresh.Event
		}
		if fresh.Poll != nil {
			o.Poll = fresh.Poll
		}
	})
}

func (r *Real) vote(chat, id, by string, hashes [][]byte, at int64) {
	poll := r.st.Message(chat, id)
	if poll == nil || poll.Poll == nil {
		return
	}
	options := []string{}
	for _, o := range poll.Poll.Options {
		h := sha256.Sum256([]byte(o))
		for _, x := range hashes {
			if string(x) == string(h[:]) {
				options = append(options, o)
			}
		}
	}
	r.st.Batch(func(tx store.Tx) error { store.SetVote(tx, chat, id, by, options, at); return nil })
}

// system adds a line like "Ada added Kai".
func (r *Real) system(chat, id string, at int64, text string) {
	r.st.Batch(func(tx store.Tx) error {
		_, err := store.Put(tx, &Msg{Chat: chat, ID: id, At: at, Kind: "system", Text: text, State: Read}, nil)
		return err
	})
	r.send(News{Kind: "chat", Chat: chat, ID: id, On: true})
}

func (r *Real) undecryptable(e *events.UndecryptableMessage) {
	m := r.base(&e.Info)
	switch {
	case e.UnavailableType == events.UnavailableTypeViewOnce:
		m.Kind = "hidden"
	default:
		m.Kind, m.Text = "unknown", "Waiting for this message. It may take a while."
	}
	r.st.Batch(func(tx store.Tx) error {
		isNew, err := store.Put(tx, m, nil)
		store.Touch(tx, m.Chat, "", m.At)
		if isNew && !m.Mine {
			store.Arrived(tx, m.Chat, m.At, false)
		}
		return err
	})
	r.send(News{Kind: "chat", Chat: m.Chat, ID: m.ID, On: true})
}

func (r *Real) receipt(e *events.Receipt) {
	if len(e.MessageIDs) == 0 {
		return
	}
	if e.IsFromMe && !e.IsGroup && !e.RecipientAlt.IsEmpty() && r.canon(e.Chat) != r.canon(e.RecipientAlt) {
		r.cli.StoreLIDPNMapping(r.ctx, e.Chat, e.RecipientAlt)
		r.know(e.Chat, e.RecipientAlt)
	}
	chat, who := r.canon(e.Chat), r.canon(e.Sender)
	state := map[types.ReceiptType]int{types.ReceiptTypeDelivered: Delivered, types.ReceiptTypeRead: Read, types.ReceiptTypePlayed: Played}[e.Type]
	// Read on another device of yours. It says "read-self" only if you turned read receipts off.
	if e.Type == types.ReceiptTypeReadSelf || e.Type == types.ReceiptTypePlayedSelf || e.IsFromMe && (e.Type == types.ReceiptTypeRead || e.Type == types.ReceiptTypePlayed) {
		if chat == StatusChat {
			for _, id := range e.MessageIDs {
				r.st.SeeStatus(id)
			}
			r.send(News{Kind: "chat", Chat: chat})
			return
		}
		r.st.Batch(func(tx store.Tx) error {
			var newest int64
			for _, id := range e.MessageIDs { // in no particular order
				var at int64
				if tx.QueryRow(`SELECT at FROM messages WHERE chat = ? AND id = ?`, chat, id).Scan(&at) != nil {
					at = e.Timestamp.Unix() // still on its way to this computer
				}
				newest = max(newest, at)
			}
			store.Touch(tx, chat, "", 0)
			return store.ReadUpTo(tx, chat, newest)
		})
		r.send(News{Kind: "chats"})
		return
	}
	if state == 0 || (e.IsFromMe && who == r.me()) {
		return
	}
	everyone := 0
	if g := r.st.Group(chat); g != nil {
		everyone = len(g.Members) - 1
	}
	r.st.Batch(func(tx store.Tx) error {
		for _, id := range e.MessageIDs {
			store.SetReceipt(tx, chat, id, who, state, e.Timestamp.Unix())
			if !e.IsGroup {
				store.SetState(tx, chat, id, state)
				continue
			}
			// In a group, the ticks change when everybody has it
			var delivered, read int
			tx.QueryRow(`SELECT count(*), sum(read > 0 OR played > 0) FROM receipts WHERE chat = ? AND id = ?`, chat, id).Scan(&delivered, &read)
			if everyone > 0 && read >= everyone {
				store.SetState(tx, chat, id, Read)
			} else if everyone > 0 && delivered >= everyone {
				store.SetState(tx, chat, id, Delivered)
			}
		}
		return nil
	})
	r.send(News{Kind: "receipt", Chat: chat, ID: e.MessageIDs[0], N: int64(state)})
}

// ---- History ----

func (r *Real) history(h *waHistorySync.HistorySync) {
	for _, m := range h.GetPhoneNumberToLidMappings() {
		r.cli.StoreLIDPNMapping(r.ctx, parse(m.GetLidJID()), parse(m.GetPnJID()))
	}
	r.st.Batch(func(tx store.Tx) error {
		for _, p := range h.GetPushnames() {
			store.SetPerson(tx, Contact{JID: r.canon(parse(p.GetID())), Push: p.GetPushname()})
		}
		for _, c := range h.GetInlineContacts() {
			store.SetPerson(tx, Contact{JID: r.canon(parse(c.GetPnJID())), Full: c.GetFullName(), First: c.GetFirstName()})
		}
		return nil
	})
	if n := h.GetProgress(); n > 0 && n < 100 {
		r.send(News{Kind: "progress", Text: "Getting your messages", N: int64(n)})
	} else {
		r.send(News{Kind: "progress"})
	}
	for _, c := range h.GetConversations() {
		r.conversation(c, h.GetSyncType() == waHistorySync.HistorySync_ON_DEMAND)
	}
	for _, w := range h.GetStatusV3Messages() {
		if e, err := r.cli.ParseWebMessage(types.StatusBroadcastJID, w); err == nil && time.Since(e.Info.Timestamp) < 24*time.Hour {
			m := r.base(&e.Info)
			r.add(e, m, false)
			if w.GetStatusAlreadyViewed() {
				r.st.SeeStatus(m.ID)
			}
		}
	}
	r.st.Batch(func(tx store.Tx) error {
		for _, c := range h.GetCallLogRecords() {
			store.SetCall(tx, r.callRecord(c))
		}
		return nil
	})
	for _, list := range [][]*waHistorySync.StickerMetadata{h.GetRecentStickers(), h.GetFavoriteStickers()} {
		for _, k := range list {
			raw, _ := proto.Marshal(&waE2E.Message{StickerMessage: &waE2E.StickerMessage{URL: k.URL, FileSHA256: k.FileSHA256, FileEncSHA256: k.FileEncSHA256, MediaKey: k.MediaKey, Mimetype: k.Mimetype, Height: k.Height, Width: k.Width, DirectPath: k.DirectPath, FileLength: k.FileLength, IsLottie: k.IsLottie}})
			s := sha256.Sum256(k.GetFileSHA256())
			r.st.SetSticker(Sticker{Hash: hex.EncodeToString(s[:16]), Used: k.GetLastStickerSentTS()}, raw)
		}
	}
	r.send(News{Kind: "chats"})
}

func (r *Real) conversation(c *waHistorySync.Conversation, asked bool) {
	jid := parse(c.GetID())
	if jid.IsEmpty() {
		return
	}
	r.know(parse(c.GetLidJID()), parse(c.GetPnJID()))
	chat := r.canon(jid)
	if pn := parse(c.GetPnJID()); !pn.IsEmpty() && jid.Server == types.HiddenUserServer {
		chat = pn.ToNonAD().String()
	}
	var all []*events.Message
	var web []*waWeb.WebMessageInfo
	for _, h := range c.GetMessages() {
		w := h.GetMessage()
		if e, err := r.cli.ParseWebMessage(jid, w); err == nil {
			all, web = append(all, e), append(web, w)
		}
	}
	r.st.Batch(func(tx store.Tx) error {
		store.Touch(tx, chat, "", int64(max(c.GetConversationTimestamp(), c.GetLastMsgTimestamp())))
		if name := c.GetName(); name != "" && KindOf(chat) != Person {
			store.Set(tx, chat, "name", name)
		} else if name != "" {
			store.SetPerson(tx, Contact{JID: chat, Full: name})
		}
		if !asked {
			at := int64(max(c.GetConversationTimestamp(), c.GetLastMsgTimestamp()))
			var read int64
			tx.QueryRow(`SELECT read_at FROM chats WHERE jid = ?`, chat).Scan(&read)
			if read == 0 || read < at { // what you read since then counts more than this copy
				store.Set(tx, chat, "unread", int(c.GetUnreadCount()))
				store.Set(tx, chat, "mentioned", c.GetUnreadMentionCount() > 0)
				if c.GetUnreadCount() == 0 {
					store.ReadUpTo(tx, chat, at)
				}
				store.Set(tx, chat, "marked", c.GetMarkedAsUnread())
			}
			store.Set(tx, chat, "archived", c.GetArchived())
			store.Set(tx, chat, "pinned", int64(c.GetPinned())*1000)
			store.Set(tx, chat, "locked", c.GetLocked())
			store.Set(tx, chat, "timer", c.GetEphemeralExpiration())
			store.Set(tx, chat, "timer_set", c.GetEphemeralSettingTimestamp())
			store.Set(tx, chat, "readonly", c.GetReadOnly())
			store.Set(tx, chat, "community", c.GetIsParentGroup())
			store.Set(tx, chat, "parent", c.GetParentGroupID())
			muted := int64(c.GetMuteEndTime())
			if muted > 1<<40 {
				muted /= 1000
			}
			store.Set(tx, chat, "muted", muted)
		}
		if t := c.GetEndOfHistoryTransferType(); c.GetEndOfHistoryTransfer() && t == waHistorySync.Conversation_COMPLETE_AND_NO_MORE_MESSAGE_REMAIN_ON_PRIMARY {
			store.Set(tx, chat, "complete", 1)
		}
		return nil
	})
	for n := len(all) - 1; n >= 0; n-- {
		r.old(chat, all[n], web[n])
	}
	r.send(News{Kind: "chat", Chat: chat, Text: "older"})
}

// old stores one message from the history with its reactions, receipts and votes.
func (r *Real) old(chat string, e *events.Message, w *waWeb.WebMessageInfo) {
	m := r.base(&e.Info)
	m.Chat = chat
	if m.Sender != "" && !m.Mine && w.GetPushName() != "" {
		r.st.Batch(func(tx store.Tx) error {
			store.SetPerson(tx, Contact{JID: m.Sender, Push: w.GetPushName()})
			return nil
		})
	}
	if t := w.GetMessageStubType(); t != waWeb.WebMessageInfo_UNKNOWN && w.Message == nil {
		if t == waWeb.WebMessageInfo_REVOKE {
			m.Kind = "gone"
			r.st.Batch(func(tx store.Tx) error { _, err := store.Put(tx, m, nil); return err })
		} else if text := r.stub(t, m.Sender, w.GetMessageStubParameters()); text != "" {
			r.st.Batch(func(tx store.Tx) error {
				_, err := store.Put(tx, &Msg{Chat: chat, ID: m.ID, At: m.At, Kind: "system", Text: text, State: Read}, nil)
				return err
			})
		}
		return
	}
	if r.change(e, m) {
		return
	}
	m.Starred = w.GetStarred()
	switch w.GetStatus() {
	case waWeb.WebMessageInfo_PENDING, waWeb.WebMessageInfo_ERROR:
		m.State = Waiting
	case waWeb.WebMessageInfo_DELIVERY_ACK:
		m.State = Delivered
	case waWeb.WebMessageInfo_READ:
		m.State = Read
	case waWeb.WebMessageInfo_PLAYED:
		m.State = Played
	}
	if d := w.GetEphemeralDuration(); d > 0 {
		if m.Expires = m.At + int64(d); m.Expires < now() {
			return
		}
	}
	r.add(e, m, false)
	r.st.Batch(func(tx store.Tx) error {
		for _, x := range w.GetReactions() {
			by := r.canon(parse(x.GetKey().GetParticipant()))
			if x.GetKey().GetFromMe() {
				by = r.me()
			} else if by == "" {
				by = chat
			}
			store.SetReaction(tx, chat, m.ID, by, x.GetText(), x.GetSenderTimestampMS()/1000)
		}
		for _, x := range w.GetUserReceipt() {
			who := r.canon(parse(x.GetUserJID()))
			for state, at := range map[int]int64{Delivered: x.GetReceiptTimestamp(), Read: x.GetReadTimestamp(), Played: x.GetPlayedTimestamp()} {
				if at > 0 {
					store.SetReceipt(tx, chat, m.ID, who, state, at)
				}
			}
		}
		if p := w.GetPinInChat(); p != nil && p.GetType() == 1 {
			store.SetPin(tx, chat, m.ID, p.GetSenderTimestampMS()/1000+int64(p.GetMessageAddOnContextInfo().GetMessageAddOnDurationInSecs()))
		}
		return nil
	})
	for _, x := range w.GetPollUpdates() {
		by := r.canon(parse(x.GetPollUpdateMessageKey().GetParticipant()))
		if x.GetPollUpdateMessageKey().GetFromMe() {
			by = r.me()
		} else if by == "" {
			by = chat
		}
		r.vote(chat, m.ID, by, x.GetVote().GetSelectedOptions(), x.GetSenderTimestampMS()/1000)
	}
}

// stub turns the notes that WhatsApp keeps in the history into sentences.
func (r *Real) stub(t waWeb.WebMessageInfo_StubType, by string, args []string) string {
	arg := ""
	if len(args) > 0 {
		arg = args[0]
	}
	var people []string
	for _, a := range args {
		if j := parse(a); !j.IsEmpty() && j.Server != "" {
			people = append(people, r.name(r.canon(j)))
		}
	}
	who, whom := r.name(by), strings.Join(people, ", ")
	switch t {
	case waWeb.WebMessageInfo_GROUP_CREATE:
		return who + " created this group"
	case waWeb.WebMessageInfo_GROUP_CHANGE_SUBJECT:
		return who + " changed the name to “" + arg + "”"
	case waWeb.WebMessageInfo_GROUP_CHANGE_ICON:
		return who + " changed the picture"
	case waWeb.WebMessageInfo_GROUP_CHANGE_DESCRIPTION:
		return who + " changed the description"
	case waWeb.WebMessageInfo_GROUP_CHANGE_INVITE_LINK:
		return who + " changed the invitation link"
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_ADD:
		return who + " added " + whom
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_REMOVE:
		return who + " removed " + whom
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_LEAVE:
		return whom + " left"
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_INVITE:
		return whom + " joined with the link"
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_PROMOTE:
		return whom + " is an admin now"
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_DEMOTE:
		return whom + " is no longer an admin"
	case waWeb.WebMessageInfo_CALL_MISSED_VOICE, waWeb.WebMessageInfo_CALL_MISSED_GROUP_VOICE:
		return "Missed voice call"
	case waWeb.WebMessageInfo_CALL_MISSED_VIDEO, waWeb.WebMessageInfo_CALL_MISSED_GROUP_VIDEO:
		return "Missed video call"
	case waWeb.WebMessageInfo_CHANGE_EPHEMERAL_SETTING:
		n, _ := strconv.Atoi(arg)
		return r.timerText(by, uint32(n))
	case waWeb.WebMessageInfo_E2E_IDENTITY_CHANGED:
		return "The security code changed"
	case waWeb.WebMessageInfo_INDIVIDUAL_CHANGE_NUMBER, waWeb.WebMessageInfo_GROUP_PARTICIPANT_CHANGE_NUMBER:
		return who + " has a new number"
	case waWeb.WebMessageInfo_GROUP_DELETE:
		return "This group was closed"
	}
	return ""
}

// ---- Calls ----

func (r *Real) call(b types.BasicCallMeta, video, team bool, outcome string) {
	peer := b.CallCreator
	if peer.IsEmpty() {
		peer = b.From
	}
	r.know(b.CallCreator, b.CallCreatorAlt)
	c := Call{ID: b.CallID, Peer: r.canon(peer), At: b.Timestamp.Unix(), Video: video, Group: team, Outcome: outcome}
	if !b.GroupJID.IsEmpty() {
		c.Peer, c.Group = r.canon(b.GroupJID), true
	}
	r.mu.Lock()
	r.calls[b.CallID] = b.From
	r.mu.Unlock()
	r.st.Batch(func(tx store.Tx) error { store.SetCall(tx, c); return nil })
	r.send(News{Kind: "call", Chat: c.Peer, ID: c.ID, Text: outcome, On: video})
}
func (r *Real) callEnd(id, outcome string) {
	r.st.DB.Exec(`UPDATE calls SET outcome = ? WHERE id = ? AND outcome = 'ringing'`, outcome, id)
	r.mu.Lock()
	delete(r.calls, id)
	r.mu.Unlock()
	r.send(News{Kind: "call", ID: id, Text: outcome})
}
func (r *Real) callRecord(c *waSyncAction.CallLogRecord) Call {
	out := Call{ID: c.GetCallID(), Peer: r.canon(parse(c.GetCallCreatorJID())), At: c.GetStartTime(), Video: c.GetIsVideo(), Mine: !c.GetIsIncoming(), Seconds: int(c.GetDuration()), Outcome: "missed"}
	if out.At > 1<<40 {
		out.At /= 1000
	}
	if g := parse(c.GetGroupJID()); !g.IsEmpty() {
		out.Peer, out.Group = r.canon(g), true
	} else if out.Mine && len(c.GetParticipants()) > 0 {
		out.Peer = r.canon(parse(c.GetParticipants()[0].GetUserJID()))
	}
	switch c.GetCallResult() {
	case waSyncAction.CallLogRecord_CONNECTED, waSyncAction.CallLogRecord_ONGOING:
		out.Outcome = "answered"
	case waSyncAction.CallLogRecord_REJECTED:
		out.Outcome = "declined"
	case waSyncAction.CallLogRecord_ACCEPTEDELSEWHERE:
		out.Outcome = "elsewhere"
	}
	return out
}

// ---- Settings that come from the phone and have no event of their own ----

func (r *Real) other(e *events.AppState) {
	if len(e.Index) == 0 {
		return
	}
	switch e.Index[0] {
	case appstate.IndexLock:
		if len(e.Index) > 1 {
			r.set(parse(e.Index[1]), "locked", e.GetLockChatAction().GetLocked())
		}
	case "setting_unarchiveChats":
		keep := "1"
		if e.GetUnarchiveChatsSetting().GetUnarchiveChats() {
			keep = "0"
		}
		r.st.SetFact("keep_archived", keep)
	case appstate.IndexFavoriteSticker:
		k := e.GetStickerAction()
		if k == nil || len(e.Index) < 2 {
			return
		}
		raw, _ := proto.Marshal(&waE2E.Message{StickerMessage: &waE2E.StickerMessage{URL: k.URL, FileEncSHA256: k.FileEncSHA256, MediaKey: k.MediaKey, Mimetype: k.Mimetype, Height: k.Height, Width: k.Width, DirectPath: k.DirectPath, FileLength: k.FileLength, IsLottie: k.IsLottie}})
		if !k.GetIsFavorite() {
			r.st.DB.Exec(`UPDATE stickers SET favorite = 0 WHERE hash = ?`, e.Index[1])
			return
		}
		r.st.SetSticker(Sticker{Hash: e.Index[1], Favorite: true}, raw)
	case "call_log":
		if c := e.GetCallLogAction().GetCallLogRecord(); c != nil {
			r.st.Batch(func(tx store.Tx) error { store.SetCall(tx, r.callRecord(c)); return nil })
			r.send(News{Kind: "call"})
		}
	}
}

// ---- After connecting: what may have changed meanwhile ----

func (r *Real) catchUp() {
	if all, err := r.cli.Store.Contacts.GetAllContacts(r.ctx); err == nil {
		r.st.Batch(func(tx store.Tx) error {
			for j, c := range all {
				store.SetPerson(tx, Contact{JID: r.canon(j), Full: c.FullName, First: c.FirstName, Push: c.PushName, Business: c.BusinessName})
			}
			return nil
		})
	}
	if groups, err := r.cli.GetJoinedGroups(r.ctx); err == nil {
		joined := map[string]bool{}
		r.st.Batch(func(tx store.Tx) error {
			for _, g := range groups {
				info := r.group(g)
				joined[info.JID] = true
				store.SetGroup(tx, info)
				admin := info.Admin(r.me())
				store.Set(tx, info.JID, "readonly", info.Announce && !admin)
				store.Set(tx, info.JID, "left", false)
			}
			return nil
		})
		for _, c := range r.st.Chats() {
			if (c.Kind == Group || c.Kind == Community) && !joined[c.JID] && !c.Left {
				r.st.Batch(func(tx store.Tx) error { return store.Set(tx, c.JID, "left", true) })
			}
		}
	}
	if channels, err := r.cli.GetSubscribedNewsletters(r.ctx); err == nil {
		for _, c := range channels {
			r.channel(c)
		}
	}
	r.blocked()
	r.send(News{Kind: "chats"})
	for _, name := range appstate.AllPatchNames { // settings that never arrived
		if version, _, err := r.cli.Store.AppState.GetAppStateVersion(r.ctx, string(name)); err == nil && version == 0 {
			if err := r.cli.FetchAppState(r.ctx, name, true, false); err != nil {
				r.recoverSettings(&events.AppStateSyncError{Name: name, Error: err})
			}
		}
	}
}

func (r *Real) blocked() {
	if list, err := r.cli.GetBlocklist(r.ctx, ""); err == nil {
		var all []string
		for _, i := range list.Items {
			j := i.PN
			if j.IsEmpty() {
				j = i.LID
			}
			all = append(all, r.canon(j))
		}
		r.st.SetBlocked(all)
		r.send(News{Kind: "people"})
	}
}

func (r *Real) group(g *types.GroupInfo) *GroupInfo {
	out := &GroupInfo{JID: g.JID.String(), Name: g.Name, About: g.Topic, Owner: r.canon(g.OwnerJID), Created: g.GroupCreated.Unix(), Locked: g.IsLocked, Announce: g.IsAnnounce, Approval: g.IsJoinApprovalRequired,
		AdminsAdd: g.MemberAddMode == types.GroupMemberAddModeAdmin, IsParent: g.IsParent, IsDefault: g.IsDefaultSubGroup, Timer: g.DisappearingTimer}
	if !g.OwnerPN.IsEmpty() {
		out.Owner = r.canon(g.OwnerPN)
	}
	if !g.LinkedParentJID.IsEmpty() {
		out.Parent = g.LinkedParentJID.String()
	}
	for _, p := range g.Participants {
		m := Member{JID: r.canon(p.JID), Key: p.JID.ToNonAD().String(), Admin: p.IsAdmin, Owner: p.IsSuperAdmin, Name: p.DisplayName}
		if !p.PhoneNumber.IsEmpty() {
			m.JID = r.canon(p.PhoneNumber)
		}
		out.Members = append(out.Members, m)
	}
	return out
}

func (r *Real) channel(c *types.NewsletterMetadata) *ChannelInfo {
	out := &ChannelInfo{JID: c.ID.String(), Name: c.ThreadMeta.Name.Text, About: c.ThreadMeta.Description.Text, Followers: c.ThreadMeta.SubscriberCount, Verified: c.ThreadMeta.VerificationState == types.NewsletterVerificationStateVerified}
	if c.ThreadMeta.InviteCode != "" {
		out.Link = whatsmeow.NewsletterLinkPrefix + c.ThreadMeta.InviteCode
	}
	if c.ViewerMeta != nil {
		out.Role, out.Muted = string(c.ViewerMeta.Role), c.ViewerMeta.Mute == types.NewsletterMuteOn
	}
	if out.Role != "" && out.Role != "guest" {
		r.st.Batch(func(tx store.Tx) error { store.SetChannel(tx, out); return nil })
	}
	return out
}

func (r *Real) channelMessages(jid types.JID, all []*types.NewsletterMessage) {
	chat := jid.String()
	r.st.Batch(func(tx store.Tx) error {
		for _, n := range all {
			id := n.MessageID
			if id == "" {
				id = strconv.Itoa(int(n.MessageServerID))
			}
			if n.Message != nil {
				m := &Msg{Chat: chat, ID: id, Sender: chat, At: n.Timestamp.Unix(), ServerID: int(n.MessageServerID), Views: n.ViewsCount, State: Sent, KeyChat: chat, KeyBy: chat}
				if r.fill(m, n.Message) {
					raw, _ := proto.Marshal(n.Message)
					store.Put(tx, m, raw)
					store.Touch(tx, chat, "", m.At)
				}
			}
			if n.ReactionCounts != nil {
				if n.MessageID == "" {
					tx.QueryRow(`SELECT id FROM messages WHERE chat = ? AND json_extract(body, '$.ServerID') = ?`, chat, int(n.MessageServerID)).Scan(&id)
				}
				store.SetCounts(tx, chat, id, n.ReactionCounts)
			}
		}
		return nil
	})
	r.send(News{Kind: "chat", Chat: chat})
}

// groupChange writes changes of a group into the chat and refreshes what is known about it.
func (r *Real) groupChange(e *events.GroupInfo) {
	chat := e.JID.String()
	by := ""
	if e.Sender != nil {
		if e.SenderPN != nil {
			r.know(*e.Sender, *e.SenderPN)
		}
		by = r.name(r.canon(*e.Sender))
	}
	names := func(all []types.JID) string {
		var out []string
		for _, j := range all {
			out = append(out, r.name(r.canon(j)))
		}
		return strings.Join(out, ", ")
	}
	if by == "" {
		by = "Somebody"
	}
	var say []string
	add := func(ok bool, text string) {
		if ok {
			say = append(say, text)
		}
	}
	if e.Name != nil {
		add(true, by+" changed the name to “"+e.Name.Name+"”")
	}
	if e.Topic != nil {
		add(true, by+" changed the description")
	}
	if e.Locked != nil {
		add(e.Locked.IsLocked, by+" lets only admins change the group info")
		add(!e.Locked.IsLocked, by+" lets everyone change the group info")
	}
	if e.Announce != nil {
		add(e.Announce.IsAnnounce, by+" lets only admins write")
		add(!e.Announce.IsAnnounce, by+" lets everyone write")
	}
	if e.Ephemeral != nil {
		say = append(say, r.timerText(r.canon(ptr(e.Sender)), e.Ephemeral.DisappearingTimer))
	}
	if len(e.Join) > 0 {
		if e.JoinReason == "invite" || len(e.Join) == 1 && e.Sender != nil && r.canon(e.Join[0]) == r.canon(*e.Sender) {
			add(true, names(e.Join)+" joined")
		} else {
			add(true, by+" added "+names(e.Join))
		}
	}
	if len(e.Leave) > 0 {
		if e.Sender == nil || (len(e.Leave) == 1 && r.canon(e.Leave[0]) == r.canon(*e.Sender)) {
			add(true, names(e.Leave)+" left")
		} else {
			add(true, by+" removed "+names(e.Leave))
		}
		for _, j := range e.Leave {
			if r.canon(j) == r.me() {
				r.set(e.JID, "left", true)
			}
		}
	}
	add(len(e.Promote) > 0, by+" made "+names(e.Promote)+" an admin")
	add(len(e.Demote) > 0, by+" took admin rights from "+names(e.Demote))
	add(e.NewInviteLink != nil, by+" changed the invitation link")
	add(e.Delete != nil, "This group was closed")
	for i, text := range say {
		r.system(chat, fmt.Sprintf("info-%d-%d", e.Timestamp.UnixMilli(), i), e.Timestamp.Unix(), text)
	}
	go r.refreshGroup(e.JID)
}

func ptr(j *types.JID) types.JID {
	if j == nil {
		return types.EmptyJID
	}
	return *j
}

func (r *Real) refreshGroup(j types.JID) (*GroupInfo, error) {
	g, err := r.cli.GetGroupInfo(r.ctx, j)
	if err != nil {
		return nil, err
	}
	info := r.group(g)
	r.st.Batch(func(tx store.Tx) error {
		store.SetGroup(tx, info)
		store.Set(tx, info.JID, "readonly", info.Announce && !info.Admin(r.me()))
		return store.Set(tx, info.JID, "left", false)
	})
	r.send(News{Kind: "chats", Chat: info.JID})
	return info, nil
}

// relink forgets the old keys and offers a new QR code.
func (r *Real) relink() {
	if r.cli != nil {
		r.cli.RemoveEventHandlers()
		r.cli.Disconnect()
		if r.cli.Store.ID != nil {
			r.cli.Store.Delete(r.ctx)
		}
	}
	if err := r.connect(); err != nil && !errors.Is(err, whatsmeow.ErrAlreadyConnected) {
		r.setState(Offline, err.Error())
	}
}

// ---- Notifications ----

func (r *Real) notify(m *Msg, forMe bool) {
	if m.Chat == StatusChat || KindOf(m.Chat) == Channel || time.Now().Unix()-m.At > 120 && m.At != 0 {
		return
	}
	var muted int64
	r.st.Get(m.Chat, "muted", &muted)
	var archived bool
	r.st.Get(m.Chat, "archived", &archived)
	if (muted < 0 || muted > now() || archived) && !forMe {
		return
	}
	title, text := r.name(m.Sender), m.Summary()
	if g := r.st.Group(m.Chat); g != nil {
		title += " in " + g.Name
	}
	r.send(News{Kind: "notify", Chat: m.Chat, ID: m.ID, Who: title, Text: text})
}
