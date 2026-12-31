package ui

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
	"github.com/JuxtaRYCT/wa/internal/store"
)

// Key is a key press. Name is like "enter", "ctrl+f", "alt+up"; Text is what it types.
type Key struct{ Name, Text string }

// Mouse is what the mouse did: move, click, double, menu, drag, up, wheel.
type Mouse struct {
	Do   string
	X, Y int
	By   int
}

// App is the whole screen. Everything in it runs on one goroutine; other ones hand in work
// with later.
type App struct {
	eng  engine.Engine
	st   *store.Store
	th   *Theme
	pics *Pics
	c    *Canvas
	w, h int
	id   string // of this window

	page  string // chats, status, channels, communities, calls, starred, settings
	focus string // list, text, chat, info
	state string
	qr    string
	why   string
	me    string
	prog  string
	progN int64

	chats  []*Chat
	byJID  map[string]*Chat
	people map[string]Contact
	labels []Label
	filter string
	query  *Editor
	list   List

	open     string
	msgs     []*Msg
	blocks   map[*Msg]*block
	blockW   int
	scroll   int // rows hidden below
	total    int
	view     int // rows of messages that fit
	sel      string
	picked   map[string]bool
	unreadAt string
	older    int // 0 can ask, 1 asked, 2 nothing left
	find     *finder

	text    *Editor
	drafts  map[string]string
	reply   *Msg
	replyIn string // where the answer goes, if not into the chat of the message
	editing *Msg
	files   []string
	fileHow map[string]string
	hint    *hinter
	typedAt time.Time

	typing  map[string]map[string]time.Time
	doing   map[string]string
	online  map[string]bool
	info    *Info
	over    []Overlay
	toasts  []toast
	call    *News2
	play    player
	rec     *recorder
	looks   map[string]string // profile pictures by JID
	asked   map[string]bool
	getting map[string]bool

	mx, my  int
	hover   string
	drag    *Hit
	focused bool
	tasks   chan func()
	dirty   bool
	quit    bool
	renew   bool // and start the new version in this place
	moving  bool // stickers move
	frame   int
	pasted  strings.Builder
	Notify  func(title, text string)
	Copy    func(string)
	Open    func(string) error
	Now     func() time.Time
	Compact bool
	launch  func(chat string) // set in the small panel: opens a chat in the big window
}

// News2 is a call that rings.
type News2 struct {
	ID, Who string
	Video   bool
}

type toast struct {
	icon, text, sub string
	until           time.Time
	do              func()
	bad             bool
}

// New makes the screen for an engine.
func New(e engine.Engine, write func(string)) *App {
	a := &App{eng: e, st: e.Store(), th: Themes[0], page: "chats", focus: "list", byJID: map[string]*Chat{}, people: map[string]Contact{}, blocks: map[*Msg]*block{}, picked: map[string]bool{},
		text: NewEditor(), query: NewEditor(), drafts: map[string]string{}, typing: map[string]map[string]time.Time{}, doing: map[string]string{}, online: map[string]bool{}, looks: map[string]string{}, asked: map[string]bool{},
		getting: map[string]bool{}, tasks: make(chan func(), 4096), dirty: true, filter: "all", state: engine.Starting, id: fmt.Sprint(time.Now().UnixNano()), focused: true, Now: time.Now, fileHow: map[string]string{}}
	a.pics = newPics(func() {
		a.later(func() {
			for m, b := range a.blocks {
				if b.waits {
					delete(a.blocks, m)
				}
			}
		})
	}, write)
	for _, t := range Themes {
		if t.Name == a.st.Fact("theme") {
			a.th = t
		}
	}
	a.Compact = a.st.Fact("compact") == "1"
	a.moving = a.st.Fact("still") != "1"
	a.Copy = func(s string) {}
	a.Notify = func(string, string) {}
	a.Open = func(what string) error {
		name := "xdg-open"
		if runtime.GOOS == "darwin" {
			name = "open"
		}
		return exec.Command(name, what).Start()
	}
	a.query.One = true
	a.reload()
	a.ask(engine.Req{Do: "state"}, func(r engine.Res, err error) {
		if err == nil {
			a.news(engine.News{Kind: "state", Who: r.Names[0], Text: r.Text, ID: r.ID})
		}
	})
	return a
}

