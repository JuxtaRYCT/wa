package ui

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
)

func itoa(n int) string { return strconv.Itoa(n) }

// block is one message, drawn once and then only copied.
type block struct {
	c     *Canvas
	waits bool // a picture is still on its way
	x, w  int  // where the bubble is
	y     int  // its first row
}

type finder struct {
	text *Editor
	hits []*Msg
	at   int
}

// ---- The head of a chat ----

func (a *App) drawChat(c *Canvas, x, w int) {
	t := a.th
	if a.open == "" {
		text := []string{"󰭹", "", "Pick a chat, or press ctrl+t to jump to one", "", "ctrl+n new chat   ·   / search   ·   ? all keys"}
		for i, l := range text {
			st := fg(t.Low)
			if i == 0 {
				st = fg(t.Accent)
			}
			c.Text(x+(w-Width(l))/2, a.h/2-3+i, cut(l, w), st)
		}
		return
	}
	ch := a.byJID[a.open]
	if ch == nil {
		ch = &Chat{JID: a.open, Kind: KindOf(a.open), Name: a.name(a.open)}
	}
	left := x + 1
	if a.w < 90 {
		c.Text(x+1, 0, "󰁍", fg(t.Accent))
		c.Hit(Hit{X: x, Y: 0, W: 4, H: 2, Key: "goback", Do: func() { a.focus = "list" }})
		left += 3
	}
	a.avatar(c, left, 0, 4, 2, a.open)
	end := x + w - 3
	for _, b := range []struct {
		icon, tip string
		do        func(x, y int)
	}{{"󰇙", "Menu", func(x, y int) { a.chatMenu(x, y, a.open) }}, {"󰋼", "Info  ctrl+d", func(int, int) { a.toggleInfo() }}, {"󰍉", "Search here  ctrl+f", func(int, int) { a.startFind() }}} {
		st := fg(t.Low)
		if a.hover == "h"+b.tip {
			st = fg(t.Accent)
		}
		c.Text(end, 0, b.icon, st)
		at, b := end, b
		c.Hit(Hit{X: end - 1, Y: 0, W: 3, H: 1, Key: "h" + b.tip, Tip: b.tip, Do: func() { b.do(at, 1) }})
		end -= 3
	}
	name := clean(ch.Name)
	n := c.Fit(left+5, 0, end-left-6, name, fg(t.Text).with(Bold))
	if ch.Muted() {
		n = c.Text(n+1, 0, "󰝟", fg(t.Low))
	}
	if ch.Timer > 0 {
		c.Text(n+1, 0, "󰔟 "+TimerName(ch.Timer), fg(t.Low))
	}
	c.Fit(left+5, 1, w-10, a.subtitle(ch), fg(a.subtitleColor(ch)))
	c.Hit(Hit{X: left, Y: 0, W: end - left - 1, H: 2, Key: "head", Do: a.toggleInfo})
	for i := x; i < x+w; i++ {
		c.Text(i, 2, "─", fg(t.Edge))
	}
	top := 3
	if pins := a.st.Pins(a.open); len(pins) > 0 {
		p := pins[0]
		c.Text(x+2, top, "󰐃", fg(t.Violet))
		more := ""
		if len(pins) > 1 {
			more = fmt.Sprintf("  +%d", len(pins)-1)
		}
		c.Fit(x+5, top, w-8-len(more), a.plain(p)+more, fg(t.Soft))
		c.Hit(Hit{X: x, Y: top, W: w, H: 1, Key: "pins", Do: func() {
			if len(pins) == 1 {
				a.jump(a.open, p.ID)
				return
			}
			var items []Item
			for _, m := range pins {
				items = append(items, Item{Icon: "󰐃", Name: cut(a.short(m.Sender)+": "+a.plain(m), 60), Do: func() { a.jump(a.open, m.ID) }})
			}
			a.menu(-1, -1, "Pinned", items)
		}})
		top++
	}
	if a.find != nil {
		c.Fill(x, top, w, 1, t.Over)
		c.Text(x+2, top, "󰍉", fg(t.Accent))
		a.find.text.Draw(c, x+5, top, w-24, 1, fg(t.Text), "Search in this chat", fg(t.Faint), a.focus == "find")
		status := "nothing"
		if len(a.find.hits) > 0 {
			status = fmt.Sprintf("%d of %d", a.find.at+1, len(a.find.hits))
		}
		c.Right(x+w-8, top, status, fg(t.Low))
		for i, b := range []string{"󰁝", "󰁅", "󰅖"} {
			i := i
			c.Text(x+w-7+i*2, top, b, fg(t.Low))
			c.Hit(Hit{X: x + w - 7 + i*2, Y: top, W: 2, H: 1, Key: "find" + b, Do: func() { a.findMove([]int{1, -1, 0}[i]) }})
		}
		top++
	}
	foot := a.drawFoot(c, x, w, ch)
	a.drawMessages(c, x, top, w, a.h-foot-top, ch)
}

func (a *App) subtitle(ch *Chat) string {
	if s := a.typingIn(ch.JID); s != "" {
		return s
	}
	switch ch.Kind {
	case Group:
		g := a.st.Group(ch.JID)
		if g == nil {
			return "Group"
		}
		var names []string
		for _, m := range g.Members {
			if m.JID != a.me {
				names = append(names, a.short(m.JID))
			}
		}
		sort.Strings(names)
		return fmt.Sprintf("%d members: %s", len(g.Members), strings.Join(append(names, "You"), ", "))
	case Channel:
		if i := a.st.Channel(ch.JID); i != nil {
			return thousands(i.Followers) + " followers"
		}
		return "Channel"
	case Broadcast:
		return "Broadcast list"
	}
	if a.online[ch.JID] {
		return "online"
	}
	if at := a.st.LastSeen(ch.JID); at > 0 {
		return "last seen " + a.whenLong(at)
	}
	if p := a.people[ch.JID]; p.About != "" {
		return clean(p.About)
	}
	return Phone(ch.JID)
}
func (a *App) subtitleColor(ch *Chat) Color {
	if a.typingIn(ch.JID) != "" {
		return a.th.Accent
	}
	if a.online[ch.JID] {
		return a.th.Green
	}
	return a.th.Low
}
func (a *App) whenLong(at int64) string {
	d := a.day(at)
	if d == "Today" || d == "Yesterday" {
		d = strings.ToLower(d)
	}
	return d + " at " + a.clock(at)
}
func thousands(n int) string {
	s := itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + " " + s[i:]
	}
	return s
}

// ---- Messages ----

func (a *App) measure() {
	a.total = 0
	for i := range a.msgs {
		a.total += a.block(i).c.H
	}
}

