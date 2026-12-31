package engine

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"

	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	. "github.com/JuxtaRYCT/wa/internal/model"
	"github.com/JuxtaRYCT/wa/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var (
	myself = types.NewJID("15550100001", types.DefaultUserServer)
	ada    = types.NewJID("15550100002", types.DefaultUserServer)
	adaLID = types.NewJID("99887766", types.HiddenUserServer)
	kai    = types.NewJID("15550100003", types.DefaultUserServer)
	crew   = types.NewJID("120363000000000001", types.GroupServer)
)

// offline is the real engine with an account, but without a connection.
func offline(t *testing.T) *Real {
	t.Helper()
	dir := t.TempDir()
	log := FileLog{Name: "test", Out: os.Stderr}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	keys, err := openKeys(ctx, filepath.Join(dir, "keys.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	device := keys.NewDevice()
	device.ID, device.LID = &myself, types.NewJID("11223344", types.HiddenUserServer)
	device.Account = &waAdv.ADVSignedDeviceIdentity{Details: []byte{1}, AccountSignatureKey: make([]byte, 32), AccountSignature: make([]byte, 64), DeviceSignature: make([]byte, 64)}
	if err := device.Save(ctx); err != nil {
		t.Fatal(err)
	}
	r := &Real{st: st, keys: keys, log: log, out: make(chan News, 1024), ctx: ctx, stop: stop, active: map[string]string{}, typing: map[string]int64{}, retry: map[string]chan string{}, calls: map[string]types.JID{}}
	r.cli = whatsmeow.NewClient(device, log.Sub("wa"))
	t.Cleanup(r.Close)
	return r
}

func from(chat, sender types.JID, id string, m *waE2E.Message) *events.Message {
	e := &events.Message{RawMessage: m, Info: types.MessageInfo{ID: id, Timestamp: time.Now(), MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsFromMe: sender == myself, IsGroup: chat.Server == types.GroupServer}}}
	e.UnwrapRaw()
	return e
}
func text(s string) *waE2E.Message { return &waE2E.Message{Conversation: &s} }

func TestMessages(t *testing.T) {
	r := offline(t)
	r.handle(from(ada, ada, "A1", text("hello")))
	r.handle(from(ada, ada, "A1", text("hello"))) // the same twice counts once
	r.handle(from(ada, ada, "A2", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("yes, @15550100001"), ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("M1"), Participant: proto.String(myself.String()), QuotedMessage: text("are you there?"), MentionedJID: []string{myself.String()}}}}))
	c := r.st.Chats()[0]
	if c.JID != ada.String() || c.Unread != 2 || !c.Mentioned || c.Preview != "yes, @"+strings.TrimPrefix(Phone(myself.String()), "~") {
		t.Fatalf("%+v", c)
	}
	m := r.st.Message(ada.String(), "A2")
	if m.Quote == nil || !m.Quote.Mine || m.Quote.Text != "are you there?" || len(m.Mentions) != 1 {
		t.Fatalf("%+v", m)
	}
	// Reactions, and taking them back
	react := func(e string) {
		r.handle(from(ada, ada, "R"+e, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: &waCommon.MessageKey{ID: proto.String("A1")}, Text: &e}}))
	}
	react("👍")
	react("🎉")
	if m = r.st.Message(ada.String(), "A1"); len(m.Reacts) != 1 || m.Reacts[0].Emoji != "🎉" {
		t.Fatalf("%+v", m.Reacts)
	}
	react("")
	if m = r.st.Message(ada.String(), "A1"); len(m.Reacts) != 0 {
		t.Fatal("the reaction must be gone")
	}
	// Editing and deleting
	r.handle(from(ada, ada, "E1", &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: &waCommon.MessageKey{ID: proto.String("A1")}, EditedMessage: text("hello!")}}}}))
	if m = r.st.Message(ada.String(), "A1"); m.Text != "hello!" || !m.Edited {
		t.Fatalf("%+v", m)
	}
	if len(r.st.Search("hello", "", "", 10)) != 1 {
		t.Fatal("search does not find the new words")
	}
	r.handle(from(ada, ada, "D1", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: &waCommon.MessageKey{ID: proto.String("A1")}}}))
	if m = r.st.Message(ada.String(), "A1"); m.Kind != "gone" || m.Text != "" || len(r.st.Search("hello", "", "", 10)) != 0 {
		t.Fatalf("a deleted message must be gone: %+v", m)
	}
	if n := len(r.st.Before(ada.String(), nil, 50)); n != 2 {
		t.Fatalf("%d messages instead of 2", n)
	}
}