// later runs something on the goroutine of the screen.
func (a *App) later(f func()) { a.tasks <- f }

// ask sends a request and goes on; done runs when the answer is there.
func (a *App) ask(q engine.Req, done func(engine.Res, error)) {
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Minute)
		defer stop()
		res, err := a.eng.Do(ctx, q)
		a.later(func() {
			if done != nil {
				done(res, err)
			} else if err != nil {
				a.problem(err)
			}
		})
	}()
}

// do is ask with a short message when it worked.
func (a *App) do(q engine.Req, well string) {
	a.ask(q, func(_ engine.Res, err error) {
		if err != nil {
			a.problem(err)
		} else if well != "" {
			a.toast("󰄬", well, "", nil)
		}
	})
}

func (a *App) toast(icon, text, sub string, do func()) {
	if len(a.toasts) > 3 {
		a.toasts = a.toasts[1:]
	}
	a.toasts = append(a.toasts, toast{icon: icon, text: clean(text), sub: clean(sub), until: a.Now().Add(4 * time.Second), do: do})
	a.dirty = true
}
func (a *App) problem(err error) {
	a.toast("󰀦", err.Error(), "", nil)
	a.toasts[len(a.toasts)-1].bad = true
	a.toasts[len(a.toasts)-1].until = a.Now().Add(7 * time.Second)
}

func (a *App) name(jid string) string {
	if jid == a.me && jid != "" {
		return "You"
	}
	if c := a.byJID[jid]; c != nil && c.Kind != Person {
		return clean(c.Name)
	}
	c := a.people[jid]
	c.JID = jid
	return clean(c.Name())
}

// short is the first name, without the mark for names people gave themselves.
func (a *App) short(jid string) string {
	n := strings.TrimPrefix(a.name(jid), "~")
	if !strings.HasPrefix(n, "+") {
		n, _, _ = strings.Cut(n, " ")
	}
	return n
}

// ---- News from the engine ----

func (a *App) news(n engine.News) {
	a.dirty = true
	switch n.Kind {
	case "state":
		if n.ID != "" {
			a.me = n.ID
		}
		was := a.state
		a.state, a.qr, a.why = n.Who, "", ""
		if n.Who == engine.Unlinked {
			a.qr = n.Text
		} else {
			a.why = n.Text
		}
		if was == engine.Unlinked && a.state != engine.Unlinked {
			a.toast("󰄬", "Linked. Your chats are on their way", "", nil)
		}
		a.reload()
	case "progress":
		a.prog, a.progN = n.Text, n.N
	case "chats", "people":
		a.reload()
		a.freshInfo()
	case "avatar":
		delete(a.looks, n.Who)
		delete(a.asked, n.Who)
		a.blocks = map[*Msg]*block{}
	case "chat", "receipt":
		if n.Text == "older" && n.Chat == a.open {
			a.older = 0
		}
		if n.Chat == a.open {
			a.reloadMessages(n.On)
		}
		a.reload()
		a.freshInfo()
	case "typing":
		if n.Text == "" {
			delete(a.typing[n.Chat], n.Who)
		} else {
			if a.typing[n.Chat] == nil {
				a.typing[n.Chat] = map[string]time.Time{}
			}
			a.typing[n.Chat][n.Who] = a.Now().Add(12 * time.Second)
			a.doing[n.Chat] = n.Text
		}
	case "presence":
		a.online[n.Who] = n.On
	case "call":
		if n.Text == "ringing" {
			a.call = &News2{ID: n.ID, Who: n.Chat, Video: n.On}
			if !a.focused {
				a.Notify(a.name(n.Chat), "is calling")
			}
		} else if a.call != nil && a.call.ID == n.ID {
			a.call = nil
		}
		a.reload()
	case "updated":
		if a.launch != nil || a.editing == nil && a.reply == nil && a.rec == nil && len(a.files) == 0 && len(a.over) == 0 {
			a.renew, a.quit = true, true
		} else {
			a.toast("󰚰", "wa was updated", "ctrl+q, then open it again", nil)
		}
	case "show":
		if a.launch == nil && n.Chat != "" {
			a.openChat(n.Chat)
		}
	case "notify":
		if a.launch != nil {
			return
		}
		if n.Chat == a.open && a.focused && a.page != "status" || a.st.Fact("notify") == "0" {
			return
		}
		text := n.Text
		if a.st.Fact("hide_text") == "1" {
			text = "New message"
		}
		a.toast("󰭹", n.Who, text, func() { a.openChat(n.Chat) })
		if n.On {
			a.Notify(n.Who, text)
		}
	case "toast":
		a.toast("󰋼", n.Text, "", nil)
	}
}