func (a *App) drawMessages(c *Canvas, x, y, w, h int, ch *Chat) {
	t := a.th
	if a.blockW != w {
		a.blockW, a.blocks = w, map[*Msg]*block{}
	}
	a.view = h
	a.measure()
	if a.total <= h && a.older == 0 && len(a.msgs) > 0 && a.eng != nil && len(a.msgs) >= 80 {
		a.more()
		a.measure()
	}
	most := max(0, a.total-h)
	a.scroll = max(0, min(a.scroll, most))
	if a.scroll >= most-h/2 && most > 0 && a.older != 1 && len(a.msgs) > 0 {
		if before := len(a.msgs); a.older != 2 || true {
			a.more()
			if len(a.msgs) != before {
				a.measure()
				most = max(0, a.total-h)
			}
		}
	}
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "messages", Do: func() { a.focus = "chat" }, Wheel: func(by int) {
		a.scroll = max(0, min(a.scroll-by*3, max(0, a.total-a.view)))
		a.read()
	}})
	if len(a.msgs) == 0 {
		text := "No messages here yet. Say hello 👋"
		if ch.Kind == Channel {
			text = "Getting the latest posts"
			if a.older == 2 {
				text = "Nothing was posted yet"
			} else if a.older == 0 {
				a.older = 1
				chat := a.open
				a.ask(engine.Req{Do: "older", Chat: chat}, func(r engine.Res, err error) {
					a.older = 2
					if chat == a.open {
						a.reloadMessages(false)
					}
				})
			}
		}
		c.Text(x+(w-Width(text))/2, y+h/2, text, fg(t.Low))
	}
	// From the bottom up
	at := y + h + a.scroll
	if a.total < h {
		at = y + a.total
	}
	for i := len(a.msgs) - 1; i >= 0 && at > y; i-- {
		b, m := a.block(i), a.msgs[i]
		at -= b.c.H
		if at >= y+h {
			continue
		}
		from, to := max(0, y-at), min(b.c.H, y+h-at)
		if a.picked[m.ID] || a.sel == m.ID && a.focus == "chat" {
			c.Fill(x, max(y, at+b.y), w, min(y+h, at+b.c.H)-max(y, at+b.y), mixColor(t.Shade, t.Theirs, .45))
			mark := t.Violet
			if a.picked[m.ID] {
				mark = t.Accent
			}
			for j := max(y, at+b.y); j < min(y+h, at+b.c.H); j++ {
				c.Text(x, j, "▌", fg(mark))
			}
		}
		if m.Kind != "system" {
			m := m
			c.Hit(Hit{X: x, Y: max(y, at+b.y), W: w, H: min(y+h, at+b.c.H) - max(y, at+b.y), Key: "msg" + m.ID, Do: func() {
				a.focus, a.sel = "chat", m.ID
				if len(a.picked) > 0 {
					a.pickOne(m.ID)
				}
			}, Menu: func(px, py int) { a.focus, a.sel = "chat", m.ID; a.messageMenu(px, py, m) }})
		}
		c.Paste(b.c, x, max(y, at), from, to-from)
		if m.Kind != "system" && m.Kind != "gone" && a.mouseIn(x, max(y, at+b.y), w, min(y+h, at+b.c.H)) && len(a.over) == 0 && a.drag == nil {
			a.drawTools(c, x, w, max(y, at+b.y)+min(1, b.c.H-1), b, m)
		}
	}
	if a.older == 1 && a.scroll >= most-2 && len(a.msgs) > 0 {
		text := " 󰑓 Asking your phone for older messages "
		c.Text(x+(w-Width(text))/2, y, text, fg(t.Low).on(t.Over))
	}
	if a.scroll > 2 {
		label := "󰁅 Newest"
		if ch.Unread > 0 {
			label = fmt.Sprintf("󰁅 %d new", ch.Unread)
		}
		at := x + w - pillWidth(label) - 2
		end := c.Pill(at, y+h-1, label, t.Ink, t.Accent, Bold)
		c.Hit(Hit{X: at, Y: y + h - 1, W: end - at, H: 1, Key: "newest", Do: func() { a.scroll = 0; a.read() }})
	}
}

func (a *App) mouseIn(x, y, w, bottom int) bool {
	return a.mx >= x && a.mx < x+w && a.my >= y && a.my < bottom
}

// drawTools shows small buttons beside the message under the mouse.
func (a *App) drawTools(c *Canvas, x, w, y int, b *block, m *Msg) {
	at := x + b.x + b.w + 1
	if m.Mine {
		at = x + b.x - 10
	}
	if at < x || at+9 > x+w {
		return
	}
	for i, k := range []struct {
		icon, tip string
		do        func(px, py int)
	}{{"󰇵", "React", func(px, py int) { a.reactMenu(px, py, m) }}, {"󰑚", "Answer", func(int, int) { a.answer(m) }}, {"󰇙", "More", func(px, py int) { a.sel = m.ID; a.messageMenu(px, py, m) }}} {
		px := at + i*3
		st := fg(a.th.Low)
		if a.mx >= px && a.mx < px+3 && a.my == y {
			st = fg(a.th.Accent)
		}
		c.Text(px+1, y, k.icon, st)
		k := k
		c.Hit(Hit{X: px, Y: y, W: 3, H: 1, Key: "tool" + k.tip + m.ID, Tip: k.tip, Do: func() { k.do(px, y+1) }})
	}
}

func sameDay(a, b int64) bool {
	x, y := time.Unix(a, 0), time.Unix(b, 0)
	return x.YearDay() == y.YearDay() && x.Year() == y.Year()
}

// block draws a message, or takes it from memory.
func (a *App) block(i int) *block {
	m := a.msgs[i]
	if b := a.blocks[m]; b != nil {
		return b
	}
	var before, after *Msg
	if i > 0 {
		before = a.msgs[i-1]
	}
	if i+1 < len(a.msgs) {
		after = a.msgs[i+1]
	}
	b := a.build(m, before, after, a.blockW)
	a.blocks[m] = b
	return b
}

// piece is a part of a bubble: text, a picture, a bar.
type piece struct {
	w, h int
	draw func(c *Canvas, x, y, w int)
}