func TestKinds(t *testing.T) {
	r := offline(t)
	for id, c := range map[string]struct {
		m    *waE2E.Message
		kind string
		line string
	}{
		"1": {&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("sunset"), Width: proto.Uint32(4), Height: proto.Uint32(3), FileLength: proto.Uint64(9)}}, "image", "sunset"},
		"2": {&waE2E.Message{VideoMessage: &waE2E.VideoMessage{GifPlayback: proto.Bool(true)}}, "gif", "GIF"},
		"3": {&waE2E.Message{PtvMessage: &waE2E.VideoMessage{}}, "note", "Video message"},
		"4": {&waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(65)}}, "voice", "1:05"},
		"5": {&waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("a.pdf"), Caption: proto.String("read it")}}}}, "file", "a.pdf"},
		"6": {&waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: text("soon gone")}}, "text", "soon gone"},
		"7": {&waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{FileLength: proto.Uint64(5)}}}}, "image", "view once"},
		"8": {&waE2E.Message{LocationMessage: &waE2E.LocationMessage{Name: proto.String("Pier")}}, "place", "Pier"},
		"9": {&waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Kai"), Vcard: proto.String("BEGIN:VCARD\nTEL;type=CELL;waid=15550100003:+1 555\nEND:VCARD")}}, "contact", "Kai"},
		"a": {&waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{Name: proto.String("Lunch?"), SelectableOptionsCount: proto.Uint32(1), Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("Pizza")}}}}, "poll", "Lunch?"},
		"b": {&waE2E.Message{EventMessage: &waE2E.EventMessage{Name: proto.String("Party"), StartTime: proto.Int64(1)}}, "event", "Party"},
		"c": {&waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{GroupName: proto.String("Crew")}}, "invite", "Crew"},
		"d": {&waE2E.Message{SendPaymentMessage: &waE2E.SendPaymentMessage{}}, "unknown", "Payment"},
	} {
		r.handle(from(ada, ada, id, c.m))
		m := r.st.Message(ada.String(), id)
		if m == nil || m.Kind != c.kind || !strings.Contains(m.Summary(), c.line) {
			t.Errorf("%s: %+v", id, m)
		}
	}
	if m := r.st.Message(ada.String(), "9"); m.People[0].JID != kai.String() {
		t.Errorf("%+v", m.People)
	}
	// Things that are not messages must not show up
	before := len(r.st.Before(ada.String(), nil, 100))
	r.handle(from(ada, ada, "x1", &waE2E.Message{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{}}))
	r.handle(from(ada, ada, "x2", &waE2E.Message{}))
	r.handle(from(ada, ada, "x3", &waE2E.Message{AlbumMessage: &waE2E.AlbumMessage{}}))
	if n := len(r.st.Before(ada.String(), nil, 100)); n != before {
		t.Errorf("%d new messages", n-before)
	}
}

// WhatsApp has two addresses for everybody. They have to end up in one chat.
func TestTwoAddresses(t *testing.T) {
	r := offline(t)
	r.handle(from(adaLID, adaLID, "L1", text("from the hidden address")))
	if c := r.st.Chats(); len(c) != 1 || c[0].JID != adaLID.String() {
		t.Fatalf("%+v", c)
	}
	r.cli.StoreLIDPNMapping(r.ctx, adaLID, ada)
	e := from(adaLID, adaLID, "L2", text("now with the number"))
	e.Info.SenderAlt = ada
	r.handle(e)
	c := r.st.Chats()
	if len(c) != 1 || c[0].JID != ada.String() || c[0].Unread != 2 {
		t.Fatalf("%d chats: %+v", len(c), c[0])
	}
	if all := r.st.Before(ada.String(), nil, 10); len(all) != 2 || all[0].Sender != ada.String() {
		t.Fatalf("%+v", all)
	}
	if k := r.st.Message(ada.String(), "L1"); k.KeyBy != adaLID.String() {
		t.Fatal("answers need the address that WhatsApp used")
	}
}

