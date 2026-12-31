package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
	"github.com/JuxtaRYCT/wa/internal/store"
)

const trip = "120363000000000001@g.us"

func jid(n string) string { return "1555010" + n + "@s.whatsapp.net" }

func TestWriting(t *testing.T) {
	b := start(t, 150, 44)
	b.click("Ada Moreau")
	if b.asked("read").Chat != jid("0002") || b.asked("open").Chat != jid("0002") {
		t.Fatal("opening a chat must mark it as read")
	}
	b.keys("Hello *there*<alt+enter>second line<enter>")
	if q := b.asked("text"); q.Text != "Hello *there*\nsecond line" || q.Chat != jid("0002") {
		t.Fatalf("%+v", q)
	}
	b.has("Hello there", "second line")
	if b.asked("typing").Text != "typing" {
		t.Fatal("others must see that you type")
	}
	b.keys("on my wayy<backspace><ctrl+w>path :rocket")
	b.has("rocket")
	b.keys("<enter>")
	if s := b.a.text.String(); s != "on my path 🚀" {
		t.Fatalf("%q", s)
	}
	b.keys("<ctrl+u><esc>")
	b.click("Kai Lindqvist")
	b.keys("unfinished")
	b.click("Mum")
	b.has("Draft: unfinished")
	b.click("Kai Lindqvist")
	if b.a.text.String() != "unfinished" {
		t.Fatal("the draft is lost")
	}
}

func TestAnswerEditDelete(t *testing.T) {
	b := start(t, 150, 44)
	b.click("Ada Moreau")
	b.keys("first try<enter>")
	b.keys("<up>")
	if b.a.focus != "chat" || b.a.selected() == nil || b.a.selected().Text != "first try" {
		t.Fatal("up must select the last message")
	}
	b.keys("E")
	b.has("Editing")
	b.keys(" again<enter>")
	if q := b.asked("edit"); q.Text != "first try again" {
		t.Fatalf("%+v", q)
	}
	b.has("first try again", "edited")
	b.keys("<up><up>r")
	b.keys("yes!<enter>")
	if q := b.asked("text"); q.Text != "yes!" || q.Quote == "" {
		t.Fatalf("%+v", q)
	}
	b.keys("<up>d")
	b.has("Delete this message?", "Delete for everyone")
	b.keys("<tab><enter>")
	b.asked("revoke")
	b.has("You deleted this message")
	b.keys("<up>d<enter>")
	b.asked("delete")
	b.hasNot("You deleted this message")
}

func TestMessageActions(t *testing.T) {
	b := start(t, 150, 44)
	b.click("Ada Moreau")
	b.right("Haha, number four")
	b.click("React")
	b.keys("<right><enter>")
	if q := b.asked("react"); q.Text != "❤️" {
		t.Fatalf("%+v", q)
	}
	b.has("❤️")
	b.right("Haha, number four")
	b.click("Star")
	if !b.asked("star").On {
		t.Fatal("not starred")
	}
	b.right("Haha, number four")
	b.click("Copy")
	if b.copied != "Haha, number four saved me last week" {
		t.Fatalf("%q", b.copied)
	}
	b.right("Haha, number four")
	b.click("Pin")
	b.click("7 days")
	if q := b.asked("pin_message"); q.N != 7*86400 || !q.On {
		t.Fatalf("%+v", q)
	}
	b.right("Haha, number four")
	b.click("Forward")
	b.keys("mum<enter><ctrl+s>")
	if q := b.asked("forward"); len(q.People) != 1 || q.People[0] != jid("0007") || len(q.IDs) != 1 {
		t.Fatalf("%+v", q)
	}
	b.has("Forwarded")
	if b.a.open != jid("0007") {
		t.Fatal("forwarding to one chat must open it")
	}
	b.keys("<alt+6>")
	b.has("Starred messages", "Haha, number four")
	b.keys("<enter>")
	if b.a.open != jid("0002") || b.a.sel == "" {
		t.Fatal("a starred message must lead to its chat")
	}
	b.keys("v<up>v<up>c")
	if !strings.Contains(b.copied, "\n") {
		t.Fatalf("two messages: %q", b.copied)
	}
	b.keys("i")
	b.has("Message info")
}