// reload reads chats and people from the store.
func (a *App) reload() {
	a.people = a.st.People()
	a.chats = a.st.Chats()
	a.labels = a.st.Labels()
	a.byJID = map[string]*Chat{}
	for _, c := range a.chats {
		if d, ok := a.drafts[c.JID]; ok {
			c.Draft = d
		}
		a.byJID[c.JID] = c
	}
	a.dirty = true
}

// ---- Opening chats ----

func (a *App) openChat(jid string) {
	a.over = nil
	if c := a.byJID[jid]; c != nil && c.Kind == Community {
		a.openInfo(jid)
		return
	}
	if a.page != "chats" && a.page != "channels" && a.page != "starred" && a.page != "communities" {
		a.page = "chats"
	}
	if jid != a.open {
		a.keepDraft()
		a.stopTyping()
		a.open, a.reply, a.editing, a.files, a.sel, a.scroll, a.older, a.find, a.replyIn = jid, nil, nil, nil, "", 0, 0, nil, ""
		a.picked, a.hint = map[string]bool{}, nil
		a.msgs, a.unreadAt = nil, ""
		if a.info != nil {
			a.info = a.newInfo(jid)
		}
		draft := ""
		if c := a.byJID[jid]; c != nil {
			draft = c.Draft
		}
		a.text.Set(draft)
		a.reloadMessages(false)
		if c := a.byJID[jid]; c != nil && c.Unread > 0 {
			n := 0
			for i := len(a.msgs) - 1; i >= 0 && n < c.Unread; i-- {
				if !a.msgs[i].Mine && a.msgs[i].Kind != "system" {
					a.unreadAt = a.msgs[i].ID
					n++
				}
			}
		}
		a.ask(engine.Req{Do: "open", Chat: jid, Who: a.id}, func(engine.Res, error) {})
	}
	a.focus = "text"
	if c := a.byJID[jid]; c != nil && (c.ReadOnly || c.Left) {
		a.focus = "chat"
	}
	a.read(true)
	a.dirty = true
}

// read marks the open chat as read, but only when you really look at it. It is called for each
// picture of the chat. A mark that you made by hand only goes away when you open the chat.
func (a *App) read(opened bool) {
	c := a.byJID[a.open]
	if _, w, _ := a.layout(); c == nil || !a.focused || a.scroll > 0 || w <= 0 || (c.Unread == 0 && !(opened && c.Marked)) {
		return
	}
	a.dirty = true
	c.Unread, c.Marked, c.Mentioned = 0, false, false
	a.ask(engine.Req{Do: "read", Chat: a.open}, func(engine.Res, error) {})
}

func (a *App) keepDraft() {
	if a.open == "" || a.editing != nil {
		return
	}
	text := strings.TrimSpace(a.text.String())
	if c := a.byJID[a.open]; c != nil && c.Draft != text {
		c.Draft = text
		a.drafts[a.open] = text
		a.st.Batch(func(tx store.Tx) error { return store.Set(tx, a.open, "draft", text) })
	}
}

