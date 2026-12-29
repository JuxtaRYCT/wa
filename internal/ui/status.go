package ui

import (
	"sort"
	"strings"
	"time"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
)

// byAuthor groups the updates of the last day.
func (a *App) byAuthor() (order []string, all map[string][]*Msg) {
	all = map[string][]*Msg{}
	for _, m := range a.st.Statuses() {
		who := m.Sender
		if m.Mine {
			who = a.me
		}
		if len(all[who]) == 0 {
			order = append(order, who)
		}
		all[who] = append(all[who], m)
	}
	sort.SliceStable(order, func(i, j int) bool {
		x, y := all[order[i]], all[order[j]]
		return x[len(x)-1].At > y[len(y)-1].At
	})
	return
}

func unseen(all []*Msg) int {
	n := 0
	for _, m := range all {
		if !m.Seen && !m.Mine {
			n++
		}
	}
	return n
}

func (a *App) newStatuses() int {
	n, quiet := 0, a.st.Quiet()
	_, all := a.byAuthor()
	for who, l := range all {
		if !quiet[who] {
			n += min(1, unseen(l))
		}
	}
	return n
}

func (a *App) statusRows() []Row {
	order, all := a.byAuthor()
	quiet := a.st.Quiet()
	sub := "Add one"
	if n := len(all[a.me]); n > 0 {
		sub = itoa(n) + " updates, the last at " + a.clock(all[a.me][n-1].At)
	}
	out := []Row{{Key: "mine", Avatar: a.me, Title: "Your status", Sub: sub, Do: func() {
		if len(all[a.me]) > 0 {
			a.watchStatus(a.me, "")
		} else {
			a.newStatusMenu(-1, -1)
		}
	}}}
	part := func(title string, ok func(string) bool) {
		first := true
		for _, who := range order {
			if who == a.me || !ok(who) {
				continue
			}
			if first {
				out = append(out, Row{Header: true, Title: title})
				first = false
			}
			l := all[who]
			r := Row{Key: who, Avatar: who, Title: a.name(who), Sub: a.plain(l[len(l)-1]), Right: a.when(l[len(l)-1].At), Do: func() { a.watchStatus(who, "") }, Menu: func(x, y int) {
				name := "Hide their status"
				if quiet[who] {
					name = "Show their status"
				}
				a.menu(x, y, "", []Item{{Icon: "󰝟", Name: name, Do: func() { a.do(engine.Req{Do: "quiet", Who: who, On: !quiet[who]}, "") }}, {Icon: "󰭹", Name: "Write", Do: func() { a.openChat(who) }}})
			}}
			if n := unseen(l); n > 0 {
				r.Badge, r.Strong = itoa(n), true
			}
			out = append(out, r)
		}
	}
	part("New", func(j string) bool { return !quiet[j] && unseen(all[j]) > 0 })
	part("Seen", func(j string) bool { return !quiet[j] && unseen(all[j]) == 0 })
	part("Hidden", func(j string) bool { return quiet[j] })
	return out
}

func (a *App) newStatusMenu(x, y int) {
	a.menu(x, y, "New status", []Item{
		{Icon: "󰦨", Name: "Text", Key: "t", Do: a.textStatus},
		{Icon: "󰋩", Name: "Photo or video", Key: "p", Do: func() {
			a.pickFile("Choose a photo or video", func(p string) {
				a.prompt("Caption", "Caption", "", "Share", func(s string) string {
					a.do(engine.Req{Do: "file", Chat: StatusChat, Path: p, Text: s}, "Shared")
					return ""
				})
			})
		}},
		{Icon: "󰍬", Name: "Voice", Key: "v", Do: func() {
			a.pickFile("Choose a sound", func(p string) {
				a.do(engine.Req{Do: "file", Chat: StatusChat, Path: p, Options: map[string]string{"kind": "voice"}}, "Shared")
			})
		}},
		{Icon: "󰒃", Name: "Who can see it", Key: "w", Do: func() {
			a.ask(engine.Req{Do: "status_privacy"}, func(r engine.Res, err error) {
				if err != nil {
					a.problem(err)
					return
				}
				text := map[string]string{"contacts": "All your contacts see it.", "blacklist": "Your contacts see it, except: ", "whitelist": "Only these people see it: "}[r.Text]
				var names []string
				for _, j := range r.Names {
					names = append(names, a.name(j))
				}
				a.show(&Ask{Title: "Who sees your status", Text: text + strings.Join(names, ", ") + "\nWhatsApp only lets you change this on your phone: Status, then Privacy.", Yes: "OK", Do: func() {}})
			})
		}},
	})
}

var statusColors = []struct {
	name string
	c    uint32
}{{"Violet", 0xff7a4fb5}, {"Pink", 0xffc93a82}, {"Blue", 0xff2c4a85}, {"Teal", 0xff17798c}, {"Green", 0xff23804f}, {"Night", 0xff182140}, {"Red", 0xffa83248}}