func TestGroup(t *testing.T) {
	b := start(t, 170, 60)
	b.click("Island trip")
	b.keys("hey @ka<enter>are you up?<enter>")
	if q := b.asked("text"); q.Text != "hey @15550100003 are you up?" || len(q.People) != 1 || q.People[0] != jid("0003") {
		t.Fatalf("%+v", q)
	}
	b.has("hey @Kai are you up?")
	b.click("Which ferry?")
	b.click("Saturday 7:00")
	if q := b.asked("vote"); len(q.IDs) != 1 || q.IDs[0] != "Saturday 7:00" {
		t.Fatalf("%+v", q)
	}
	b.click("4 votes")
	b.has("Answers", "Saturday 7:00")
	b.keys("<esc><esc>")
	b.a.scroll = 0
	b.click("Not going")
	if b.asked("answer_event").Text != "not going" {
		t.Fatal("no answer to the event")
	}
	b.keys("<ctrl+o>")
	b.click("Poll")
	b.keys("Lunch?<tab>Pizza<tab>Soup<tab>Rice<ctrl+s>")
	if q := b.asked("poll"); q.Text != "Lunch?" || len(q.IDs) != 3 || q.On {
		t.Fatalf("%+v", q)
	}
	b.has("Lunch?", "Pizza")
	b.keys("<ctrl+o>")
	b.click("Event")
	b.keys("Sunrise walk<ctrl+s>")
	if q := b.asked("event"); q.Text != "Sunrise walk" || q.Options["from"] == "" {
		t.Fatalf("%+v", q)
	}
	b.keys("<ctrl+o>")
	b.click("Location")
	b.keys("https://www.google.com/maps/place/X/@48.3904,-4.4861,17z<tab>Pier<ctrl+s>")
	if q := b.asked("place"); q.Options["lat"] != "48.3904" || q.Options["lon"] != "-4.4861" || q.Text != "Pier" {
		t.Fatalf("%+v", q)
	}
	b.keys("<ctrl+o>")
	b.click("Contact")
	b.keys("noor<enter><ctrl+s>")
	if q := b.asked("contact"); len(q.People) != 1 || q.People[0] != jid("0004") {
		t.Fatalf("%+v", q)
	}
}

func TestGroupInfo(t *testing.T) {
	b := start(t, 170, 90)
	b.click("Island trip")
	b.keys("<ctrl+d>")
	b.has("5 members", "Ferry on Friday", "owner")
	b.click("write messages")
	if !b.asked("group_announce").On {
		t.Fatal("not set")
	}
	b.click("Change the name")
	b.keys("<ctrl+u>Boat trip<enter>")
	if b.asked("group_name").Text != "Boat trip" {
		t.Fatal("not renamed")
	}
	b.has("Boat trip")
	b.click("Add members")
	b.keys("theo<enter><ctrl+s>")
	if q := b.asked("group_add"); len(q.People) != 1 || q.People[0] != jid("0006") {
		t.Fatalf("%+v", q)
	}
	b.info("Kai Lindqvist")
	b.click("Make admin")
	if b.asked("group_promote").People[0] != jid("0003") {
		t.Fatal("wrong person")
	}
	b.info("Kai Lindqvist")
	b.click("Remove from the group")
	b.keys("<enter>")
	b.asked("group_remove")
	b.click("Invitation link")
	b.has("https://chat.whatsapp.com/DemoLink")
	b.keys("c<esc>")
	if b.copied != "https://chat.whatsapp.com/DemoLink" {
		t.Fatal("link not copied")
	}
	b.click("Leave the group")
	b.keys("<enter>")
	b.asked("group_leave")
	b.has("You are not in this group any more")
}