func (a *App) reloadMessages(isNew bool) {
	if a.open == "" {
		return
	}
	n := max(80, len(a.msgs))
	if isNew {
		n++
	}
	old := a.total
	a.msgs = a.st.Before(a.open, nil, n)
	a.blocks = map[*Msg]*block{}
	if a.scroll > 0 && isNew { // stay where you are reading
		a.measure()
		a.scroll += max(0, a.total-old)
	}
	a.dirty = true
}

// more loads what is above, from the store or from your phone.
func (a *App) more() {
	if a.older == 1 || len(a.msgs) == 0 {
		return
	}
	first := a.msgs[0]
	if old := a.st.Before(a.open, first, 80); len(old) > 0 {
		a.msgs = append(old, a.msgs...)
		a.blocks = map[*Msg]*block{}
		return
	}
	if a.older == 2 {
		return
	}
	a.older = 1
	chat := a.open
	a.ask(engine.Req{Do: "older", Chat: chat}, func(r engine.Res, err error) {
		if a.open != chat {
			return
		}
		if err != nil || r.Text == "0" || r.Text == "" {
			a.older = 2
		} else if r.Text != "asked" {
			a.older = 0
			a.reloadMessages(false)
		}
	})
}

// jump shows one message, wherever it is.
func (a *App) jump(chat, id string) {
	if chat != a.open {
		a.openChat(chat)
	}
	m := a.st.Message(chat, id)
	if m == nil {
		a.toast("󰋼", "This message is not here", "It may be older than what your phone sent", nil)
		return
	}
	found := false
	for _, x := range a.msgs {
		found = found || x.ID == id
	}
	if !found {
		n := 0
		a.st.DB.QueryRow(`SELECT count(*) FROM messages WHERE chat = ? AND at >= ?`, chat, m.At).Scan(&n)
		a.msgs = a.st.Before(chat, nil, n+40)
		a.blocks = map[*Msg]*block{}
	}
	a.focus, a.sel = "chat", id
	a.showSelected()
	a.dirty = true
}

// ---- Time ----

// Tick runs every tenth of a second or so, but only when something moves.
func (a *App) Tick() {
	now := a.Now()
	for len(a.toasts) > 0 && now.After(a.toasts[0].until) {
		a.toasts = a.toasts[1:]
		a.dirty = true
	}
	for chat, all := range a.typing {
		for who, until := range all {
			if now.After(until) {
				delete(all, who)
				a.dirty = true
			}
		}
		if len(all) == 0 {
			delete(a.typing, chat)
		}
	}
	if !a.typedAt.IsZero() && now.Sub(a.typedAt) > 4*time.Second {
		a.stopTyping()
	}
	if a.play.tick(a) || a.rec != nil {
		a.dirty = true
	}
	if a.frame > 0 {
		a.frame--
		a.stickers()
	}
	for _, o := range a.over {
		if t, ok := o.(interface{ Tick(*App) bool }); ok && t.Tick(a) {
			a.dirty = true
		}
	}
}

// Busy tells whether Tick is needed soon.
func (a *App) Busy() bool {
	if len(a.toasts) > 0 || len(a.typing) > 0 || !a.typedAt.IsZero() || a.play.on || a.rec != nil || a.frame > 0 {
		return true
	}
	for _, o := range a.over {
		if _, ok := o.(interface{ Tick(*App) bool }); ok {
			return true
		}
	}
	return false
}

// Settle runs work that others handed in. With wait, it waits a moment for more of it.
func (a *App) Settle(wait time.Duration) {
	for {
		select {
		case f := <-a.tasks:
			f()
			a.dirty = true
		case n := <-a.eng.Events():
			a.news(n)
		case <-time.After(wait):
			return
		}
	}
}