func (a *App) textStatus() {
	var names []string
	for _, c := range statusColors {
		names = append(names, c.name)
	}
	a.show(&Form{Title: "Text status", Yes: "Share", Fields: []*Field{{Name: "Text", Kind: "long"}, {Name: "Color", Kind: "choice", Choices: names}}, Do: func(f *Form) string {
		if f.get("Text") == "" {
			return "Write something"
		}
		color := statusColors[0].c
		for _, c := range statusColors {
			if c.name == f.get("Color") {
				color = c.c
			}
		}
		a.do(engine.Req{Do: "status_text", Text: f.get("Text"), N: int64(color)}, "Shared")
		return ""
	}})
}

// ---- Watching ----

type watcher struct {
	who   string
	all   []*Msg
	at    int
	since time.Time
	held  bool
	order []string
	last  time.Time
}

func (a *App) watchStatus(who, id string) {
	order, all := a.byAuthor()
	if len(all[who]) == 0 {
		a.toast("󰋼", "This status is gone", "", nil)
		return
	}
	w := &watcher{who: who, all: all[who], since: a.Now(), order: order}
	for i, m := range w.all {
		if m.ID == id || id == "" && !m.Seen && !m.Mine {
			w.at = i
			break
		}
	}
	a.show(w)
	w.seen(a)
}

func (w *watcher) seen(a *App) {
	m := w.all[w.at]
	w.since = a.Now()
	if !m.Mine && !m.Seen {
		m.Seen = true
		a.ask(engine.Req{Do: "status_seen", ID: m.ID}, func(engine.Res, error) {})
	}
	if m.Kind == "voice" || m.Kind == "audio" {
		a.playSound(m, 0)
	}
}

func (w *watcher) long() time.Duration {
	if m := w.all[w.at]; m.Media != nil && m.Media.Seconds > 0 {
		return time.Duration(m.Media.Seconds+1) * time.Second
	}
	return 6 * time.Second
}

func (w *watcher) step(a *App, by int) {
	if n := w.at + by; n >= 0 && n < len(w.all) {
		w.at = n
		w.seen(a)
		return
	}
	// On to the next person
	_, all := a.byAuthor()
	for i, j := range w.order {
		if j == w.who {
			for n := i + by; n >= 0 && n < len(w.order); n += by {
				if len(all[w.order[n]]) > 0 && w.order[n] != a.me {
					w.who, w.all, w.at = w.order[n], all[w.order[n]], 0
					w.seen(a)
					return
				}
			}
		}
	}
	a.back()
}

func (w *watcher) Tick(a *App) bool {
	if w.held || len(a.over) > 0 && a.over[len(a.over)-1] != Overlay(w) {
		w.since = w.since.Add(a.Now().Sub(w.last))
		w.last = a.Now()
		return false
	}
	w.last = a.Now()
	if a.Now().Sub(w.since) > w.long() {
		w.step(a, 1)
	}
	return true
}
func (w *watcher) Closed(a *App) { a.play.stop() }