func (a *App) build(m, before, after *Msg, W int) *block {
	t := a.th
	head := 0
	newDay := before == nil || !sameDay(before.At, m.At)
	if newDay {
		head += 2
	}
	unread := m.ID == a.unreadAt
	if unread {
		head += 2
	}
	b := &block{}
	top := func(c *Canvas) {
		y := 0
		if newDay {
			text := a.day(m.At)
			c.Pill((W-pillWidth(text))/2, 1, text, t.Soft, t.Over, 0)
			y += 2
		}
		if unread {
			text := " Unread "
			for x := 2; x < W-2; x++ {
				c.Text(x, y+1, "─", fg(mixColor(t.Accent, t.Ink, .5)))
			}
			c.Text((W-Width(text))/2, y+1, text, fg(t.Accent))
		}
	}
	if m.Kind == "system" || m.Kind == "call" && m.Text != "" {
		st, icon := fg(t.Low), ""
		if m.Kind == "call" {
			icon = "󰏲 "
			if strings.HasPrefix(m.Text, "Missed") {
				st = fg(t.Red)
			}
		}
		lines := wrap([]Line{{{Text: icon + clean(m.Text), Style: st}}}, min(W-8, 70))
		c := NewCanvas(W, head+len(lines)+1)
		top(c)
		for j, l := range lines {
			c.Line((W-l.width())/2, head+1+j, l)
		}
		b.c, b.y, b.w, b.x = c, head+1, W, 0
		return b
	}

	kind := KindOf(m.Chat)
	group := kind == Group && !m.Mine
	run := before != nil && !newDay && !unread && before.Sender == m.Sender && before.Mine == m.Mine && before.Kind != "system" && before.Kind != "call" && m.At-before.At < 600
	runs := after != nil && after.Sender == m.Sender && after.Mine == m.Mine && after.Kind != "system" && after.Kind != "call" && after.At-m.At < 600 && sameDay(after.At, m.At)
	left := 2
	if group {
		left = 7
	}
	room := min(W-left-4, max(24, min(W*3/4, 88)))
	bg := t.Theirs
	if m.Mine {
		bg = t.Mine
	}
	parts, bare := a.parts(m, room-4, bg, b, group && !run)
	inner := 0
	for _, p := range parts {
		inner = max(inner, p.w)
	}
	// Time, ticks and other marks go behind the last line if there is room
	foot := a.footer(m)
	fw := foot.width()
	last := parts[len(parts)-1]
	beside := last.h == 1 && last.w+fw+2 <= room-4 && !bare && last.draw != nil && m.Poll == nil
	if beside {
		inner = max(inner, last.w+fw+2)
	} else {
		inner = max(inner, fw)
	}
	inner = min(inner, room-4)
	bw := inner + 4
	h := 0
	for _, p := range parts {
		h += p.h
	}
	if !beside {
		h++
	}
	bottom := 0
	reacts := a.reactLine(m, bg)
	if len(reacts) > 0 || !runs {
		bottom = 1
	}
	x := left
	if m.Mine {
		x = W - bw - 2
	}
	c := NewCanvas(W, head+1+h+bottom)
	top(c)
	y := head + 1
	if !bare {
		edge := func(y int, left, mid, right string) {
			for i := x + 1; i < x+bw-1; i++ {
				c.Text(i, y, mid, fg(bg))
			}
			c.Text(x, y, left, fg(bg))
			c.Text(x+bw-1, y, right, fg(bg))
		}
		edge(head, "▗", "▄", "▖")
		c.Fill(x, y, bw, h, bg)
		if bottom == 1 {
			edge(y+h, "▝", "▀", "▘")
		}
	}
	if group && !runs {
		b.waits = a.avatar(c, 2, max(y+h-2, head), 4, 2, m.Sender) || b.waits
		who := m.Sender
		c.Hit(Hit{X: 2, Y: max(y+h-2, head), W: 4, H: 2, Key: "face" + m.ID, Do: func() { a.openInfo(who) }})
	}
	py := y
	for i, p := range parts {
		p.draw(c, x+2, py, inner)
		py += p.h
		if i == len(parts)-1 {
			if beside {
				c.Line(x+bw-2-fw, py-1, foot)
			} else {
				c.Line(x+bw-2-fw, py, foot)
			}
		}
	}
	if len(reacts) > 0 {
		rx := x + 2
		if m.Mine {
			rx = max(1, x+bw-2-reacts.width()-2)
		}
		c.Text(rx, y+h, capL, fg(t.Raised))
		end := c.Line(rx+1, y+h, reacts)
		c.Text(end, y+h, capR, fg(t.Raised))
		c.Hit(Hit{X: rx, Y: y + h, W: end - rx + 1, H: 1, Key: "reacts" + m.ID, Do: func() { a.whoReacted(m) }})
	}
	b.c, b.x, b.w, b.y = c, x, bw, head
	return b
}

func (a *App) footer(m *Msg) Line {
	t := a.th
	var out Line
	add := func(s string, color Color) { out = append(out, Span{Text: s, Style: fg(color)}) }
	soft := mixColor(t.Low, t.Text, .15)
	if m.Pinned {
		add("󰐃 ", soft)
	}
	if m.Starred {
		add("󰓎 ", t.Yellow)
	}
	if m.Kept {
		add("󰃀 ", soft)
	} else if m.Expires > 0 && m.Chat != StatusChat {
		add("󰔟 ", soft)
	}
	if m.Views > 0 {
		add("󰈈 "+thousands(m.Views)+"  ", soft)
	}
	if m.Edited {
		add("edited ", soft)
	}
	add(a.clock(m.At), soft)
	if m.Mine && KindOf(m.Chat) != Channel && m.Kind != "gone" {
		color := soft
		if m.State >= Read {
			color = t.Cyan
		} else if m.State == Failed {
			color = t.Red
		}
		add(" "+ticks[m.State], color)
		if m.State == Failed {
			out[len(out)-1].Do = func() { a.do(engine.Req{Do: "retry", Chat: m.Chat, ID: m.ID}, "") }
		}
	}
	return out
}

func (a *App) reactLine(m *Msg, _ Color) Line {
	if len(m.Reacts) == 0 {
		return nil
	}
	count, mine := map[string]int{}, map[string]bool{}
	var order []string
	for _, r := range m.Reacts {
		if count[r.Emoji] == 0 {
			order = append(order, r.Emoji)
		}
		count[r.Emoji] += max(1, r.N)
		mine[r.Emoji] = mine[r.Emoji] || r.By == a.me && a.me != ""
	}
	sort.SliceStable(order, func(i, j int) bool { return count[order[i]] > count[order[j]] })
	var out Line
	for i, e := range order[:min(len(order), 8)] {
		s := clean(e)
		if n := count[e]; n > 1 {
			s += " " + thousands(n)
		}
		if i > 0 {
			s = "  " + s
		}
		st := fg(a.th.Soft).on(a.th.Raised)
		if mine[e] {
			st = st.color(a.th.Accent)
		}
		out = append(out, Span{Text: s, Style: st})
	}
	return out
}

func textPiece(lines []Line) piece {
	w := 0
	for _, l := range lines {
		w = max(w, l.width())
	}
	return piece{w: w, h: len(lines), draw: func(c *Canvas, x, y, _ int) {
		for i, l := range lines {
			c.Line(x, y+i, l)
		}
	}}
}

// split1 makes the last line a piece of its own, so that the time can stand beside it.
func (a *App) textPieces(lines []Line) []piece {
	if len(lines) < 2 {
		return []piece{textPiece(lines)}
	}
	return []piece{textPiece(lines[:len(lines)-1]), textPiece(lines[len(lines)-1:])}
}

func (a *App) picPiece(m *Msg, b *block, path string, thumb []byte, cols, rows int, shape Shape, frame int, badge string, do func()) piece {
	cells := a.pics.get(path, nil, cols, rows, shape, frame)
	if cells == nil {
		if path != "" {
			b.waits = true
		}
		if cells = a.pics.get("", thumb, cols, rows, shape, 0); cells == nil && len(thumb) > 0 {
			b.waits = true
		}
	}
	return piece{w: cols, h: rows, draw: func(c *Canvas, x, y, _ int) {
		if cells == nil {
			c.Fill(x, y, cols, rows, mixColor(a.th.Raised, a.th.Ink, .3))
		}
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
		if badge != "" {
			w := pillWidth(badge)
			c.Pill(x+(cols-w)/2, y+rows/2, badge, 0xffffff, 0x20284a, Bold)
		}
		if do != nil {
			c.Hit(Hit{X: x, Y: y, W: cols, H: rows, Key: "pic" + m.ID, Do: do})
		}
	}}
}