func TestReceipts(t *testing.T) {
	r := offline(t)
	r.st.Batch(func(tx store.Tx) error {
		store.SetGroup(tx, &GroupInfo{JID: crew.String(), Name: "Crew", Members: []Member{{JID: myself.String()}, {JID: ada.String()}, {JID: kai.String()}}})
		store.Put(tx, &Msg{Chat: crew.String(), ID: "G1", Sender: myself.String(), Mine: true, At: now(), Kind: "text", Text: "hi", State: Sent}, nil)
		store.Put(tx, &Msg{Chat: ada.String(), ID: "P1", Sender: myself.String(), Mine: true, At: now(), Kind: "text", Text: "hi", State: Sent}, nil)
		return nil
	})
	got := func(chat, who types.JID, id string, kind types.ReceiptType) int {
		r.handle(&events.Receipt{MessageSource: types.MessageSource{Chat: chat, Sender: who, IsGroup: chat == crew}, MessageIDs: []string{id}, Timestamp: time.Now(), Type: kind})
		return r.st.Message(chat.String(), id).State
	}
	if s := got(ada, ada, "P1", types.ReceiptTypeRead); s != Read {
		t.Fatal(s)
	}
	if s := got(ada, ada, "P1", types.ReceiptTypeDelivered); s != Read {
		t.Fatal("a late receipt must not take the blue ticks away")
	}
	if s := got(crew, ada, "G1", types.ReceiptTypeRead); s != Sent {
		t.Fatal("one of two is not everybody")
	}
	if s := got(crew, kai, "G1", types.ReceiptTypeRead); s != Read {
		t.Fatal("everybody has read it")
	}
	if n := len(r.st.Receipts(crew.String(), "G1")); n != 2 {
		t.Fatal(n)
	}
}

func TestHistory(t *testing.T) {
	r := offline(t)
	web := func(id string, mine bool, m *waE2E.Message, at int64) *waHistorySync.HistorySyncMsg {
		return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{Key: &waCommon.MessageKey{ID: &id, FromMe: &mine, RemoteJID: proto.String(ada.String())}, Message: m, MessageTimestamp: proto.Uint64(uint64(at)), Status: waWeb.WebMessageInfo_READ.Enum()}}
	}
	newest := web("H3", false, text("third"), 3000)
	newest.Message.Reactions = []*waWeb.Reaction{{Key: &waCommon.MessageKey{FromMe: proto.Bool(true)}, Text: proto.String("❤️")}}
	r.handle(&events.HistorySync{Data: &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum(), Progress: proto.Uint32(100), Pushnames: []*waHistorySync.Pushname{{ID: proto.String(ada.String()), Pushname: proto.String("Ada")}},
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(ada.String()), UnreadCount: proto.Uint32(1), Archived: proto.Bool(true), Pinned: proto.Uint32(5), EphemeralExpiration: proto.Uint32(86400), ConversationTimestamp: proto.Uint64(3000), Messages: []*waHistorySync.HistorySyncMsg{newest, web("H2", true, text("second"), 2000), web("H1", false, text("first"), 1000)}}}}})
	all := r.st.Before(ada.String(), nil, 10)
	if len(all) != 3 || all[0].Text != "first" || all[1].State != Read || !all[1].Mine || len(all[2].Reacts) != 1 || all[2].Reacts[0].By != myself.String() {
		t.Fatalf("%+v", all)
	}
	c := r.st.Chats()[0]
	if c.Name != "~Ada" || c.Unread != 1 || !c.Archived || c.Pinned == 0 || c.Timer != 86400 {
		t.Fatalf("%+v", c)
	}
	// A new message takes a chat out of the archive
	r.handle(from(ada, ada, "N1", text("new")))
	if c := r.st.Chats()[0]; c.Archived || c.Unread != 2 {
		t.Fatalf("%+v", c)
	}
}