func (w *watcher) Draw(a *App, c *Canvas) {
	t, m := a.th, w.all[w.at]
	w.last = a.Now()
	bg := t.Shade
	if m.Color != 0 {
		bg = mixColor(Color(m.Color&0xffffff), t.Shade, .35)
	}
	c.Fill(0, 0, c.W, c.H, bg)
	c.Hit(Hit{W: c.W / 3, H: c.H, Key: "before", Do: func() { w.step(a, -1) }})
	c.Hit(Hit{X: c.W / 3, W: c.W - c.W/3, H: c.H, Key: "after", Do: func() { w.step(a, 1) }})
	// One line for each update; the current one fills up
	n := len(w.all)
	wide := max(1, (c.W-4-(n-1))/n)
	part := float64(a.Now().Sub(w.since)) / float64(w.long())
	for i := range w.all {
		for k := 0; k < wide; k++ {
			color := mixColor(bg, 0xffffff, .25)
			if i < w.at || i == w.at && float64(k) < part*float64(wide) {
				color = 0xffffff
			}
			c.Text(2+i*(wide+1)+k, 0, "━", fg(color))
		}
	}
	a.avatar(c, 2, 1, 4, 2, w.who)
	name := a.name(w.who)
	if m.Mine {
		name = "Your status"
	}
	c.Text(7, 1, name, fg(0xffffff).with(Bold))
	c.Text(7, 2, a.whenLong(m.At), fg(mixColor(bg, 0xffffff, .6)))
	white := fg(0xffffff)
	switch {
	case m.Media != nil && m.Kind != "voice" && m.Kind != "audio":
		if m.Media.Path == "" {
			a.need(m)
			if fresh := a.st.Message(StatusChat, m.ID); fresh != nil && fresh.Media != nil {
				m.Media.Path = fresh.Media.Path
			}
		}
		cols, rows := a.fitCells(m.Media.W, m.Media.H, c.W-4, c.H-8)
		cells := a.pics.get(m.Media.Path, nil, cols, rows, Rounded, 0)
		if cells == nil {
			cells = a.pics.get("", m.Media.Thumb, cols, rows, Rounded, 0)
		}
		for j := range cells {
			for i, cell := range cells[j] {
				if at := c.at((c.W-cols)/2+i, 4+(c.H-8-rows)/2+j); at != nil {
					if cell.Style.Bg == None {
						cell.Style.Bg = bg
					}
					*at = cell
				}
			}
		}
		if m.Kind != "image" {
			c.Pill(c.W/2-8, c.H/2, "󰐊 o plays it", 0xffffff, 0x20284a, Bold)
		}
		for i, l := range wrap(a.format(m.Text, white, nil), min(80, c.W-8)) {
			if i < 2 {
				c.Line((c.W-l.width())/2, c.H-4+i, l)
			}
		}
	case m.Media != nil:
		p := a.soundPiece(m, 44, bg)
		p.draw(c, (c.W-p.w)/2, c.H/2, p.w)
	default:
		lines := wrap(a.format(m.Text, white.with(Bold), nil), min(60, c.W-8))
		for i, l := range lines {
			c.Line((c.W-l.width())/2, max(4, (c.H-len(lines))/2)+i, l)
		}
	}
	hint := "←→ others  ·  space stop  ·  r answer  ·  e react  ·  esc close"
	if m.Mine {
		seen := 0
		for _, r := range a.st.Receipts(StatusChat, m.ID) {
			if r.Read > 0 {
				seen++
			}
		}
		hint = "󰈈 " + itoa(seen) + "  ·  i who saw it  ·  d delete  ·  esc close"
	}
	c.Text((c.W-Width(hint))/2, c.H-1, hint, fg(mixColor(bg, 0xffffff, .5)))
}

func (w *watcher) Key(a *App, k Key) bool {
	m := w.all[w.at]
	switch {
	case k.Name == "left":
		w.step(a, -1)
	case k.Name == "right", k.Name == "enter":
		w.step(a, 1)
	case k.Text == " ":
		w.held = !w.held
		w.last = a.Now()
	case k.Text == "o" && m.Media != nil:
		w.held = true
		a.openOutside(m)
	case k.Text == "r" && !m.Mine:
		a.back()
		who := w.who
		a.openChat(who)
		a.reply, a.replyIn = m, who
	case k.Text == "e" && !m.Mine:
		a.reactMenu(-1, -1, m)
	case k.Text == "i" && m.Mine:
		a.messageInfo(m)
	case k.Text == "d" && m.Mine:
		a.show(&Ask{Title: "Delete this status?", Text: "Nobody can see it any more.", Yes: "Delete", Danger: true, Do: func() {
			a.back()
			a.do(engine.Req{Do: "revoke", Chat: StatusChat, ID: m.ID}, "Deleted")
		}})
	case k.Text == "S" && m.Media != nil:
		a.saveMedia(m)
	default:
		return false
	}
	return true
}

// ---- Calls and communities ----

func (a *App) callRows() []Row {
	var out []Row
	for _, c := range a.st.Calls(200) {
		r := Row{Key: c.ID, Avatar: c.Peer, Title: a.name(c.Peer), Right: a.when(c.At), Do: func() { a.openChat(c.Peer) }}
		icon := "󰏲"
		if c.Video {
			icon = "󰕧"
		}
		switch {
		case c.Mine:
			r.Sub = icon + " 󰏻 Outgoing"
		case c.Outcome == "missed":
			r.Sub, r.SubTint = icon+" 󰏺 Missed", a.th.Red
		case c.Outcome == "declined":
			r.Sub = icon + " Declined"
		case c.Outcome == "elsewhere":
			r.Sub = icon + " Answered on another device"
		case c.Outcome == "ringing":
			r.Sub, r.SubTint = icon+" Ringing", a.th.Accent
		default:
			r.Sub = icon + " 󰏷 Incoming"
		}
		if c.Seconds > 0 {
			r.Sub += "  ·  " + Length(c.Seconds)
		}
		out = append(out, r)
	}
	return out
}

func (a *App) communityRows() []Row {
	var out []Row
	for _, c := range a.chats {
		if c.Kind != Community || c.Left {
			continue
		}
		out = append(out, Row{Key: c.JID, Avatar: c.JID, Title: clean(c.Name), Sub: "Community", Strong: true, Do: func() { a.openInfo(c.JID) }})
		for _, g := range a.chats {
			if g.Parent == c.JID && g.Kind == Group {
				r := a.chatRow(g)
				r.Title = "  " + r.Title
				out = append(out, r)
			}
		}
	}
	return out
}