func TestChatMenu(t *testing.T) {
	b := start(t, 150, 50)
	for _, c := range []struct{ item, then, do string }{{"Mark as unread", "", "unread"}, {"Pin", "", "pin"}, {"Archive", "", "archive"}, {"Take out of the archive", "", "archive"}, {"Mute", "1 week", "mute"}, {"Disappearing messages", "90 days", "timer"}, {"Lists and labels", "Family", "label"}, {"Clear", "Clear all", "clear"}, {"Block", "Block", "block"}, {"Lock", "", "lock"}} {
		if c.item == "Take out of the archive" {
			b.click("Archived")
		}
		b.right("Kai Lindqvist")
		b.click(c.item)
		if c.then != "" {
			b.click(c.then)
		}
		if q := b.asked(c.do); q.Chat != jid("0003") && q.Who != jid("0003") {
			t.Fatalf("%s: %+v", c.item, q)
		}
		if c.item == "Take out of the archive" {
			b.click("󰁍  Archived")
		}
	}
	b.hasNot("Kai Lindqvist")
	b.has("Locked")
	b.click("Locked")
	b.has("Kai Lindqvist")
}

func TestNewChats(t *testing.T) {
	b := start(t, 150, 50)
	b.keys("<ctrl+n>n")
	b.keys("49 170 1234567<enter>")
	if b.asked("check").Text != "+49 170 1234567" || b.a.open != "491701234567@s.whatsapp.net" {
		t.Fatal(b.a.open)
	}
	b.keys("<ctrl+n>g")
	b.keys("ada<enter>kai<enter><ctrl+s>")
	b.keys("Sailing<ctrl+s>")
	if q := b.asked("group_create"); q.Text != "Sailing" || len(q.People) != 2 {
		t.Fatalf("%+v", q)
	}
	b.has("Sailing", "3 members")
	b.keys("<ctrl+n>j")
	b.keys("https://chat.whatsapp.com/abc<enter>")
	b.has("Harbour swimmers", "23 members")
	b.keys("<enter>")
	b.asked("join")
	b.keys("<ctrl+n>k")
	b.keys("Lena<tab><ctrl+u>+49 171 7654321<ctrl+s>")
	if q := b.asked("add_contact"); q.Text != "Lena" || q.Who != "491717654321@s.whatsapp.net" {
		t.Fatalf("%+v", q)
	}
	b.keys("<ctrl+t>noo<enter>")
	if b.a.open != jid("0004") {
		t.Fatal("jump does not work")
	}
}

func TestPages(t *testing.T) {
	b := start(t, 150, 44)
	b.keys("<alt+2>")
	b.has("Your status", "Noor Haddad", "Kai Lindqvist")
	b.click("Noor Haddad")
	b.has("First roll from the new camera")
	if b.asked("status_seen").ID == "" {
		t.Fatal("not seen")
	}
	b.keys("<right>")
	b.has("Next stop: darkroom")
	b.keys("r")
	b.keys("nice<enter>")
	if q := b.asked("text"); q.Chat != jid("0004") || q.From != StatusChat || q.Quote == "" {
		t.Fatalf("an answer to a status goes to its author: %+v", q)
	}
	b.has("Status")
	b.keys("<alt+2>")
	b.click("󰐕")
	b.keys("t")
	b.keys("Hello world<tab><right><ctrl+s>")
	if q := b.asked("status_text"); q.Text != "Hello world" || uint32(q.N) != statusColors[1].c {
		t.Fatalf("%+v", q)
	}
	b.keys("<alt+3>")
	b.click("Tide & Weather")
	b.has("12 408 followers", "High tide", "214", "Only the owner writes here")
	b.keys("<up>e<enter>")
	if b.asked("react").Chat != "120363000000000010@newsletter" {
		t.Fatal("no reaction in the channel")
	}
	b.keys("<alt+4>")
	b.has("Harbour neighbourhood", "Book club")
	b.click("Harbour neighbourhood")
	b.has("Groups in this community")
	b.keys("<esc><alt+5>")
	b.has("Missed", "12:41", "Declined")
	b.d.Say(engine.News{Kind: "call", Chat: jid("0003"), ID: "CALL9", Text: "ringing", On: true})
	b.wait()
	b.has("Video call. Answer it on your phone")
	b.top("Decline")
	if b.asked("reject_call").ID != "CALL9" {
		t.Fatal("not declined")
	}
}