func TestDisappearing(t *testing.T) {
	r := offline(t)
	r.handle(from(ada, ada, "T1", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("psst"), ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(60)}}}))
	r.handle(from(ada, ada, "T2", text("stays")))
	if r.st.Expire(time.Now()); len(r.st.Before(ada.String(), nil, 9)) != 2 {
		t.Fatal("too early")
	}
	r.st.Expire(time.Now().Add(2 * time.Minute))
	if all := r.st.Before(ada.String(), nil, 9); len(all) != 1 || all[0].ID != "T2" {
		t.Fatalf("%+v", all)
	}
}

func TestGroupChanges(t *testing.T) {
	r := offline(t)
	r.st.Batch(func(tx store.Tx) error {
		store.SetPerson(tx, Contact{JID: ada.String(), Full: "Ada"})
		store.SetPerson(tx, Contact{JID: kai.String(), Full: "Kai"})
		return nil
	})
	r.groupChange(&events.GroupInfo{JID: crew, Sender: &ada, Timestamp: time.Now(), Name: &types.GroupName{Name: "Boat"}, Join: []types.JID{kai}})
	all := r.st.Before(crew.String(), nil, 9)
	if len(all) != 2 || all[0].Text != "Ada changed the name to “Boat”" || all[1].Text != "Ada added Kai" {
		t.Fatalf("%+v", all)
	}
}

// Broken input must not end the process.
func TestSurprises(t *testing.T) {
	r := offline(t)
	r.handle(&events.Message{})
	r.handle(&events.Receipt{})
	r.handle(&events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{{}, {ID: proto.String("x"), Messages: []*waHistorySync.HistorySyncMsg{{}}}}}})
	r.handle(from(ada, ada, "", nil))
	if s := safeName("../../.ssh/authorized_keys"); s != "authorized_keys" {
		t.Error(s)
	}
	if s := safeName(".\u0000/..\\evil:\n.sh"); strings.ContainsAny(s, "/\\:\n\x00") || strings.HasPrefix(s, ".") {
		t.Error(s)
	}
}

// ---- The background process ----

