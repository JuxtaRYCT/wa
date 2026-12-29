package engine

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	. "github.com/JuxtaRYCT/wa/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

var vcardPhone = regexp.MustCompile(`(?im)^(?:item\d+\.)?TEL([^:\n]*):(.+)$`)
var vcardUser = regexp.MustCompile(`(?i)waid=(\d+)`)

// contextOf finds the part of a message that says what it answers and whom it mentions.
func contextOf(m *waE2E.Message) *waE2E.ContextInfo {
	type has interface{ GetContextInfo() *waE2E.ContextInfo }
	for _, part := range []has{m.GetExtendedTextMessage(), m.GetImageMessage(), m.GetVideoMessage(), m.GetPtvMessage(), m.GetAudioMessage(), m.GetDocumentMessage(), m.GetStickerMessage(),
		m.GetLocationMessage(), m.GetLiveLocationMessage(), m.GetContactMessage(), m.GetContactsArrayMessage(), pollOf(m), m.GetEventMessage(), m.GetGroupInviteMessage(),
		m.GetListMessage(), m.GetButtonsMessage(), m.GetTemplateMessage(), m.GetInteractiveMessage(), m.GetNewsletterAdminInviteMessage()} {
		if c := part.GetContextInfo(); c != nil {
			return c
		}
	}
	return nil
}

func pollOf(m *waE2E.Message) *waE2E.PollCreationMessage {
	for _, p := range []*waE2E.PollCreationMessage{m.GetPollCreationMessage(), m.GetPollCreationMessageV2(), m.GetPollCreationMessageV3(), m.GetPollCreationMessageV5(), m.GetPollCreationMessageV6()} {
		if p != nil {
			return p
		}
	}
	return m.GetPollCreationMessageV4().GetMessage().GetPollCreationMessage()
}

// unwrap takes messages out of their envelopes: disappearing, view once, with caption.
func unwrap(m *waE2E.Message) (inner *waE2E.Message, once bool) {
	for i := 0; i < 5 && m != nil; i++ {
		var next *waE2E.Message
		for _, w := range []*waE2E.FutureProofMessage{m.GetEphemeralMessage(), m.GetDocumentWithCaptionMessage(), m.GetLottieStickerMessage(), m.GetGroupMentionedMessage(), m.GetBotInvokeMessage(), m.GetBotForwardedMessage(),
			m.GetAssociatedChildMessage(), m.GetSpoilerMessage(), m.GetGroupStatusMessage(), m.GetGroupStatusMessageV2(), m.GetQuestionMessage(), m.GetQuestionReplyMessage(), m.GetStatusAddYours(), m.GetLimitSharingMessage(), m.GetAudioStickerMessage()} {
			if w.GetMessage() != nil {
				next = w.GetMessage()
			}
		}
		for _, w := range []*waE2E.FutureProofMessage{m.GetViewOnceMessage(), m.GetViewOnceMessageV2(), m.GetViewOnceMessageV2Extension()} {
			if w.GetMessage() != nil {
				next, once = w.GetMessage(), true
			}
		}
		if s := m.GetDeviceSentMessage().GetMessage(); s != nil {
			next = s
		}
		if next == nil {
			break
		}
		m = next
	}
	return m, once
}

func seconds(v uint32) int { return int(v) }