func TestSettings(t *testing.T) {
	b := start(t, 150, 50)
	b.keys("<alt+7>")
	b.click("Privacy")
	b.has("Last seen", "Blue ticks")
	b.click("Last seen")
	b.click("Nobody")
	if q := b.asked("set_privacy"); q.Text != "last" || q.Who != "none" {
		t.Fatalf("%+v", q)
	}
	b.keys("<esc>")
	b.click("Colors")
	b.has("Classic")
	b.click("Your QR code")
	b.has("wa.me/qr")
	b.keys("<esc>")
	b.click("Robin")
	b.keys("a")
	b.keys("<ctrl+u>At sea<enter>")
	if b.asked("profile_about").Text != "At sea" {
		t.Fatal("about not changed")
	}
	b.click("Blocked contacts")
	b.click("Block somebody")
	b.keys("theo<enter><enter>")
	if q := b.asked("block"); q.Who != jid("0006") || !q.On {
		t.Fatalf("%+v", q)
	}
	b.keys("<esc>")
	b.click("Space used")
	b.has("Downloads of all chats")
}

func TestFiles(t *testing.T) {
	b := start(t, 150, 44)
	dir := t.TempDir()
	path := filepath.Join(dir, "my notes.txt")
	os.WriteFile(path, []byte("hello"), 0o600)
	b.click("Kai Lindqvist")
	b.a.Paste(strings.ReplaceAll(path, " ", "\\ "))
	b.has("my notes.txt", "5 B")
	b.keys("read this<enter>")
	if q := b.asked("file"); q.Path != path || q.Text != "read this" {
		t.Fatalf("%+v", q)
	}
	b.has("my notes.txt", "read this")
	b.click("my notes.txt")
	if len(b.opened) != 1 {
		t.Fatal("a click must open the file")
	}
	evil := filepath.Join(dir, "invoice.command")
	os.WriteFile(evil, []byte("x"), 0o600)
	b.d.Get(&Msg{Chat: jid("0003"), Sender: jid("0003"), Kind: "file", Media: &Media{Name: "invoice.command", Path: evil}})
	b.wait()
	b.click("invoice.command")
	b.has("This file can run programs")
	b.keys("<enter>")
	if last := b.opened[len(b.opened)-1]; last != dir {
		t.Fatalf("only the folder may be opened, not %s", last)
	}
	b.a.Paste("just /text and words")
	if b.a.text.String() != "just /text and words" {
		t.Fatal("text must stay text")
	}
}

func TestNews(t *testing.T) {
	b := start(t, 150, 44)
	b.click("Ada Moreau")
	b.d.Get(&Msg{Chat: jid("0006"), Sender: jid("0006"), Kind: "text", Text: "Squash?"})
	b.wait()
	b.has("Theo Brandt", "Squash?")
	b.click("Squash?")
	if b.a.open != jid("0006") {
		t.Fatal("a click on the note must open the chat")
	}
	b.d.Say(engine.News{Kind: "typing", Chat: jid("0006"), Who: jid("0006"), Text: "typing"})
	b.d.Say(engine.News{Kind: "presence", Who: jid("0002"), On: true})
	b.wait()
	b.has("typing…")
	b.click("Ada Moreau")
	b.has("online")
	b.a.Focus(false)
	b.d.Get(&Msg{Chat: jid("0002"), Sender: jid("0002"), Kind: "text", Text: "are you there"})
	b.wait()
	if c := b.a.byJID[jid("0002")]; c.Unread != 1 {
		t.Fatal("a message you did not see must stay unread")
	}
	b.a.Focus(true)
	b.wait()
	if c := b.a.byJID[jid("0002")]; c.Unread != 0 {
		t.Fatal("it must be read when you come back")
	}
	b.d.Say(engine.News{Kind: "state", Who: engine.Offline})
	b.wait()
	b.has("Offline")
}