// fitCells finds a size for a picture that looks right in cells.
func (a *App) fitCells(w, h, maxC, maxR int) (int, int) {
	if w <= 0 || h <= 0 {
		w, h = 4, 3
	}
	k := float64(a.pics.cw) / float64(a.pics.ch) * float64(h) / float64(w) // rows per column
	cols := maxC
	rows := int(math.Round(float64(cols) * k))
	if rows > maxR {
		rows = maxR
		cols = int(math.Round(float64(rows) / k))
	}
	return max(6, min(cols, maxC)), max(2, rows)
}

// need gets the file of a message in the background if the settings allow it.
func (a *App) need(m *Msg) {
	if m.Media == nil || m.Media.Path != "" || a.getting[m.ID] || a.state != engine.Online {
		return
	}
	limit := int64(12 << 20)
	switch a.st.Fact("auto_" + map[string]string{"image": "photos", "sticker": "photos", "gif": "videos", "video": "videos", "note": "videos", "voice": "voice", "audio": "voice", "file": "files"}[m.Kind]) {
	case "1":
		limit = 100 << 20
	case "0":
		return
	default:
		if m.Kind == "video" || m.Kind == "file" || m.Kind == "audio" || m.Kind == "note" {
			return
		}
	}
	if m.Media.Size > limit {
		return
	}
	a.getting[m.ID] = true
	a.ask(engine.Req{Do: "download", Chat: m.Chat, ID: m.ID}, func(engine.Res, error) {})
}

// parts makes the content of a bubble. bare messages, like stickers, have no background.
func (a *App) parts(m *Msg, w int, bg Color, b *block, named bool) (out []piece, bare bool) {
	t := a.th
	base := fg(t.Text)
	mentions := map[string]string{}
	for _, j := range m.Mentions {
		u, _, _ := strings.Cut(j, "@")
		mentions[u] = j
	}
	if named {
		color := t.person(m.Sender)
		who := m.Sender
		line := Line{{Text: cut(a.name(m.Sender), w-8), Style: fg(color).with(Bold), Do: func() { a.openInfo(who) }}}
		out = append(out, textPiece([]Line{line}))
	}
	if m.Forward > 0 {
		text := "󰒖 Forwarded"
		if m.Forward > 4 {
			text = "󰒖󰒖 Forwarded many times"
		}
		out = append(out, textPiece([]Line{{{Text: text, Style: fg(t.Low).with(Italic)}}}))
	}
	if q := m.Quote; q != nil {
		out = append(out, a.quotePiece(q, m.Chat, w, bg, b))
	}
	caption := func() {
		if m.Text != "" {
			out = append(out, a.textPieces(wrap(a.format(m.Text, base, mentions), w))...)
		}
	}
	open := func() { a.openMedia(m) }
	button := func(label string, do func()) piece {
		return piece{w: pillWidth(label), h: 1, draw: func(c *Canvas, x, y, _ int) {
			end := c.Pill(x, y, label, t.Text, t.Raised, 0)
			c.Hit(Hit{X: x, Y: y, W: end - x, H: 1, Key: label + m.ID, Do: do})
		}}
	}
	note := func(icon, text string, color Color) {
		out = append(out, a.textPieces(wrap([]Line{{{Text: icon + " ", Style: fg(color)}, {Text: clean(text), Style: fg(t.Soft).with(Italic)}}}, w))...)
	}
	switch m.Kind {
	case "gone":
		text := "This message was deleted"
		if m.Mine {
			text = "You deleted this message"
		} else if m.Text != "" {
			text = "Deleted by the admin " + m.Text
		}
		note("󰜺", text, t.Low)
	case "hidden":
		note("󰈈", "View once. WhatsApp shows this only on your phone", t.Accent)
	case "unknown":
		text := m.Text
		if text == "" {
			text = "This kind of message only opens on your phone"
		}
		note("󰘥", text, t.Yellow)
	case "image", "video", "gif", "note":
		a.need(m)
		cols, rows := a.fitCells(m.Media.W, m.Media.H, min(w, 52), min(18, max(6, a.h/2)))
		shape, badge := Rounded, ""
		if m.Kind == "note" {
			cols, rows = a.fitCells(1, 1, min(w, 30), 11)
			shape = Circle
		}
		path := m.Media.Path
		switch {
		case m.Once:
			path, badge = "", "󰈈 View once"
			if m.Mine {
				badge = "󰈈 Sent to view once"
			}
		case m.Kind == "image" && path == "" && !a.getting[m.ID]:
			badge = "󰇚 " + Size(m.Media.Size)
		case m.Kind != "image":
			badge = "󰐊"
			if m.Media.Seconds > 0 {
				badge += " " + Length(m.Media.Seconds)
			}
			if m.Kind == "gif" {
				badge = "󰐊 GIF"
			}
			if path == "" && len(m.Media.Thumb) > 0 {
				badge += "  󰇚 " + Size(m.Media.Size)
			}
		}
		if path == "" && len(m.Media.Thumb) == 0 {
			rows = min(rows, 6)
		}
		out = append(out, a.picPiece(m, b, path, m.Media.Thumb, cols, rows, shape, 0, badge, open))
		caption()
	case "sticker":
		a.need(m)
		out = append(out, a.picPiece(m, b, m.Media.Path, m.Media.Thumb, 14, max(4, int(14*float64(a.pics.cw)/float64(a.pics.ch))), Free, a.stickerFrame(m), "", func() { a.stickerMenu(m) }))
		return out, true
	case "voice", "audio":
		a.need(m)
		out = append(out, a.soundPiece(m, w, bg))
		if m.Kind == "audio" && m.Media.Name != "" {
			out = append(out, textPiece([]Line{{{Text: cut(clean(m.Media.Name), w), Style: fg(t.Soft)}}}))
		}
	case "file":
		a.need(m)
		facts := Size(m.Media.Size)
		if m.Media.Pages > 0 {
			facts += fmt.Sprintf("  ·  %d pages", m.Media.Pages)
		}
		if m.Media.Path == "" {
			facts += "  ·  󰇚"
			if a.getting[m.ID] {
				facts += " downloading"
			}
		}
		name := clean(m.Media.Name)
		fw := min(w, max(24, max(Width(name), Width(facts))+6))
		out = append(out, piece{w: fw, h: 2, draw: func(c *Canvas, x, y, W int) {
			c.Fill(x, y, W, 2, mixColor(bg, t.Ink, .3))
			c.Text(x+1, y, fileIcon(name), fg(t.Violet))
			c.Fit(x+4, y, W-5, name, fg(t.Text).with(Bold))
			c.Fit(x+4, y+1, W-5, facts, fg(t.Low))
			c.Hit(Hit{X: x, Y: y, W: W, H: 2, Key: "file" + m.ID, Do: open})
		}})
		caption()
	case "place", "live":
		p := m.Place
		name := clean(p.Name)
		if name == "" {
			name = "Location"
			if m.Kind == "live" {
				name = "Live location"
			}
		}
		lines := []Line{{{Text: "󰍎 ", Style: fg(t.Red)}, {Text: cut(name, w-3), Style: base.with(Bold)}}}
		if p.Address != "" {
			lines = append(lines, wrap([]Line{{{Text: clean(p.Address), Style: fg(t.Soft)}}}, w)...)
		}
		if m.Media != nil && len(m.Media.Thumb) > 0 {
			out = append(out, a.picPiece(m, b, "", m.Media.Thumb, min(w, 40), 8, Rounded, 0, "", nil))
		}
		lines = append(lines, Line{{Text: fmt.Sprintf("%.5f, %.5f", p.Lat, p.Lon), Style: fg(t.Low)}})
		url := fmt.Sprintf("https://maps.google.com/?q=%.6f,%.6f", p.Lat, p.Lon)
		out = append(out, textPiece(lines), button("Open the map", func() { a.openURL(url) }))
		caption()
	case "contact":
		for _, p := range m.People {
			jid := p.JID
			name := clean(p.Name)
			out = append(out, textPiece([]Line{{{Text: "󰀄 ", Style: fg(t.Violet)}, {Text: cut(name, w-3), Style: base.with(Bold)}}, {{Text: "  " + clean(p.Phone), Style: fg(t.Low)}}}))
			if jid != "" {
				out = append(out, piece{w: 18, h: 1, draw: func(c *Canvas, x, y, _ int) {
					end := c.Pill(x, y, "Message", t.Text, t.Raised, 0)
					c.Hit(Hit{X: x, Y: y, W: end - x, H: 1, Key: "write" + jid, Do: func() { a.openChat(jid) }})
					if a.people[jid].Full == "" {
						from := end + 1
						end = c.Pill(from, y, "Save", t.Text, t.Raised, 0)
						c.Hit(Hit{X: from, Y: y, W: end - from, H: 1, Key: "save" + jid, Do: func() { a.saveContact(jid, name) }})
					}
				}})
			}
		}
	case "poll":
		out = append(out, a.pollPieces(m, w, bg)...)
	case "event":
		out = append(out, a.eventPieces(m, w)...)
	case "invite":
		i := m.Invite
		what := "Group invitation"
		if i.Channel {
			what = "Invitation to manage a channel"
		}
		out = append(out, textPiece([]Line{{{Text: "󰡉 ", Style: fg(t.Violet)}, {Text: cut(clean(i.Name), w-3), Style: base.with(Bold)}}, {{Text: "  " + what, Style: fg(t.Low)}}}))
		if !m.Mine && !i.Channel {
			out = append(out, button("Join", func() {
				a.ask(engine.Req{Do: "accept", Chat: m.Chat, ID: m.ID}, func(r engine.Res, err error) {
					if err != nil {
						a.problem(err)
					} else {
						a.openChat(r.ID)
					}
				})
			}))
		}
		caption()
	default:
		if l := m.Link; l != nil {
			out = append(out, a.linkPieces(l, m, w, bg, b)...)
		}
		out = append(out, a.textPieces(wrap(a.format(m.Text, base, mentions), w))...)
		if m.Color != 0 && m.Chat == StatusChat {
			break
		}
	}
	for _, x := range m.Buttons {
		out = append(out, textPiece([]Line{{{Text: "󰌑 " + cut(clean(x), w-3), Style: fg(t.Link)}}}))
	}
	if len(out) == 0 {
		out = append(out, textPiece([]Line{{{Text: " ", Style: base}}}))
	}
	return out, false
}