func (a *App) stopTyping() {
	if !a.typedAt.IsZero() {
		a.typedAt = time.Time{}
		a.ask(engine.Req{Do: "typing", Chat: a.open}, func(engine.Res, error) {})
	}
}
func (a *App) isTyping() {
	if a.open == "" || KindOf(a.open) == Channel || a.st.Fact("quiet_typing") == "1" {
		return
	}
	if a.typedAt.IsZero() {
		a.ask(engine.Req{Do: "typing", Chat: a.open, Text: "typing"}, func(engine.Res, error) {})
	}
	a.typedAt = a.Now()
}

func (a *App) Resize(w, h int) {
	if w == a.w && h == a.h {
		return
	}
	a.w, a.h, a.dirty = w, h, true
	a.blocks = map[*Msg]*block{}
}

// Focus is called when the terminal window gets or loses the focus.
func (a *App) Focus(on bool) {
	a.focused = on
	if a.launch != nil { // the panel is only there, nobody reads in it
		a.dirty = true
		return
	}
	if on {
		a.pics.resend()
	} else {
		a.stopTyping()
	}
	a.ask(engine.Req{Do: "focus", On: on, Who: a.id}, func(engine.Res, error) {})
	a.dirty = true
}

// here: who types or clicks is looking, also if the terminal did not tell that it has the focus.
func (a *App) here() {
	if !a.focused {
		a.Focus(true)
	}
}

func (a *App) Close() {
	a.keepDraft()
	a.play.stop()
	if a.rec != nil {
		a.rec.cancel()
	}
	a.ask(engine.Req{Do: "leave_chat", Who: a.id}, func(engine.Res, error) {})
	a.pics.close()
}