func TestWindows(t *testing.T) {
	dir := t.TempDir()
	Version = "one"
	var demo *Demo
	done := make(chan error, 1)
	go func() {
		done <- Serve(dir, func() (e Engine, err error) { demo, err = NewDemo(dir); return demo, err })
	}()
	a, err := Dial(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Dial(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if f, _ := os.Stat(socketPath(dir)); f.Mode().Perm()&0o077 != 0 {
		t.Fatalf("others can open the socket: %v", f.Mode())
	}
	for _, name := range []string{"messages.db"} {
		if f, _ := os.Stat(filepath.Join(dir, name)); f.Mode().Perm()&0o077 != 0 {
			t.Fatalf("others can read %s: %v", name, f.Mode())
		}
	}
	ctx := context.Background()
	if err := Serve(dir, nil); err == nil {
		t.Fatal("only one may run")
	}
	demo.Quiet = true
	online := func() (on bool) {
		time.Sleep(60 * time.Millisecond)
		demo.mu.Lock()
		defer demo.mu.Unlock()
		for _, q := range demo.Asked {
			if q.Do == "presence" {
				on = q.On
			}
		}
		return
	}
	if online() {
		t.Fatal("an open window alone does not make you online")
	}
	b.Do(ctx, Req{Do: "focus", On: true})
	if !online() {
		t.Fatal("looking at it does")
	}
	b.Do(ctx, Req{Do: "focus"})
	if online() {
		t.Fatal("still online")
	}
	res, err := a.Do(ctx, Req{Do: "text", Chat: num(3), Text: "over the socket"})
	if err != nil || res.ID == "" {
		t.Fatal(res, err)
	}
	if _, err := a.Do(ctx, Req{Do: "nonsense"}); err == nil {
		t.Fatal("errors must come back")
	}
	wait := func(r *Remote, kind string) News {
		for {
			select {
			case n := <-r.Events():
				if n.Kind == kind {
					return n
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("no %s", kind)
			}
		}
	}
	if n := wait(b, "chat"); n.ID != res.ID || b.Store().Message(num(3), res.ID).Text != "over the socket" {
		t.Fatalf("the other window must see it: %+v", n)
	}
	// Exactly one window tells about a new message, the one used last
	a.Do(ctx, Req{Do: "focus", On: true})
	a.Do(ctx, Req{Do: "focus"})
	b.Do(ctx, Req{Do: "focus"})
	a.Do(ctx, Req{Do: "focus", On: true})
	a.Do(ctx, Req{Do: "focus"})
	demo.Get(&Msg{Chat: num(3), Sender: num(3), Kind: "text", Text: "hi"})
	if x, y := wait(a, "notify"), wait(b, "notify"); !x.On || y.On {
		t.Fatalf("%v %v", x.On, y.On)
	}
	b.Do(ctx, Req{Do: "focus", On: true})
	demo.Get(&Msg{Chat: num(3), Sender: num(3), Kind: "text", Text: "hi"})
	if x, y := wait(a, "notify"), wait(b, "notify"); x.On || y.On {
		t.Fatal("no note while you look at a window")
	}
	// The number of chats with something new, for a ribbon
	time.Sleep(400 * time.Millisecond)
	data, _ := os.ReadFile(filepath.Join(dir, "unread"))
	if n, m := demo.st.Waiting(); n == 0 || string(data) != fmt.Sprintf("%d %d 1\n", n, m) {
		t.Fatalf("%q, but %d %d", data, n, m)
	}
	a.Do(ctx, Req{Do: "show", Chat: num(4)})
	if n := wait(b, "show"); n.Chat != num(4) {
		t.Fatal(n)
	}
	a.Do(ctx, Req{Do: "quit"})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("it does not end")
	}
}

// ---- Media ----

func TestPrepare(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg")
	}
	dir, ctx := t.TempDir(), context.Background()
	photo := filepath.Join(dir, "p.png")
	writePNG(photo, image.NewRGBA(image.Rect(0, 0, 3000, 1500)))
	sound, film := filepath.Join(dir, "s.wav"), filepath.Join(dir, "f.mov")
	for _, a := range [][]string{{"-f", "lavfi", "-i", "sine=duration=2", sound}, {"-f", "lavfi", "-i", "testsrc=duration=2:size=641x361:rate=10", "-f", "lavfi", "-i", "sine=duration=2", film}} {
		if _, err := run(ctx, "ffmpeg", append([]string{"-v", "error", "-y"}, a...)...); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		path, kind string
		ok         func(p *prepared) bool
	}{
		{photo, "", func(p *prepared) bool {
			return p.kind == "image" && p.w == 1600 && p.h == 800 && p.mime == "image/jpeg" && len(p.thumb) > 0 && len(p.thumb) < 20_000
		}},
		{photo, "file", func(p *prepared) bool { return p.kind == "file" && p.mime == "image/png" }},
		{photo, "sticker", func(p *prepared) bool {
			return p.mime == "image/webp" && bytes.HasPrefix(p.data, []byte("RIFF")) && !p.moves && len(p.data) <= 100<<10
		}},
		{film, "sticker", func(p *prepared) bool {
			return p.moves && len(p.data) <= 500<<10 && bytes.Contains(p.data[:64], []byte("ANIM"))
		}},
		{sound, "voice", func(p *prepared) bool {
			return p.seconds == 2 && len(p.wave) == 64 && bytes.HasPrefix(p.data, []byte("OggS"))
		}},
		{film, "", func(p *prepared) bool {
			return p.kind == "video" && p.seconds == 2 && p.w%2 == 0 && p.h%2 == 0 && p.w > 600 && len(p.thumb) > 0
		}},
		{film, "note", func(p *prepared) bool { return p.w == 480 && p.h == 480 }},
	} {
		t.Run(filepath.Base(c.path)+"-"+c.kind, func(t *testing.T) {
			t.Parallel()
			p, err := prepare(ctx, c.path, c.kind, false)
			if err != nil {
				t.Fatal(err)
			}
			if !c.ok(p) {
				t.Fatalf("%s %s %dx%d %d s, %d bytes, thumb %d, wave %d, moves %v", p.kind, p.mime, p.w, p.h, p.seconds, len(p.data), len(p.thumb), len(p.wave), p.moves)
			}
		})
	}
	if _, err := prepare(ctx, dir, "", false); err == nil {
		t.Error("a folder is not a file")
	}
	_ = png.Encode
}