// What stands in the open chat is read, also when it comes in while you look at it.
func TestReading(t *testing.T) {
	b := start(t, 150, 40)
	unread := func(chat string) (n int) { b.d.Store().Get(chat, "unread", &n); return }
	comes := func(chat, id string) {
		b.d.Store().Batch(func(tx store.Tx) error {
			store.Put(tx, &Msg{Chat: chat, ID: id, Sender: chat, At: b.a.Now().Unix(), Kind: "text", Text: "text " + id}, nil)
			store.Touch(tx, chat, "", b.a.Now().Unix())
			store.Arrived(tx, chat, b.a.Now().Unix(), false)
			return nil
		})
		b.a.news(engine.News{Kind: "chat", Chat: chat, ID: id, On: true})
		b.screen()
		b.wait()
	}
	ada := jid("0002")
	b.a.openChat(ada)
	b.screen()
	b.wait()
	comes(ada, "R1")
	if n := unread(ada); n != 0 {
		t.Fatalf("%d unread in the chat you look at", n)
	}
	b.a.Focus(false)
	comes(ada, "R2")
	if n := unread(ada); n != 1 {
		t.Fatalf("read without anybody looking: %d", n)
	}
	b.keys("x") // some terminals don't tell that they have the focus
	b.screen()
	b.wait()
	if n := unread(ada); n != 0 {
		t.Fatalf("%d unread after typing", n)
	}
	b.a.reload()
	b.a.do(engine.Req{Do: "unread", Chat: ada}, "")
	b.wait()
	b.screen()
	b.wait()
	if !b.a.byJID[ada].Marked {
		t.Fatal("a mark that you just made has to stay")
	}
}

func TestArchive(t *testing.T) {
	b := start(t, 150, 40)
	b.has("Archived")
	b.hasNot("Theo Brandt")
	if key := b.a.list.key(); key == "archived" {
		t.Fatal("the first chat should be selected")
	}
	b.click("Archived")
	b.has("󰁍  Archived", "Theo Brandt")
	b.hasNot("Groups")
	b.click("󰁍  Archived")
	b.hasNot("Theo Brandt")
	b.a.query.Set("theo")
	s := b.screen()
	if i, j := strings.Index(s, "Archived"), strings.Index(s, "Theo Brandt"); i < 0 || j < i {
		t.Fatalf("no heading of its own:\n%s", s)
	}
	// Entries without a chat stay out of the list
	b.a.query.Set("")
	b.d.Store().Batch(func(tx store.Tx) error {
		store.Touch(tx, jid("7777"), "Nobody Yet", 0)
		return nil
	})
	b.a.reload()
	for _, c := range b.a.visibleChats() {
		if c.JID == jid("7777") {
			t.Fatal("an empty entry in the list")
		}
	}
}

func TestVoice(t *testing.T) {
	b := start(t, 150, 44)
	started := []float64{}
	b.a.play.begin = func(path string, from, speed float64) (*exec.Cmd, error) {
		started = append(started, from)
		return nil, nil
	}
	b.click("Noor Haddad")
	b.click("󰐊")
	for i := 0; i < 100 && len(started) == 0; i++ { // ffmpeg makes the sound first
		b.wait()
	}
	if len(started) != 1 || b.a.play.on != true {
		t.Fatal("not playing")
	}
	b.click("󰏤")
	if b.a.play.on {
		t.Fatal("still playing")
	}
}

func TestSearch(t *testing.T) {
	b := start(t, 150, 44)
	b.keys("/tick")
	b.has("ferry-tickets.pdf", "Tickets for everyone")
	b.click("Tickets for everyone")
	if b.a.open != trip || b.a.selected() == nil {
		t.Fatal("search must lead to the message")
	}
	b.keys("<ctrl+f>tent")
	b.has("1 of 1", "I can bring the big tent")
}