func (a *App) quotePiece(q *Quote, chat string, w int, bg Color, b *block) piece {
	t := a.th
	color := t.person(q.Sender)
	name := a.name(q.Sender)
	if q.Mine || q.Sender == a.me && a.me != "" {
		name, color = "You", t.Accent
	}
	if q.Chat == StatusChat {
		name += "  ·  Status"
	}
	text := strings.NewReplacer("*", "", "```", "", "`", "").Replace(clean(q.Text))
	extra := 0
	var cells [][]Cell
	if len(q.Thumb) > 0 {
		extra = 6
		if cells = a.pics.get("", q.Thumb, 5, 2, Rounded, 0); cells == nil {
			b.waits = true
		}
	}
	qw := min(w, max(Width(name), Width(text))+4+extra)
	return piece{w: qw, h: 2, draw: func(c *Canvas, x, y, W int) {
		c.Fill(x, y, W, 2, mixColor(bg, t.Ink, .35))
		c.Text(x, y, "▎", fg(color))
		c.Text(x, y+1, "▎", fg(color))
		c.Fit(x+2, y, W-3-extra, name, fg(color).with(Bold))
		c.Fit(x+2, y+1, W-3-extra, text, fg(t.Soft))
		for j := range cells {
			for i, cell := range cells[j] {
				cell.Style.Bg = mixColor(bg, t.Ink, .35)
				*c.at(x+W-5+i, y+j) = cell
			}
		}
		from := chat
		if q.Chat != "" {
			from = q.Chat
		}
		c.Hit(Hit{X: x, Y: y, W: W, H: 2, Key: "quote" + q.ID, Do: func() {
			if from == StatusChat {
				a.watchStatus(q.Sender, q.ID)
			} else {
				a.jump(from, q.ID)
			}
		}})
	}}
}

func (a *App) linkPieces(l *Link, m *Msg, w int, bg Color, b *block) []piece {
	t := a.th
	var out []piece
	if len(l.Thumb) > 0 {
		out = append(out, a.picPiece(m, b, "", l.Thumb, min(w, 40), 9, Rounded, 0, "", func() { a.openURL(l.URL) }))
	}
	lines := wrap([]Line{{{Text: clean(l.Title), Style: fg(t.Text).with(Bold)}}}, min(w, 60)-2)
	if len(lines) > 2 {
		lines = lines[:2]
	}
	if l.Text != "" {
		more := wrap([]Line{{{Text: strings.ReplaceAll(clean(l.Text), "\n", " "), Style: fg(t.Soft)}}}, min(w, 60)-2)
		lines = append(lines, more[:min(len(more), 2)]...)
	}
	host := l.URL
	if _, after, ok := strings.Cut(host, "://"); ok {
		host = after
	}
	host, _, _ = strings.Cut(host, "/")
	lines = append(lines, Line{{Text: "󰌷 " + clean(host), Style: fg(t.Low)}})
	width := 0
	for _, x := range lines {
		width = max(width, x.width())
	}
	return append(out, piece{w: width + 2, h: len(lines), draw: func(c *Canvas, x, y, W int) {
		c.Fill(x, y, W, len(lines), mixColor(bg, t.Ink, .3))
		for i, l := range lines {
			c.Line(x+1, y+i, l)
		}
		c.Hit(Hit{X: x, Y: y, W: W, H: len(lines), Key: "link" + m.ID, Do: func() { a.openURL(l.URL) }})
	}})
}