// fill puts the content of a WhatsApp message into ours. It returns false for messages that
// are not meant to be seen, like keys.
func (r *Real) fill(out *Msg, m *waE2E.Message) bool {
	m, once := unwrap(m)
	if m == nil {
		return false
	}
	out.Once = out.Once || once
	switch {
	case m.Conversation != nil:
		out.Kind, out.Text = "text", m.GetConversation()
	case m.ExtendedTextMessage != nil:
		e := m.ExtendedTextMessage
		out.Kind, out.Text = "text", e.GetText()
		out.Color = e.GetBackgroundArgb()
		if e.GetMatchedText() != "" && (e.GetTitle() != "" || e.GetDescription() != "") {
			out.Link = &Link{URL: e.GetMatchedText(), Title: e.GetTitle(), Text: e.GetDescription(), Thumb: e.GetJPEGThumbnail()}
		}
	case m.ImageMessage != nil || m.InstantImageMessage != nil:
		i := m.ImageMessage
		if i == nil {
			i = m.InstantImageMessage
		}
		out.Kind, out.Text, out.Once = "image", i.GetCaption(), out.Once || i.GetViewOnce()
		out.Media = &Media{Mime: i.GetMimetype(), Size: int64(i.GetFileLength()), W: int(i.GetWidth()), H: int(i.GetHeight()), Thumb: i.GetJPEGThumbnail()}
	case m.VideoMessage != nil, m.PtvMessage != nil, m.InstantVideoMessage != nil:
		v, kind := m.VideoMessage, "video"
		if v == nil {
			v = m.InstantVideoMessage
		}
		if m.PtvMessage != nil {
			v, kind = m.PtvMessage, "note"
		} else if v.GetGifPlayback() {
			kind = "gif"
		}
		out.Kind, out.Text, out.Once = kind, v.GetCaption(), out.Once || v.GetViewOnce()
		out.Media = &Media{Mime: v.GetMimetype(), Size: int64(v.GetFileLength()), W: int(v.GetWidth()), H: int(v.GetHeight()), Seconds: seconds(v.GetSeconds()), Thumb: v.GetJPEGThumbnail()}
	case m.AudioMessage != nil:
		a := m.AudioMessage
		out.Kind, out.Once = "audio", out.Once || a.GetViewOnce()
		if a.GetPTT() {
			out.Kind = "voice"
		}
		out.Media = &Media{Mime: a.GetMimetype(), Size: int64(a.GetFileLength()), Seconds: seconds(a.GetSeconds()), Wave: a.GetWaveform()}
	case m.DocumentMessage != nil:
		d := m.DocumentMessage
		name := d.GetFileName()
		if name == "" {
			name = d.GetTitle()
		}
		out.Kind, out.Text = "file", d.GetCaption()
		if out.Text == name {
			out.Text = ""
		}
		out.Media = &Media{Mime: d.GetMimetype(), Name: name, Size: int64(d.GetFileLength()), Pages: int(d.GetPageCount()), Thumb: d.GetJPEGThumbnail()}
	case m.StickerMessage != nil:
		s := m.StickerMessage
		out.Kind = "sticker"
		out.Media = &Media{Mime: s.GetMimetype(), Size: int64(s.GetFileLength()), W: int(s.GetWidth()), H: int(s.GetHeight()), Moves: s.GetIsAnimated(), Thumb: s.GetPngThumbnail()}
	case m.LocationMessage != nil:
		l := m.LocationMessage
		out.Kind, out.Text = "place", l.GetComment()
		out.Place = &Place{Lat: l.GetDegreesLatitude(), Lon: l.GetDegreesLongitude(), Name: l.GetName(), Address: l.GetAddress(), Live: l.GetIsLive()}
		if len(l.GetJPEGThumbnail()) > 0 {
			out.Media = &Media{Thumb: l.GetJPEGThumbnail()}
		}
	case m.LiveLocationMessage != nil:
		l := m.LiveLocationMessage
		out.Kind, out.Text = "live", l.GetCaption()
		out.Place = &Place{Lat: l.GetDegreesLatitude(), Lon: l.GetDegreesLongitude(), Live: true}
	case m.ContactMessage != nil:
		out.Kind, out.People = "contact", []Card{card(m.ContactMessage)}
	case m.ContactsArrayMessage != nil:
		out.Kind = "contact"
		for _, c := range m.ContactsArrayMessage.GetContacts() {
			out.People = append(out.People, card(c))
		}
	case pollOf(m) != nil:
		p := pollOf(m)
		out.Kind, out.Poll = "poll", &Poll{Question: p.GetName(), Many: p.GetSelectableOptionsCount() != 1}
		for _, o := range p.GetOptions() {
			out.Poll.Options = append(out.Poll.Options, o.GetOptionName())
		}
	case m.EventMessage != nil:
		e := m.EventMessage
		place := e.GetLocation().GetName()
		if place == "" {
			place = e.GetLocation().GetAddress()
		}
		out.Kind, out.Event = "event", &Event{Name: e.GetName(), Text: e.GetDescription(), Place: place, Link: e.GetJoinLink(), From: e.GetStartTime(), To: e.GetEndTime(), Cancelled: e.GetIsCanceled()}
	case m.GroupInviteMessage != nil:
		g := m.GroupInviteMessage
		out.Kind, out.Text = "invite", g.GetCaption()
		out.Invite = &Invite{Group: g.GetGroupJID(), Code: g.GetInviteCode(), Name: g.GetGroupName(), Expires: g.GetInviteExpiration()}
	case m.NewsletterAdminInviteMessage != nil:
		n := m.NewsletterAdminInviteMessage
		out.Kind, out.Text = "invite", n.GetCaption()
		out.Invite = &Invite{Group: n.GetNewsletterJID(), Name: n.GetNewsletterName(), Expires: n.GetInviteExpiration(), Channel: true}
	case m.CallLogMesssage != nil:
		c := m.CallLogMesssage
		out.Kind, out.Text = "call", "Voice call"
		if c.GetIsVideo() {
			out.Text = "Video call"
		}
		switch c.GetCallOutcome() {
		case waE2E.CallLogMessage_MISSED, waE2E.CallLogMessage_SILENCED_BY_DND, waE2E.CallLogMessage_SILENCED_UNKNOWN_CALLER:
			out.Text = "Missed " + strings.ToLower(out.Text)
		case waE2E.CallLogMessage_REJECTED:
			out.Text += ", declined"
		default:
			if c.GetDurationSecs() > 0 {
				out.Text += ", " + Length(int(c.GetDurationSecs()))
			}
		}
	case m.ScheduledCallCreationMessage != nil:
		c := m.ScheduledCallCreationMessage
		out.Kind, out.Event = "event", &Event{Name: c.GetTitle(), Text: "Planned call", From: c.GetScheduledTimestampMS() / 1000}
	case m.ListMessage != nil:
		l := m.ListMessage
		out.Kind, out.Text = "text", lines(l.GetTitle(), l.GetDescription(), l.GetFooterText())
		for _, s := range l.GetSections() {
			for _, row := range s.GetRows() {
				out.Buttons = append(out.Buttons, row.GetTitle())
			}
		}
	case m.ButtonsMessage != nil:
		b := m.ButtonsMessage
		out.Kind, out.Text = "text", lines(b.GetText(), b.GetContentText(), b.GetFooterText())
		for _, x := range b.GetButtons() {
			out.Buttons = append(out.Buttons, x.GetButtonText().GetDisplayText())
		}
	case m.TemplateMessage != nil:
		t := m.TemplateMessage.GetHydratedTemplate()
		if t == nil {
			t = m.TemplateMessage.GetHydratedFourRowTemplate()
		}
		out.Kind, out.Text = "text", lines(t.GetHydratedTitleText(), t.GetHydratedContentText(), t.GetHydratedFooterText())
		for _, b := range t.GetHydratedButtons() {
			for _, name := range []string{b.GetQuickReplyButton().GetDisplayText(), b.GetUrlButton().GetDisplayText(), b.GetCallButton().GetDisplayText()} {
				if name != "" {
					out.Buttons = append(out.Buttons, name)
				}
			}
		}
	case m.InteractiveMessage != nil:
		i := m.InteractiveMessage
		out.Kind, out.Text = "text", lines(i.GetHeader().GetTitle(), i.GetBody().GetText(), i.GetFooter().GetText())
	case m.ListResponseMessage != nil:
		out.Kind, out.Text = "text", m.ListResponseMessage.GetTitle()
	case m.ButtonsResponseMessage != nil:
		out.Kind, out.Text = "text", m.ButtonsResponseMessage.GetSelectedDisplayText()
	case m.TemplateButtonReplyMessage != nil:
		out.Kind, out.Text = "text", m.TemplateButtonReplyMessage.GetSelectedDisplayText()
	case m.InteractiveResponseMessage != nil:
		out.Kind, out.Text = "text", m.InteractiveResponseMessage.GetBody().GetText()
	case m.ProductMessage != nil:
		p := m.ProductMessage.GetProduct()
		out.Kind, out.Text = "text", lines(p.GetTitle(), p.GetDescription(), m.ProductMessage.GetBody())
	case m.OrderMessage != nil:
		out.Kind, out.Text = "text", lines("Order", m.OrderMessage.GetOrderTitle(), m.OrderMessage.GetMessage())
	case m.StickerPackMessage != nil:
		out.Kind, out.Text = "text", "Sticker pack: "+m.StickerPackMessage.GetName()
	case m.SendPaymentMessage != nil, m.RequestPaymentMessage != nil, m.PaymentInviteMessage != nil, m.InvoiceMessage != nil:
		out.Kind, out.Text = "unknown", "Payment, open it on your phone"
	case m.ProtocolMessage != nil, m.SenderKeyDistributionMessage != nil, m.ReactionMessage != nil, m.EncReactionMessage != nil, m.PollUpdateMessage != nil, m.PinInChatMessage != nil, m.KeepInChatMessage != nil,
		m.AlbumMessage != nil, m.EncEventResponseMessage != nil, m.SecretEncryptedMessage != nil, m.MessageHistoryBundle != nil, m.MessageHistoryNotice != nil, m.PlaceholderMessage != nil, m.StatusMentionMessage != nil,
		m.GroupStatusMentionMessage != nil, m.StickerSyncRmrMessage != nil, m.Call != nil, m.Chat != nil, m.EncCommentMessage != nil, m.PollAddOptionMessage != nil, m.GroupRootKeyShare != nil, m.RootSecretDistributeMessage != nil:
		return false
	default:
		if proto.Size(m) == 0 || (m.MessageContextInfo != nil && proto.Size(m) == proto.Size(&waE2E.Message{MessageContextInfo: m.MessageContextInfo})) {
			return false
		}
		out.Kind = "unknown"
	}
	if out.Once && out.Media != nil && !out.Mine && out.Media.Size == 0 {
		out.Kind = "hidden"
	}
	if c := contextOf(m); c != nil {
		out.Forward = int(c.GetForwardingScore())
		if c.GetIsForwarded() && out.Forward == 0 {
			out.Forward = 1
		}
		for _, j := range c.GetMentionedJID() {
			if canon := r.canon(parse(j)); canon != "" {
				out.Mentions = append(out.Mentions, canon)
				out.Text = strings.ReplaceAll(out.Text, "@"+user(j), "@"+user(canon))
			}
		}
		if exp := c.GetExpiration(); exp > 0 && out.Expires == 0 {
			out.Expires = out.At + int64(exp)
		}
		if c.GetStanzaID() != "" && c.GetQuotedMessage() != nil {
			q := &Msg{Chat: out.Chat}
			by := r.canon(parse(c.GetParticipant()))
			r.fill(q, c.GetQuotedMessage())
			out.Quote = &Quote{ID: c.GetStanzaID(), Sender: by, Kind: q.Kind, Text: q.Summary(), Mine: by == r.me()}
			if q.Media != nil {
				out.Quote.Thumb = q.Media.Thumb
			}
			if remote := c.GetRemoteJID(); remote != "" {
				if j := r.canon(parse(remote)); j != out.Chat {
					out.Quote.Chat = j
				}
			}
		}
	}
	return true
}

func user(jid string) string { u, _, _ := strings.Cut(jid, "@"); return u }

func lines(all ...string) string {
	var out []string
	for _, l := range all {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func card(c *waE2E.ContactMessage) Card {
	out := Card{Name: c.GetDisplayName(), VCard: c.GetVcard()}
	if m := vcardPhone.FindStringSubmatch(c.GetVcard()); m != nil {
		out.Phone = strings.TrimSpace(m[2])
		if u := vcardUser.FindStringSubmatch(m[1]); u != nil {
			out.JID = u[1] + "@s.whatsapp.net"
		}
	}
	return out
}

// vcard writes a contact the way phones read it.
func vcard(c Contact) string {
	name := strings.NewReplacer("\n", " ", "\r", " ", ";", " ").Replace(strings.TrimPrefix(c.Name(), "~"))
	number := user(c.JID)
	return fmt.Sprintf("BEGIN:VCARD\nVERSION:3.0\nN:;%s;;;\nFN:%s\nTEL;type=CELL;type=VOICE;waid=%s:+%s\nEND:VCARD", name, name, number, number)
}

func now() int64 { return time.Now().Unix() }