// What others write must never control the terminal.
func TestHostile(t *testing.T) {
	b := start(t, 150, 44)
	bad := "\x1b]52;c;aGk=\x07\x1b[2J\u202egnp.exe\u0000 \U0010eeee ok *"
	b.d.Get(&Msg{Chat: jid("0003"), Sender: jid("0003"), Kind: "text", Text: bad})
	b.wait()
	b.click("Kai Lindqvist")
	for _, c := range b.a.Draw().Cells {
		for _, r := range c.Text {
			if r < 32 || r == 0x202e || r >= 0x7f && r < 0xa0 {
				t.Fatalf("control character %U on the screen", r)
			}
		}
		if strings.HasPrefix(c.Text, picture) && len([]rune(c.Text)) != 3 {
			t.Fatal("a message must not show pictures by itself")
		}
	}
	for _, link := range []string{"javascript:alert(1)", "file:///etc/passwd", "ssh://x"} {
		b.a.openURL(link)
	}
	if len(b.opened) != 0 {
		t.Fatalf("opened %v", b.opened)
	}
}

// Every size has to work, also silly ones.
func TestSizes(t *testing.T) {
	b := start(t, 150, 44)
	b.click("Island trip")
	for _, s := range [][2]int{{300, 90}, {130, 30}, {100, 24}, {89, 30}, {60, 20}, {40, 12}, {25, 8}, {10, 3}, {1, 1}, {150, 44}} {
		b.a.Resize(s[0], s[1])
		for _, k := range []string{"<ctrl+d>", "<ctrl+d>", "<ctrl+e>", "<esc>", "<ctrl+n>", "<esc>", "<f1>", "<esc>", "<ctrl+t>", "<esc>", "<alt+2>", "<alt+7>", "<alt+1>"} {
			b.a.Press(Key{Name: k[1 : len(k)-1]})
			b.a.Draw()
		}
		b.a.openChat(trip)
		b.a.Draw()
	}
	b.has("Island trip")
}

func TestFormat(t *testing.T) {
	a := &App{th: Themes[0]}
	text := func(s string) (out string) {
		for _, l := range a.format(s, fg(1), nil) {
			for _, p := range l {
				mark := map[Attr]string{Bold: "B", Italic: "I", Strike: "S", Bold | Italic: "BI"}[p.Style.Attr]
				out += mark + "[" + p.Text + "]"
			}
			out += "\n"
		}
		return
	}
	for in, want := range map[string]string{
		"a *b* c":         "[a ]B[b][ c]\n",
		"*_both_*":        "BI[both]\n",
		"2*3*4":           "[2*3*4]\n",
		"snake_case_name": "[snake_case_name]\n",
		"~gone~":          "S[gone]\n",
		"* not bold *":    "[• ][not bold *]\n",
		"- item":          "[• ][item]\n",
		"```a *b*\nc```":  "[a *b*]\n[c]\n",
		"open ``` end":    "[open ``` end]\n",
	} {
		if got := text(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	for _, l := range wrap(a.format(strings.Repeat("word ", 50)+strings.Repeat("x", 90)+" 你好你好你好", fg(1), nil), 20) {
		if l.width() > 20 {
			t.Errorf("too wide: %d", l.width())
		}
	}
	_ = time.Now
}

// top clicks the first place where a text is, info the one in the panel at the right.
func (b *bench) top(text string) {
	b.Helper()
	for y, l := range strings.Split(b.screen(), "\n") {
		if i := strings.Index(l, text); i >= 0 {
			b.a.Mouse(Mouse{Do: "click", X: Width(l[:i]), Y: y})
			b.a.Mouse(Mouse{Do: "up"})
			b.wait()
			return
		}
	}
	b.Fatalf("nothing to click: %q", text)
}
func (b *bench) info(text string) {
	b.Helper()
	for y, l := range strings.Split(b.screen(), "\n") {
		if i := strings.LastIndex(l, text); i >= 0 && Width(l[:i]) > b.a.w-42 {
			b.a.Mouse(Mouse{Do: "menu", X: Width(l[:i]), Y: y})
			b.wait()
			return
		}
	}
	b.Fatalf("not in the panel: %q\n%s", text, b.screen())
}