func (a *App) pollPieces(m *Msg, w int, bg Color) []piece {
	t := a.th
	out := []piece{textPiece(wrap(a.format(m.Poll.Question, fg(t.Text).with(Bold), nil), w))}
	kind := "Choose one"
	if m.Poll.Many {
		kind = "Choose one or more"
	}
	out = append(out, textPiece([]Line{{{Text: "󰐟 " + kind, Style: fg(t.Low)}}}))
	count, mine, voters := map[string]int{}, map[string]bool{}, 0
	for _, v := range m.Votes {
		if len(v.Options) > 0 {
			voters++
		}
		for _, o := range v.Options {
			count[o]++
			mine[o] = mine[o] || v.By == a.me
		}
	}
	wide := min(w, 44)
	for _, o := range m.Poll.Options {
		o := o
		out = append(out, piece{w: wide, h: 2, draw: func(c *Canvas, x, y, W int) {
			mark, color := "󰄰", t.Low
			if m.Poll.Many {
				mark = "󰄱"
			}
			if mine[o] {
				if mark, color = "󰄴", t.Accent; m.Poll.Many {
					mark = "󰄵"
				}
			}
			c.Text(x, y, mark, fg(color))
			n := itoa(count[o])
			c.Fit(x+3, y, W-5-len(n), clean(o), fg(t.Text))
			c.Right(x+W, y, n, fg(t.Soft))
			full := 0
			if voters > 0 {
				full = (W - 3) * count[o] / voters
			}
			for i := 0; i < W-3; i++ {
				if i < full {
					c.Text(x+3+i, y+1, "━", fg(t.Accent))
				} else {
					c.Text(x+3+i, y+1, "─", fg(mixColor(bg, t.Text, .2)))
				}
			}
			c.Hit(Hit{X: x, Y: y, W: W, H: 2, Key: "vote" + o + m.ID, Do: func() { a.vote(m, o) }})
		}})
	}
	text := itoa(voters) + " votes"
	if voters == 1 {
		text = "1 vote"
	}
	return append(out, textPiece([]Line{{{Text: text, Style: fg(t.Link), Do: func() { a.whoVoted(m) }}}}))
}

func (a *App) vote(m *Msg, option string) {
	var now []string
	for _, v := range m.Votes {
		if v.By == a.me {
			now = append(now, v.Options...)
		}
	}
	var next []string
	had := false
	for _, o := range now {
		if o == option {
			had = true
		} else if m.Poll.Many {
			next = append(next, o)
		}
	}
	if !had {
		next = append(next, option)
	}
	a.do(engine.Req{Do: "vote", Chat: m.Chat, ID: m.ID, IDs: next}, "")
}

func (a *App) eventPieces(m *Msg, w int) []piece {
	t, e := a.th, m.Event
	when := time.Unix(e.From, 0).Format("Mon 2 Jan, 15:04")
	if e.To > e.From {
		when += " to " + time.Unix(e.To, 0).Format("15:04")
	}
	title := fg(t.Text).with(Bold)
	if e.Cancelled {
		title = title.with(Strike)
	}
	lines := []Line{{{Text: "󰃭 ", Style: fg(t.Accent)}, {Text: cut(clean(e.Name), w-3), Style: title}}, {{Text: "󰥔 " + when, Style: fg(t.Soft)}}}
	if e.Place != "" {
		lines = append(lines, Line{{Text: "󰍎 " + cut(clean(e.Place), w-3), Style: fg(t.Soft)}})
	}
	if e.Link != "" {
		lines = append(lines, Line{{Text: "󰌷 " + cut(clean(e.Link), w-3), Style: fg(t.Link), Do: func() { a.openURL(e.Link) }}})
	}
	if e.Text != "" {
		lines = append(lines, wrap(a.format(e.Text, fg(t.Text), nil), w)...)
	}
	out := []piece{textPiece(lines)}
	if e.Cancelled {
		return append(out, textPiece([]Line{{{Text: "Cancelled", Style: fg(t.Red)}}}))
	}
	count, mine := map[string]int{}, ""
	for _, v := range m.Votes {
		if len(v.Options) > 0 {
			count[v.Options[0]]++
			if v.By == a.me {
				mine = v.Options[0]
			}
		}
	}
	out = append(out, piece{w: min(w, 38), h: 1, draw: func(c *Canvas, x, y, _ int) {
		for _, o := range []string{"going", "maybe", "not going"} {
			label := strings.ToUpper(o[:1]) + o[1:]
			if n := count[o]; n > 0 {
				label += " " + itoa(n)
			}
			text, bg := t.Text, t.Raised
			if mine == o {
				text, bg = t.Ink, t.Accent
			}
			end := c.Pill(x, y, label, text, bg, 0)
			o := o
			c.Hit(Hit{X: x, Y: y, W: end - x, H: 1, Key: o + m.ID, Do: func() { a.do(engine.Req{Do: "answer_event", Chat: m.Chat, ID: m.ID, Text: o}, "") }})
			x = end + 1
		}
	}})
	if len(m.Votes) > 0 {
		out = append(out, textPiece([]Line{{{Text: "Who comes", Style: fg(t.Link), Do: func() { a.whoVoted(m) }}}}))
	}
	return out
}

// ---- Selecting and doing things with messages ----

func (a *App) selected() *Msg {
	for _, m := range a.msgs {
		if m.ID == a.sel {
			return m
		}
	}
	return nil
}

func (a *App) moveSel(by int) {
	at := len(a.msgs)
	for i, m := range a.msgs {
		if m.ID == a.sel {
			at = i
		}
	}
	for i := at + by; i >= 0 && i < len(a.msgs); i += by {
		if a.msgs[i].Kind != "system" {
			a.sel = a.msgs[i].ID
			a.showSelected()
			return
		}
	}
	if by > 0 {
		a.focus, a.sel, a.scroll = "text", "", 0
		if c := a.byJID[a.open]; c != nil && (c.ReadOnly || c.Left) {
			a.focus = "chat"
		}
		a.read()
	} else {
		a.more()
	}
}

func (a *App) showSelected() {
	if a.blockW == 0 {
		return
	}
	a.measure()
	below := 0
	for i := len(a.msgs) - 1; i >= 0; i-- {
		h := a.block(i).c.H
		if a.msgs[i].ID == a.sel {
			view := max(a.view, 4)
			if below < a.scroll {
				a.scroll = below
			} else if below+h > a.scroll+view {
				a.scroll = min(below+h-view, below)
				if h < view {
					a.scroll = below + h - view
				}
			}
			a.scroll = max(0, a.scroll)
			return
		}
		below += h
	}
}

func (a *App) pickOne(id string) {
	if a.picked[id] {
		delete(a.picked, id)
	} else {
		a.picked[id] = true
	}
}

// chosen returns the picked messages in order, or the selected one.
func (a *App) chosen() []string {
	var out []string
	for _, m := range a.msgs {
		if a.picked[m.ID] {
			out = append(out, m.ID)
		}
	}
	if len(out) == 0 && a.sel != "" {
		out = []string{a.sel}
	}
	return out
}

func (a *App) chatKey(k Key) {
	if a.focus == "find" {
		a.findKey(k)
		return
	}
	m := a.selected()
	switch k.Name {
	case "up":
		a.moveSel(-1)
		return
	case "down":
		a.moveSel(1)
		return
	case "pgup":
		a.scroll += a.view - 2
		return
	case "pgdn":
		a.scroll = max(0, a.scroll-a.view+2)
		a.read()
		return
	case "home":
		a.scroll = a.total
		a.more()
		return
	case "end":
		a.scroll = 0
		a.sel = ""
		a.moveSel(-1)
		return
	case "esc":
		if len(a.picked) > 0 {
			a.picked = map[string]bool{}
			return
		}
		a.sel, a.find = "", nil
		a.focus = "text"
		if c := a.byJID[a.open]; c != nil && (c.ReadOnly || c.Left) || a.w < 90 && m == nil {
			a.focus = "list"
		}
		return
	case "left":
		a.focus = "list"
		return
	case "tab":
		a.focus = "text"
		if a.info != nil {
			a.focus = "info"
		}
		return
	}
	switch k.Text {
	case "?":
		a.help()
		return
	case "/":
		a.startFind()
		return
	case "g":
		a.scroll = a.total
		return
	case "G":
		a.scroll, a.sel = 0, ""
		a.read()
		return
	}
	if m == nil {
		if k.Name == "enter" || k.Text == "i" {
			a.focus = "text"
		}
		return
	}
	if k.Name == "enter" {
		a.openMedia(m)
		return
	}
	for _, i := range a.messageItems(m) {
		if i.Key != "" && i.Key == k.Text {
			i.Do()
			return
		}
	}
	if k.Text == "m" {
		a.messageMenu(-1, -1, m)
	}
}