func (a *App) openURL(url string) {
	if strings.Contains(url, "chat.whatsapp.com/") || strings.Contains(url, "whatsapp.com/channel/") {
		a.peek(url)
		return
	}
	if i := strings.Index(url, "wa.me/"); i >= 0 && !strings.Contains(url, "stickerpack") && !strings.Contains(url, "/qr/") {
		if n := digits(strings.SplitN(url[i+6:], "?", 2)[0]); len(n) > 6 {
			a.startChat("+" + n)
			return
		}
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return
	}
	if err := a.Open(url); err != nil {
		a.problem(err)
	}
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// ---- Drawing ----

const railW = 6

// layout says how wide the parts are. In narrow windows only one is shown at a time.
func (a *App) layout() (side, chat, info int) {
	side = 0
	rest := a.w - railW
	switch {
	case a.w < 90:
		if a.open != "" && a.focus != "list" && a.page != "settings" && a.page != "calls" && a.page != "status" {
			if a.info != nil {
				return 0, 0, a.w
			}
			return 0, a.w, 0
		}
		return rest, 0, 0
	case a.w < 130:
		side = 34
	default:
		side = min(46, a.w/4+4)
	}
	if a.info != nil {
		if rest-side < 100 {
			return side, 0, rest - side
		}
		info = 42
	}
	return side, rest - side - info, info
}

// Draw paints everything again and returns the picture.
func (a *App) Draw() *Canvas {
	c := NewCanvas(a.w, a.h)
	a.c = c
	t := a.th
	c.Page = t.Page
	for i := range c.Cells {
		c.Cells[i].Style = Style{Fg: t.Text, Bg: t.Page}
	}
	a.dirty = false
	if a.w < 24 || a.h < 8 {
		c.Fit(0, 0, a.w, "wa needs more room", fg(t.Soft))
		return c
	}
	if a.launch != nil {
		a.drawPanel(c)
		return c
	}
	if a.state == engine.Unlinked {
		a.drawLink(c)
	} else {
		side, chat, info := a.layout()
		x := 0
		if side > 0 {
			a.drawRail(c)
			x = railW
			a.drawSide(c, x, side)
			x += side
			if chat+info > 0 {
				for y := 0; y < a.h; y++ {
					c.Text(x-1, y, "│", fg(t.Edge))
				}
			}
		}
		if chat > 0 {
			a.drawChat(c, x, chat)
			x += chat
		}
		if info > 0 {
			if chat > 0 {
				for y := 0; y < a.h; y++ {
					c.Text(x, y, "│", fg(t.Edge))
				}
				x, info = x+1, info-1
			}
			a.drawInfo(c, x, info)
		}
	}
	if a.call != nil {
		a.drawCall(c)
	}
	for _, o := range a.over {
		c.Hits = append(c.Hits, Hit{W: a.w, H: a.h, Key: "behind", Do: func() { a.back() }})
		c.CurX = -1
		o.Draw(a, c)
	}
	a.drawToasts(c)
	if tip := c.Find(a.mx, a.my, func(h *Hit) bool { return true }); tip != nil && tip.Tip != "" {
		w := Width(tip.Tip) + 2
		x := max(0, min(a.mx+2, a.w-w))
		y := a.my + 1
		if y >= a.h {
			y = a.my - 1
		}
		c.Text(x, y, " "+tip.Tip+" ", fg(t.Text).on(t.Raised))
	}
	return c
}

func (a *App) drawCall(c *Canvas) {
	t, w := a.th, min(46, a.w-2)
	x := (a.w - w) / 2
	c.Box(x, 1, w, 5, t.Accent, t.Over)
	what := "Voice call"
	if a.call.Video {
		what = "Video call"
	}
	c.Fit(x+2, 2, w-4, "󰏲 "+a.name(a.call.Who), fg(t.Text).with(Bold))
	c.Fit(x+2, 3, w-4, what+". Answer it on your phone", fg(t.Soft))
	id := a.call.ID
	end := c.Pill(x+2, 4, "Decline", t.Ink, t.Red, Bold)
	c.Hit(Hit{X: x + 2, Y: 4, W: end - x - 2, H: 1, Key: "decline", Do: func() { a.call = nil; a.do(engine.Req{Do: "reject_call", ID: id}, "Declined") }})
	from := end + 1
	end = c.Pill(from, 4, "Hide", t.Text, t.Raised, 0)
	c.Hit(Hit{X: from, Y: 4, W: end - from, H: 1, Key: "hide", Do: func() { a.call = nil }})
}

func (a *App) drawToasts(c *Canvas) {
	t, y := a.th, 0
	for _, x := range a.toasts {
		w := min(a.w-2, max(24, min(52, max(Width(x.text)+7, Width(x.sub)+7))))
		h := 3
		if x.sub != "" {
			h = 4
		}
		lines := wrap([]Line{{{Text: x.text, Style: fg(t.Text).with(Bold)}}}, w-6)
		if x.sub == "" {
			h = 2 + min(len(lines), 4)
		}
		line := t.Violet
		if x.bad {
			line = t.Red
		}
		X := a.w - w - 1
		c.Box(X, y, w, h, line, t.Over)
		c.Text(X+2, y+1, x.icon, fg(line))
		if x.sub != "" {
			c.Fit(X+4, y+1, w-6, x.text, fg(t.Text).with(Bold))
			c.Fit(X+4, y+2, w-6, x.sub, fg(t.Soft))
		} else {
			for i, l := range lines[:min(len(lines), 4)] {
				c.Line(X+4, y+1+i, l)
			}
		}
		x := x
		c.Hit(Hit{X: X, Y: y, W: w, H: h, Key: "toast" + x.text, Do: func() {
			a.toasts = nil
			if x.do != nil {
				x.do()
			}
		}})
		y += h
	}
}

// ---- Keys and mouse ----

// Press handles a key.
func (a *App) Press(k Key) {
	a.dirty = true
	a.here()
	if a.launch != nil {
		a.list.Key(k)
		return
	}
	if len(a.over) > 0 {
		top := a.over[len(a.over)-1]
		if !top.Key(a, k) && (k.Name == "esc" || k.Name == "ctrl+c") {
			a.back()
		}
		return
	}
	if a.state == engine.Unlinked {
		a.linkKey(k)
		return
	}
	switch k.Name {
	case "ctrl+q":
		a.quit = true
		return
	case "ctrl+t":
		a.jumpTo()
		return
	case "ctrl+n":
		a.newMenu(0, 0)
		return
	case "ctrl+f":
		if a.open != "" {
			a.startFind()
		} else {
			a.focus, a.query.focus = "list", true
		}
		return
	case "ctrl+d":
		a.toggleInfo()
		return
	case "alt+down", "alt+up":
		a.nextChat(map[string]int{"alt+down": 1, "alt+up": -1}[k.Name])
		return
	case "alt+1", "alt+2", "alt+3", "alt+4", "alt+5", "alt+6", "alt+7":
		a.setPage(pages[int(k.Name[4]-'1')].id)
		return
	case "f1":
		a.help()
		return
	}
	if a.rec != nil && a.recKey(k) {
		return
	}
	switch a.focus {
	case "text":
		a.textKey(k)
	case "chat", "find":
		a.chatKey(k)
	case "info":
		a.infoKey(k)
	default:
		a.listKey(k)
	}
}

// Paste puts pasted text where the cursor is. Paths of files become attachments.
func (a *App) Paste(s string) {
	a.dirty = true
	if len(a.over) > 0 {
		if p, ok := a.over[len(a.over)-1].(interface{ Paste(*App, string) }); ok {
			p.Paste(a, s)
		}
		return
	}
	if a.query.focus && a.focus == "list" {
		a.query.Insert(clean(strings.ReplaceAll(s, "\n", " ")))
		return
	}
	if a.open == "" || a.state == engine.Unlinked {
		return
	}
	if files := pathsIn(s); len(files) > 0 {
		a.attach(files...)
		return
	}
	a.focus = "text"
	a.text.Insert(clean(strings.ReplaceAll(s, "\r\n", "\n")))
	a.isTyping()
}

// Mouse handles the mouse.
func (a *App) Mouse(m Mouse) {
	if a.c == nil {
		return
	}
	if m.Do == "click" || m.Do == "double" || m.Do == "menu" {
		a.here()
	}
	a.mx, a.my = m.X, m.Y
	any := func(*Hit) bool { return true }
	switch m.Do {
	case "move":
		key := ""
		if h := a.c.Find(m.X, m.Y, any); h != nil {
			key = h.Key
		}
		if key != a.hover {
			a.hover, a.dirty = key, true
		}
	case "click", "double":
		a.dirty = true
		h := a.c.Find(m.X, m.Y, func(h *Hit) bool { return h.Do != nil || h.At != nil || h.Drag != nil })
		if h == nil {
			return
		}
		if h.Drag != nil {
			a.drag = h
			h.Drag(m.X-h.X, m.Y-h.Y)
		} else if h.At != nil {
			h.At(m.X-h.X, m.Y-h.Y)
		} else {
			h.Do()
		}
	case "drag":
		if a.drag != nil {
			a.drag.Drag(m.X-a.drag.X, m.Y-a.drag.Y)
			a.dirty = true
		}
	case "up":
		a.drag = nil
	case "menu":
		if h := a.c.Find(m.X, m.Y, func(h *Hit) bool { return h.Menu != nil || h.Key == "behind" }); h != nil && h.Menu != nil {
			h.Menu(m.X, m.Y)
			a.dirty = true
		}
	case "wheel":
		if h := a.c.Find(m.X, m.Y, func(h *Hit) bool { return h.Wheel != nil || h.Key == "behind" }); h != nil && h.Wheel != nil {
			h.Wheel(m.By)
			a.dirty = true
		}
	}
}

func (a *App) over_(key string) bool { return a.hover == key }

// back closes the thing on top.
func (a *App) back() {
	if len(a.over) > 0 {
		o := a.over[len(a.over)-1]
		a.over = a.over[:len(a.over)-1]
		if c, ok := o.(interface{ Closed(*App) }); ok {
			c.Closed(a)
		}
	}
	a.dirty = true
}
func (a *App) show(o Overlay) { a.over = append(a.over, o); a.dirty = true }

func (a *App) nextChat(by int) {
	rows := a.visibleChats()
	at := -1
	for i, c := range rows {
		if c.JID == a.open {
			at = i
		}
	}
	if len(rows) > 0 {
		a.openChat(rows[max(0, min(len(rows)-1, at+by))].JID)
	}
}

// sorted people for pickers, those you know first.
func (a *App) contacts() []Contact {
	var out []Contact
	for j, c := range a.people {
		if KindOf(j) == Person && j != a.me && (c.Full != "" || c.First != "" || c.Business != "" || a.byJID[j] != nil) {
			c.JID = j
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := strings.HasPrefix(out[i].Name(), "~") || strings.HasPrefix(out[i].Name(), "+"), strings.HasPrefix(out[j].Name(), "~") || strings.HasPrefix(out[j].Name(), "+")
		if x != y {
			return y
		}
		return strings.ToLower(out[i].Name()) < strings.ToLower(out[j].Name())
	})
	return out
}

// look returns the profile picture, and gets it when it isn't here yet.
func (a *App) look(jid string) string {
	if p, ok := a.looks[jid]; ok {
		return p
	}
	if !a.asked[jid] && (a.state == engine.Online) {
		a.asked[jid] = true
		a.ask(engine.Req{Do: "avatar", Who: jid}, func(r engine.Res, err error) {
			if err == nil {
				a.looks[jid] = r.Text
				for m, b := range a.blocks {
					if b.waits || m.Sender == jid {
						delete(a.blocks, m)
					}
				}
			}
		})
	}
	return ""
}

// avatar draws a round picture, or the first letters on a color.
func (a *App) avatar(c *Canvas, x, y, w, h int, jid string) (waits bool) {
	color := a.th.person(jid)
	letters := ""
	for _, part := range strings.Fields(strings.TrimLeft(a.name(jid), "~+ ")) {
		graphemes(part, func(t string, _ int) bool {
			if r, _ := utf8.DecodeRuneInString(t); unicode.IsLetter(r) {
				letters += strings.ToUpper(t)
			}
			return false
		})
		if Width(letters) >= 2 {
			break
		}
	}
	back := mixColor(color, a.th.Ink, .62)
	path := a.look(jid)
	if path == "" {
		path = fmt.Sprintf("letters:%06x:%06x:%s", color, back, letters)
	}
	cells := a.pics.get(path, nil, w, h, Circle, 0)
	for j := range cells {
		for i, cell := range cells[j] {
			if at := c.at(x+i, y+j); at != nil {
				if cell.Style.Bg == None {
					cell.Style.Bg = at.Style.Bg
				}
				*at = cell
			}
		}
	}
	return cells == nil
}

func (a *App) clock(at int64) string { return time.Unix(at, 0).Format("15:04") }

// when is a short date for lists.
func (a *App) when(at int64) string {
	if at == 0 {
		return ""
	}
	t, n := time.Unix(at, 0), a.Now()
	switch day := days(t, n); {
	case day == 0:
		return t.Format("15:04")
	case day == 1:
		return "Yesterday"
	case day < 7 && day > 0:
		return t.Format("Mon")
	case t.Year() == n.Year():
		return t.Format("2 Jan")
	}
	return t.Format("2 Jan 06")
}
func days(t, n time.Time) int {
	a := time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, time.UTC)
	b := time.Date(n.Year(), n.Month(), n.Day(), 12, 0, 0, 0, time.UTC)
	return int(b.Sub(a).Hours() / 24)
}
func (a *App) day(at int64) string {
	t, n := time.Unix(at, 0), a.Now()
	switch d := days(t, n); {
	case d == 0:
		return "Today"
	case d == 1:
		return "Yesterday"
	case d < 7 && d > 0:
		return t.Format("Monday")
	}
	return t.Format("2 January 2006")
}