func (a *App) answer(m *Msg) {
	if m.Kind == "gone" {
		return
	}
	a.reply, a.editing = m, nil
	a.focus, a.sel = "text", ""
}

func (a *App) messageItems(m *Msg) []Item {
	ids := a.chosen()
	many := len(ids) > 1
	ch := a.byJID[m.Chat]
	readonly := ch != nil && (ch.ReadOnly || ch.Left)
	kind := KindOf(m.Chat)
	group := a.st.Group(m.Chat)
	admin := group != nil && group.Admin(a.me)
	var out []Item
	add := func(ok bool, i Item) {
		if ok {
			out = append(out, i)
		}
	}
	live := m.Kind != "gone"
	add(live && !readonly && !many, Item{Icon: "󰑚", Name: "Answer", Key: "r", Do: func() { a.answer(m) }})
	add(live && !many, Item{Icon: "󰇵", Name: "React", Key: "e", Do: func() { a.reactMenu(-1, -1, m) }})
	add(live && m.Media != nil && m.Kind != "sticker" && !many, Item{Icon: "󰏌", Name: "Open", Key: "o", Do: func() { a.openOutside(m) }})
	add(live && m.Media != nil && !many && !m.Once, Item{Icon: "󰇚", Name: "Save to Downloads", Key: "S", Do: func() { a.saveMedia(m) }})
	add(live && (m.Text != "" || m.Place != nil || m.Link != nil) || many, Item{Icon: "󰆏", Name: "Copy", Key: "c", Do: func() { a.copyMessages(ids) }})
	add(live && !m.Once, Item{Icon: "󰒖", Name: "Forward", Key: "f", Do: func() {
		a.pickChats("Forward to", "Forward", true, nil, func(to []string) {
			a.do(engine.Req{Do: "forward", Chat: m.Chat, IDs: ids, People: to}, "Forwarded")
			a.picked = map[string]bool{}
			if len(to) == 1 {
				a.openChat(to[0])
			}
		})
	}})
	star := "Star"
	if m.Starred {
		star = "Remove the star"
	}
	add(live, Item{Icon: "󰓎", Name: star, Key: "s", Do: func() {
		a.do(engine.Req{Do: "star", Chat: m.Chat, IDs: ids, On: !m.Starred}, "")
		a.picked = map[string]bool{}
	}})
	add(!many && live && m.Mine && a.canEdit(m), Item{Icon: "󰏫", Name: "Edit", Key: "E", Do: func() { a.startEdit(m) }})
	if m.Pinned {
		add(!many && live, Item{Icon: "󰐃", Name: "Unpin", Key: "p", Do: func() { a.do(engine.Req{Do: "pin_message", Chat: m.Chat, ID: m.ID}, "") }})
	} else {
		add(!many && live && kind != Channel && !readonly, Item{Icon: "󰐃", Name: "Pin", Key: "p", Do: func() { a.pinMenu(m) }})
	}
	if ch != nil && ch.Timer > 0 && live && !many {
		name := "Keep in the chat"
		if m.Kept {
			name = "Don't keep"
		}
		out = append(out, Item{Icon: "󰃀", Name: name, Key: "k", Do: func() { a.do(engine.Req{Do: "keep", Chat: m.Chat, ID: m.ID, On: !m.Kept}, "") }})
	}
	add(!many && kind == Group && !m.Mine && live, Item{Icon: "󰍡", Name: "Answer " + a.short(m.Sender) + " privately", Key: "R", Do: func() {
		from := m
		a.openChat(m.Sender)
		a.reply, a.replyIn = from, m.Sender
	}})
	add(!many, Item{Icon: "󰋼", Name: "Info", Key: "i", Do: func() { a.messageInfo(m) }})
	add(!many && len(a.labels) > 0, Item{Icon: "󰓹", Name: "Label", Key: "l", Do: func() { a.labelMessage(m) }})
	select1 := "Select"
	if a.picked[m.ID] {
		select1 = "Unselect"
	}
	add(true, Item{Icon: "󰒆", Name: select1, Key: "v", Do: func() { a.pickOne(m.ID); a.moveSel(-1) }})
	add(!many && m.State == Failed, Item{Icon: "󰑓", Name: "Send again", Key: "t", Do: func() { a.do(engine.Req{Do: "retry", Chat: m.Chat, ID: m.ID}, "") }})
	add(true, Item{Icon: "󰩹", Name: "Delete", Key: "d", Danger: true, Do: func() { a.deleteMessages(ids, admin) }})
	return out
}

func (a *App) messageMenu(x, y int, m *Msg) { a.menu(x, y, "", a.messageItems(m)) }

func (a *App) canEdit(m *Msg) bool {
	switch m.Kind {
	case "text", "image", "video", "file":
		return m.State != Failed && (KindOf(m.Chat) == Channel || a.Now().Unix()-m.At < 15*60)
	}
	return false
}

func (a *App) startEdit(m *Msg) {
	a.keepDraft()
	a.editing, a.reply = m, nil
	a.text.Set(a.withNames(m))
	a.focus, a.sel = "text", ""
}

// withNames shows mentions as names while you edit.
func (a *App) withNames(m *Msg) string {
	s := m.Text
	for _, j := range m.Mentions {
		u, _, _ := strings.Cut(j, "@")
		s = strings.ReplaceAll(s, "@"+u, "@"+strings.TrimPrefix(a.name(j), "~"))
	}
	return s
}

func (a *App) deleteMessages(ids []string, admin bool) {
	chat := a.open
	all := true
	for _, id := range ids {
		m := a.st.Message(chat, id)
		if m == nil || m.Kind == "gone" || m.State == Failed || !m.Mine && !admin || m.Mine && a.Now().Unix()-m.At > 60*3600 {
			all = false
		}
	}
	what := "this message"
	if len(ids) > 1 {
		what = itoa(len(ids)) + " messages"
	}
	q := &Ask{Title: "Delete " + what + "?", Yes: "Delete for me", Danger: true, Text: "It disappears from all your devices.", Do: func() {
		a.do(engine.Req{Do: "delete", Chat: chat, IDs: ids}, "")
		a.picked, a.sel = map[string]bool{}, ""
	}}
	if all {
		q.Text = "For you it disappears from all your devices. For everyone it disappears from the chat, and the others see that something was deleted."
		q.Other = "Delete for everyone"
		q.OtherDo = func() {
			for _, id := range ids {
				a.do(engine.Req{Do: "revoke", Chat: chat, ID: id}, "")
			}
			a.picked, a.sel = map[string]bool{}, ""
		}
	}
	a.show(q)
}

func (a *App) copyMessages(ids []string) {
	var out []string
	for _, id := range ids {
		m := a.st.Message(a.open, id)
		if m == nil {
			continue
		}
		s := a.withNames(m)
		if s == "" && m.Link != nil {
			s = m.Link.URL
		}
		if m.Place != nil {
			s = strings.TrimSpace(fmt.Sprintf("%s %.6f, %.6f", m.Place.Name, m.Place.Lat, m.Place.Lon))
		}
		if len(ids) > 1 {
			if s == "" {
				s = m.Summary()
			}
			s = fmt.Sprintf("[%s] %s: %s", time.Unix(m.At, 0).Format("2 Jan 15:04"), strings.TrimPrefix(a.name(m.Sender), "~"), s)
		}
		out = append(out, s)
	}
	a.Copy(strings.Join(out, "\n"))
	a.picked = map[string]bool{}
	a.toast("󰆏", "Copied", "", nil)
}

func (a *App) pinMenu(m *Msg) {
	var items []Item
	for _, d := range []struct {
		name string
		days int64
	}{{"24 hours", 1}, {"7 days", 7}, {"30 days", 30}} {
		items = append(items, Item{Icon: "󰐃", Name: d.name, Do: func() {
			a.do(engine.Req{Do: "pin_message", Chat: m.Chat, ID: m.ID, On: true, N: d.days * 86400}, "Pinned")
		}})
	}
	a.menu(-1, -1, "Pin for everyone", items)
}

func (a *App) whoReacted(m *Msg) {
	var items []Item
	for _, r := range m.Reacts {
		if r.By == "" {
			items = append(items, Item{Icon: r.Emoji, Name: thousands(r.N), Do: func() {}})
			continue
		}
		who := r
		name := a.name(r.By)
		do := func() { a.openInfo(who.By) }
		if r.By == a.me {
			name, do = "You (take it away)", func() { a.do(engine.Req{Do: "react", Chat: m.Chat, ID: m.ID}, "") }
		}
		items = append(items, Item{Icon: r.Emoji, Name: name, Do: do})
	}
	if len(items) > 0 {
		a.menu(-1, -1, "Reactions", items)
	}
}

func (a *App) whoVoted(m *Msg) {
	a.show(&Page{Title: "Answers", Lines: func(a *App, w int) []Line {
		var out []Line
		options := []string{"going", "maybe", "not going"}
		if m.Poll != nil {
			options = m.Poll.Options
		}
		fresh := a.st.Message(m.Chat, m.ID)
		if fresh == nil {
			fresh = m
		}
		for _, o := range options {
			out = append(out, Line{{Text: cut(clean(o), w), Style: fg(a.th.Text).with(Bold)}})
			n := 0
			for _, v := range fresh.Votes {
				for _, x := range v.Options {
					if x == o {
						n++
						out = append(out, Line{{Text: "  " + a.name(v.By), Style: fg(a.th.person(v.By))}, {Text: "  " + a.when(v.At), Style: fg(a.th.Faint)}})
					}
				}
			}
			if n == 0 {
				out = append(out, Line{{Text: "  Nobody", Style: fg(a.th.Faint)}})
			}
			out = append(out, Line{})
		}
		return out
	}})
}

func (a *App) messageInfo(m *Msg) {
	a.show(&Page{Title: "Message info", Lines: func(a *App, w int) []Line {
		t := a.th
		row := func(k, v string) Line {
			return Line{{Text: fmt.Sprintf("%-12s", k), Style: fg(t.Low)}, {Text: cut(clean(v), w-12), Style: fg(t.Text)}}
		}
		out := []Line{row("From", a.name(m.Sender)), row("Sent", time.Unix(m.At, 0).Format("Monday 2 January 2006, 15:04:05"))}
		if m.Expires > 0 {
			out = append(out, row("Disappears", time.Unix(m.Expires, 0).Format("Monday 2 January, 15:04")))
		}
		if m.Media != nil {
			out = append(out, row("File", strings.TrimSpace(fmt.Sprintf("%s  %s  %s", m.Media.Name, m.Media.Mime, Size(m.Media.Size)))))
			if m.Media.Path != "" {
				out = append(out, row("Saved in", m.Media.Path))
			}
		}
		if m.Mine {
			all := a.st.Receipts(m.Chat, m.ID)
			got := map[string]bool{}
			list := func(title string, at func(Receipt) int64, color Color) {
				var some []Line
				for _, r := range all {
					if n := at(r); n > 0 && !got[r.By] {
						got[r.By] = true
						some = append(some, Line{{Text: "  " + a.name(r.By), Style: fg(t.Text)}, {Text: "  " + a.whenLong(n), Style: fg(t.Low)}})
					}
				}
				if len(some) > 0 {
					out = append(append(out, Line{}, Line{{Text: title, Style: fg(color).with(Bold)}}), some...)
				}
			}
			if m.Kind == "voice" {
				list("󰄭 Played by", func(r Receipt) int64 { return r.Played }, t.Cyan)
			}
			list("󰄭 Read by", func(r Receipt) int64 { return max(r.Read, r.Played) }, t.Cyan)
			list("󰄭 Delivered to", func(r Receipt) int64 { return r.Delivered }, t.Soft)
			if g := a.st.Group(m.Chat); g != nil {
				var rest []Line
				for _, p := range g.Members {
					if !got[p.JID] && p.JID != a.me {
						rest = append(rest, Line{{Text: "  " + a.name(p.JID), Style: fg(t.Soft)}})
					}
				}
				if len(rest) > 0 {
					out = append(append(out, Line{}, Line{{Text: "󰄬 Not there yet", Style: fg(t.Low).with(Bold)}}), rest...)
				}
			}
			if len(all) == 0 && KindOf(m.Chat) != Group {
				out = append(out, Line{}, row("State", map[int]string{Failed: "Not sent", Waiting: "On its way", Sent: "Sent", Delivered: "Delivered", Read: "Read", Played: "Played"}[m.State]))
			}
		}
		return out
	}})
}

// ---- Searching in a chat ----

func (a *App) startFind() {
	if a.open == "" {
		return
	}
	a.find = &finder{text: NewEditor()}
	a.find.text.One = true
	a.focus = "find"
}
func (a *App) findKey(k Key) {
	switch k.Name {
	case "esc":
		a.find, a.focus = nil, "text"
	case "enter", "up":
		a.findMove(1)
	case "down":
		a.findMove(-1)
	default:
		if a.find.text.Key(k) {
			a.find.hits, a.find.at = nil, -1
			if q := strings.TrimSpace(a.find.text.String()); q != "" {
				a.find.hits = a.st.Search(q, a.open, "", 500)
			}
			a.findMove(1)
		}
	}
}
func (a *App) findMove(by int) {
	f := a.find
	if by == 0 {
		a.find, a.focus = nil, "text"
		return
	}
	if f == nil || len(f.hits) == 0 {
		return
	}
	f.at = max(0, min(len(f.hits)-1, f.at+by))
	a.jump(a.open, f.hits[f.at].ID)
	a.find, a.focus = f, "find"
}
