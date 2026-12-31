package ui

import (
	"strconv"
	"strings"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
)

// Row is one entry of a list: a chat, a setting, a member.
type Row struct {
	Key                     string
	Icon, Title, Sub, Right string
	Avatar                  string
	Badge, Marks            string
	Header, Danger, Strong  bool
	Now                     bool // this one is open
	Toggle                  int  // 1 off, 2 on
	Tint                    Color
	SubTint                 Color
	Do                      func()
	Menu                    func(x, y int)
	Custom                  func(c *Canvas, x, y, w int)
	Rows                    int // height, if Custom
}

func (r *Row) height(a *App) int {
	switch {
	case r.Rows > 0:
		return r.Rows
	case r.Header:
		return 2
	case r.Avatar != "" || r.Sub != "" && r.Avatar == "" && r.Icon == "":
		if a.Compact {
			return 2
		}
		return 3
	case r.Sub != "":
		return 2
	}
	return 1
}

type List struct {
	rows []Row
	sel  int
	off  int // rows of the screen that are scrolled away
	last string
}

func (l *List) set(rows []Row) {
	key := l.key()
	if len(l.rows) == 0 && len(rows) > 1 && rows[0].Key == "archived" {
		l.sel = 1 // start with a chat
	}
	l.rows = rows
	for i := range rows { // stay on the same entry when others move
		if key != "" && rows[i].Key == key {
			l.sel = i
			return
		}
	}
	l.sel = max(0, min(l.sel, len(rows)-1))
	l.skip(1)
}
func (l *List) key() string {
	if l.sel >= 0 && l.sel < len(l.rows) {
		return l.rows[l.sel].Key
	}
	return ""
}
func (l *List) skip(dir int) {
	for l.sel >= 0 && l.sel < len(l.rows) && l.rows[l.sel].Do == nil {
		l.sel += dir
	}
	if l.sel < 0 || l.sel >= len(l.rows) {
		l.sel = 0
		for l.sel < len(l.rows)-1 && l.rows[l.sel].Do == nil {
			l.sel++
		}
	}
}
func (l *List) move(by int) {
	if len(l.rows) == 0 {
		return
	}
	old := l.sel
	l.sel = max(0, min(len(l.rows)-1, l.sel+by))
	dir := 1
	if by < 0 {
		dir = -1
	}
	for l.sel >= 0 && l.sel < len(l.rows) && l.rows[l.sel].Do == nil {
		l.sel += dir
	}
	if l.sel < 0 || l.sel >= len(l.rows) {
		l.sel = old
	}
	l.last = "" // show it
}

func (l *List) Draw(a *App, c *Canvas, x, y, w, h int, active bool) {
	total, top := 0, 0
	for i := range l.rows {
		if i == l.sel {
			top = total
		}
		total += l.rows[i].height(a)
	}
	if active && l.sel < len(l.rows) && l.last != l.key() { // only after moving, so that the wheel is free
		l.last = l.key()
		if top < l.off {
			l.off = top
		} else if n := top + l.rows[l.sel].height(a); n > l.off+h {
			l.off = n - h
		}
	}
	l.off = max(0, min(l.off, total-h))
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "list", Wheel: func(by int) { l.off = max(0, min(l.off+by*3, total-h)) }})
	at := -l.off
	for i := range l.rows {
		r := &l.rows[i]
		k := r.height(a)
		if at+k > 0 && at < h {
			o := NewCanvas(w, k)
			for n := range o.Cells {
				o.Cells[n].Style.Fg = a.th.Text
			}
			a.row(o, r, w, k, active && i == l.sel, a.hover == "row"+r.Key && r.Do != nil)
			if r.Do != nil {
				i := i
				o.Hits = append([]Hit{{W: w, H: k, Key: "row" + r.Key, Do: func() { l.sel = i; l.last = r.Key; r.Do() }, Menu: r.Menu}}, o.Hits...)
			}
			from, to := max(0, -at), min(k, h-at)
			c.Paste(o, x, y+max(at, 0), from, to-from)
		}
		at += k
	}
	if total > h && h > 2 { // where we are
		size := max(1, h*h/total)
		pos := l.off * (h - size) / max(1, total-h)
		for j := 0; j < size; j++ {
			c.Text(x+w-1, y+pos+j, "▐", fg(a.th.Edge))
		}
	}
}

func (a *App) row(c *Canvas, r *Row, w, h int, sel, over bool) {
	t := a.th
	body := h
	if h == 3 {
		body = 2
	}
	bg := None
	switch {
	case sel:
		bg = t.Select
	case r.Now:
		bg = t.Raised
	case over:
		bg = t.Over
	}
	if r.Custom != nil {
		if bg != None && r.Key != "face" {
			c.Fill(0, 0, w-1, h, bg)
		}
		r.Custom(c, 1, 0, w-2)
		return
	}
	if r.Header {
		c.Fit(1, 1, w-2, r.Title, fg(t.Low).with(Bold))
		c.Right(w-2, 1, r.Right, fg(t.Low))
		return
	}
	if bg != None {
		c.Fill(1, 0, w-3, body, bg)
		if body == 1 {
			c.Text(0, 0, capL, fg(bg))
			c.Text(w-2, 0, capR, fg(bg))
		} else {
			c.Fill(0, 0, 1, body, bg)
			c.Fill(w-2, 0, 1, body, bg)
		}
	}
	x := 1
	title := fg(t.Text)
	if r.Tint != 0 {
		title.Fg = r.Tint
	}
	if r.Danger {
		title.Fg = t.Red
	}
	if r.Strong {
		title.Attr |= Bold
	}
	if r.Avatar != "" {
		a.avatar(c, x, 0, 4, 2, r.Avatar)
		x += 5
	} else if r.Icon != "" {
		icon := title
		if !r.Danger && r.Tint == 0 {
			icon.Fg = t.Violet
		}
		c.Text(x, 0, r.Icon, icon)
		x += 3
	}
	end := w - 3
	if r.Toggle > 0 {
		knob, color := "󰨙", t.Faint
		if r.Toggle == 2 {
			knob, color = "󰨚", t.Accent
		}
		end = c.Right(end, 0, knob, fg(color)) - 2
	}
	if r.Right != "" {
		st := fg(t.Low)
		if r.Badge != "" {
			st = fg(t.Accent)
		}
		end = c.Right(end, 0, cut(r.Right, max(8, w/2)), st) - 1
	}
	c.Fit(x, 0, end-x, r.Title, title)
	if h == 1 {
		return
	}
	end = w - 3
	if r.Badge != "" {
		c.Pill(end-pillWidth(r.Badge), 1, r.Badge, t.Ink, t.Accent, Bold)
		end -= pillWidth(r.Badge) + 1
	}
	if r.Marks != "" {
		end = c.Right(end, 1, r.Marks, fg(t.Low)) - 1
	}
	sub := fg(t.Soft)
	if r.SubTint != 0 {
		sub.Fg = r.SubTint
	}
	c.Fit(x, 1, end-x, r.Sub, sub)
}

func (l *List) Key(k Key) bool {
	switch k.Name {
	case "up":
		l.move(-1)
	case "down":
		l.move(1)
	case "pgup":
		l.move(-8)
	case "pgdn":
		l.move(8)
	case "home":
		l.sel = 0
		l.skip(1)
		l.last = ""
	case "end":
		l.sel = len(l.rows) - 1
		l.skip(-1)
		l.last = ""
	case "enter":
		if l.sel < len(l.rows) && l.rows[l.sel].Do != nil {
			l.rows[l.sel].Do()
		}
	case "menu", "shift+f10":
		if l.sel < len(l.rows) && l.rows[l.sel].Menu != nil {
			l.rows[l.sel].Menu(-1, -1)
		}
	default:
		return false
	}
	return true
}

// ---- The strip with icons at the left edge ----

type page struct{ id, icon, name string }

var pages = []page{{"chats", "󰭹", "Chats"}, {"status", "󰺕", "Status"}, {"channels", "󰐻", "Channels"}, {"communities", "󰡉", "Communities"}, {"calls", "󰏲", "Calls"}, {"starred", "󰓎", "Starred messages"}, {"settings", "󰒓", "Settings"}}

func (a *App) setPage(id string) {
	a.page, a.focus = id, "list"
	a.list = List{}
	a.query.Set("")
	a.query.focus = false
	a.dirty = true
}

func (a *App) drawRail(c *Canvas) {
	t := a.th
	step := 3
	if a.h < 24 {
		step = 2
	}
	unread, news := 0, 0
	for _, ch := range a.chats {
		if ch.Archived || ch.Muted() || ch.Locked {
			continue
		}
		if ch.Kind == Channel {
			news += min(1, ch.Unread)
		} else if ch.Unread > 0 || ch.Marked {
			unread++
		}
	}
	for i, p := range pages {
		y := 1 + i*step
		if p.id == "settings" {
			y = a.h - 4
		}
		st := fg(t.Low)
		if a.hover == "page"+p.id {
			st = fg(t.Text)
			c.Text(0, y, capL, fg(t.Over))
			c.Fill(1, y, 3, 1, t.Over)
			c.Text(4, y, capR, fg(t.Over))
		}
		if a.page == p.id {
			c.Text(0, y, capL, fg(t.Accent))
			c.Fill(1, y, 3, 1, t.Accent)
			c.Text(4, y, capR, fg(t.Accent))
			st = fg(t.Ink)
		}
		c.Text(2, y, p.icon, st)
		n := map[string]int{"chats": unread, "channels": news, "status": a.newStatuses()}[p.id]
		if n > 0 {
			text := strconv.Itoa(min(n, 99))
			if p.id == "status" {
				text = "•"
			}
			c.Text(3, y-1, text, fg(t.Accent).with(Bold))
		}
		p := p
		c.Hit(Hit{X: 0, Y: y, W: 5, H: 1, Key: "page" + p.id, Tip: p.name, Do: func() { a.setPage(p.id) }})
	}
	a.avatar(c, 1, a.h-2, 4, 2, a.me)
	c.Hit(Hit{X: 1, Y: a.h - 2, W: 4, H: 2, Key: "me", Tip: "You", Do: func() { a.setPage("settings"); a.profile() }})
}

// ---- The column beside it ----

func (a *App) drawSide(c *Canvas, x, w int) {
	t := a.th
	title := ""
	for _, p := range pages {
		if p.id == a.page {
			title = p.name
		}
	}
	c.Text(x+1, 0, title, fg(t.Text).with(Bold))
	bx := x + w - 3
	button := func(icon, tip string, do func(x, y int)) {
		st := fg(t.Low)
		if a.hover == "b"+tip {
			st = fg(t.Accent)
		}
		c.Text(bx, 0, icon, st)
		at := bx
		c.Hit(Hit{X: bx - 1, Y: 0, W: 3, H: 1, Key: "b" + tip, Tip: tip, Do: func() { do(at, 1) }})
		bx -= 3
	}
	switch a.page {
	case "chats":
		button("󰐕", "New chat or group", a.newMenu)
	case "status":
		button("󰐕", "New status", a.newStatusMenu)
	case "channels":
		button("󰐕", "Follow or make a channel", a.channelMenu)
	case "communities":
		button("󰐕", "New community", func(int, int) { a.newGroup(true, "") })
	case "calls":
	}
	y := 1
	// How the connection is doing
	line, color := "", t.Low
	switch {
	case a.state == engine.Offline:
		line, color = "󰤮 Offline. Trying again", t.Yellow
		if a.why != "" {
			line = "󰤮 " + a.why
		}
	case a.state == engine.Connecting || a.state == engine.Starting:
		line = "󰑓 Connecting"
	case a.prog != "":
		line = "󰇚 " + a.prog
		if a.progN > 0 {
			line += " " + strconv.Itoa(int(a.progN)) + "%"
		}
	}
	if line != "" {
		for _, l := range wrap([]Line{{{Text: line, Style: fg(color)}}}, w-3) {
			c.Line(x+1, y, l)
			y++
		}
	}
	if a.page != "settings" && a.page != "status" && a.page != "calls" {
		c.Fill(x+1, y, w-4, 1, t.Over)
		c.Text(x, y, capL, fg(t.Over))
		c.Text(x+w-3, y, capR, fg(t.Over))
		c.Text(x+1, y, "󰍉", fg(t.Low))
		active := a.focus == "list" && a.query.focus && len(a.over) == 0
		c.Hit(Hit{X: x, Y: y, W: w - 2, H: 1, Key: "search", Do: func() { a.focus, a.query.focus = "list", true }})
		a.query.Draw(c, x+3, y, w-8, 1, fg(t.Text), "Search, or press /", fg(t.Faint), active)
		hits := c.Hits
		at := hits[len(hits)-1].At
		hits[len(hits)-1].At = func(px, py int) { a.focus, a.query.focus = "list", true; at(px, py) }
		y++
	}
	if a.page == "chats" && a.query.Empty() {
		y = a.drawFilters(c, x, y, w)
	}
	a.list.set(a.sideRows())
	if len(a.list.rows) == 0 {
		text := map[string]string{"chats": "No chats here", "channels": "You follow no channels", "communities": "You are in no community", "calls": "No calls", "starred": "Star a message with s to find it here"}[a.page]
		if a.prog != "" {
			text = "Your phone is sending your chats"
		}
		for i, l := range wrap([]Line{{{Text: text, Style: fg(t.Low)}}}, w-6) {
			c.Line(x+2, y+2+i, l)
		}
	}
	a.list.Draw(a, c, x, y+1, w-1, a.h-y-1, a.focus == "list" && len(a.over) == 0 && !a.query.focus)
}

type filter struct{ id, name string }

func (a *App) filters() []filter {
	out := []filter{{"all", "All"}, {"unread", "Unread"}, {"groups", "Groups"}}
	for _, l := range a.labels {
		out = append(out, filter{"label" + l.ID, clean(l.Name)})
	}
	for _, c := range a.chats {
		if c.Locked {
			out = append(out, filter{"locked", "Locked"})
			break
		}
	}
	return out
}

func (a *App) drawFilters(c *Canvas, x, y, w int) int {
	t, at := a.th, x
	y++
	if a.filter == "archived" { // a place of its own, not a selection from the list
		st := fg(t.Text).with(Bold)
		if a.hover == "leave" {
			st.Fg = t.Accent
		}
		c.Text(x+1, y, "󰁍  Archived", st)
		c.Hit(Hit{X: x, Y: y, W: w - 2, H: 1, Key: "leave", Tip: "Back to all chats", Do: func() { a.showChats("all") }})
		return y + 1
	}
	for _, f := range a.filters() {
		if at > x && at+pillWidth(f.name) > x+w-2 {
			at, y = x, y+1
		}
		text, bg := t.Soft, t.Over
		if a.hover == "filter"+f.id {
			bg = t.Raised
		}
		if a.filter == f.id {
			text, bg = t.Ink, t.Accent
		}
		end := c.Pill(at, y, f.name, text, bg, 0)
		f := f
		c.Hit(Hit{X: at, Y: y, W: end - at, H: 1, Key: "filter" + f.id, Do: func() { a.showChats(f.id) }, Menu: func(x, y int) {
			if strings.HasPrefix(f.id, "label") {
				a.labelMenu(x, y, f.id[5:])
			}
		}})
		at = end + 1
	}
	return y + 1
}

func (a *App) showChats(filter string) { a.filter, a.list = filter, List{} }

func (a *App) visibleChats() []*Chat {
	var out []*Chat
	words := strings.ToLower(strings.TrimSpace(a.query.String()))
	for _, c := range a.chats {
		if a.page == "channels" != (c.Kind == Channel) || c.Kind == Community {
			continue
		}
		if c.Empty() && c.JID != a.open {
			continue
		}
		if words != "" {
			if strings.Contains(strings.ToLower(c.Name), words) || strings.Contains(digits(c.JID), words) {
				out = append(out, c)
			}
			continue
		}
		if a.page == "channels" {
			out = append(out, c)
			continue
		}
		ok := !c.Archived && !c.Locked
		switch a.filter {
		case "all":
		case "unread":
			ok = ok && (c.Unread > 0 || c.Marked || c.JID == a.open)
		case "groups":
			ok = ok && c.Kind == Group
		case "archived":
			ok = c.Archived && !c.Locked
		case "locked":
			ok = c.Locked
		default:
			ok = false
			for _, l := range c.Labels {
				ok = ok || "label"+l == a.filter
			}
		}
		if ok {
			out = append(out, c)
		}
	}
	return out
}

func (a *App) sideRows() []Row {
	switch a.page {
	case "status":
		return a.statusRows()
	case "calls":
		return a.callRows()
	case "settings":
		return a.settingRows()
	case "communities":
		return a.communityRows()
	case "starred":
		var out []Row
		for _, m := range a.st.Search(a.query.String(), "", "starred", 200) {
			out = append(out, a.foundRow(m))
		}
		return out
	}
	var out, archive []Row
	q := strings.TrimSpace(a.query.String())
	for _, c := range a.visibleChats() {
		if q != "" && c.Archived && !c.Locked {
			archive = append(archive, a.chatRow(c))
		} else {
			out = append(out, a.chatRow(c))
		}
	}
	if q == "" && a.page == "chats" && a.filter == "all" {
		if r := a.archiveRow(); r.Key != "" {
			out = append([]Row{r}, out...)
		}
	}
	if q != "" && a.page == "chats" {
		if len(out) > 0 {
			out = append([]Row{{Header: true, Title: "Chats"}}, out...)
		}
		if len(archive) > 0 {
			out = append(append(out, Row{Header: true, Title: "Archived"}), archive...)
		}
		var people []Row
		for _, p := range a.contacts() {
			if c := a.byJID[p.JID]; (c == nil || c.Empty()) && strings.Contains(strings.ToLower(p.Name()), strings.ToLower(q)) && len(people) < 8 {
				j := p.JID
				people = append(people, Row{Key: j, Avatar: j, Title: a.name(j), Sub: clean(p.About), Do: func() { a.openChat(j) }})
			}
		}
		if len(people) > 0 {
			out = append(append(out, Row{Header: true, Title: "People"}), people...)
		}
		if n := digits(q); len(n) >= 7 && len(n) >= len(q)-4 {
			out = append(out, Row{Key: "number", Icon: "󰏲", Title: "Write to +" + n, Do: func() { a.startChat("+" + n) }})
		}
		if found := a.st.Search(q, "", "", 60); len(found) > 0 {
			out = append(out, Row{Header: true, Title: "Messages"})
			for _, m := range found {
				out = append(out, a.foundRow(m))
			}
		}
	}
	return out
}

// archiveRow stands above the chats and leads to the archived ones.
func (a *App) archiveRow() Row {
	all, news := 0, 0
	for _, c := range a.chats {
		if c.Archived && !c.Locked && c.Kind != Channel && c.Kind != Community && !c.Empty() {
			all++
			if c.Unread > 0 || c.Marked {
				news++
			}
		}
	}
	if all == 0 {
		return Row{}
	}
	r := Row{Key: "archived", Icon: "󰀼", Title: "Archived", Right: strconv.Itoa(all), Do: func() { a.showChats("archived") }}
	if news > 0 {
		r.Right = strconv.Itoa(news) + " new · " + r.Right
	}
	return r
}

func (a *App) foundRow(m *Msg) Row {
	who := a.name(m.Chat)
	if KindOf(m.Chat) == Group {
		who = a.short(m.Sender) + " in " + who
	}
	return Row{Key: "m" + m.Chat + m.ID, Avatar: m.Chat, Title: who, Sub: a.plain(m), Right: a.when(m.At), Do: func() { a.query.focus = false; a.jump(m.Chat, m.ID) }}
}

// plain is one line about a message, with names instead of numbers.
func (a *App) plain(m *Msg) string {
	s := clean(m.Summary())
	for _, j := range m.Mentions {
		u, _, _ := strings.Cut(j, "@")
		s = strings.ReplaceAll(s, "@"+u, "@"+a.short(j))
	}
	return strings.NewReplacer("*", "", "```", "", "`", "").Replace(s)
}

func (a *App) typingIn(chat string) string {
	all := a.typing[chat]
	if len(all) == 0 {
		return ""
	}
	what := a.doing[chat]
	if KindOf(chat) != Group {
		if what == "recording" {
			return "recording…"
		}
		return "typing…"
	}
	var names []string
	for j := range all {
		names = append(names, a.short(j))
	}
	if len(names) > 2 {
		return strconv.Itoa(len(names)) + " people are typing…"
	}
	if len(names) == 2 {
		return names[0] + " and " + names[1] + " are typing…"
	}
	return names[0] + " is " + what + "…"
}

var ticks = map[int]string{Failed: "󰀦", Waiting: "󰥔", Sent: "󰄬", Delivered: "󰄭", Read: "󰄭", Played: "󰄭"}

func (a *App) chatRow(ch *Chat) Row {
	t := a.th
	r := Row{Key: ch.JID, Avatar: ch.JID, Title: clean(ch.Name), Right: a.when(ch.At), Now: ch.JID == a.open, Strong: ch.Unread > 0 || ch.Marked}
	r.Sub = strings.NewReplacer("*", "", "```", "", "`", "").Replace(clean(ch.Preview))
	if ch.PreviewBy != "" {
		r.Sub = clean(ch.PreviewBy) + ": " + r.Sub
	}
	if ch.LastMine && ch.LastID != "" && ch.Kind != Channel {
		r.Sub = ticks[ch.LastState] + " " + r.Sub
	}
	if s := a.typingIn(ch.JID); s != "" {
		r.Sub, r.SubTint = s, t.Accent
	} else if ch.Draft != "" && ch.JID != a.open {
		r.Sub, r.SubTint = "Draft: "+clean(ch.Draft), t.Yellow
	}
	if ch.Unread > 0 {
		r.Badge = strconv.Itoa(min(ch.Unread, 999))
		if ch.Mentioned {
			r.Badge = "@ " + r.Badge
		}
	} else if ch.Marked {
		r.Badge = "•"
	}
	if ch.Muted() {
		r.Marks += "󰝟 "
	}
	if ch.Pinned > 0 {
		r.Marks += "󰐃 "
	}
	if ch.Timer > 0 {
		r.Marks += "󰔟 "
	}
	r.Marks = strings.TrimSpace(r.Marks)
	r.Do = func() { a.query.focus = false; a.openChat(ch.JID) }
	r.Menu = func(x, y int) { a.chatMenu(x, y, ch.JID) }
	return r
}

func (a *App) listKey(k Key) {
	if a.query.focus {
		switch k.Name {
		case "esc":
			a.query.Set("")
			a.query.focus = false
			return
		case "enter", "down":
			a.query.focus = false
			if a.list.last = ""; k.Name == "enter" {
				a.list.Key(k)
			}
			return
		}
		if a.query.Key(k) {
			a.list.sel, a.list.off = 0, 0
			return
		}
	}
	if a.list.Key(k) {
		return
	}
	row := a.list.key()
	switch k.Name {
	case "esc":
		if a.page != "chats" {
			a.setPage("chats")
		} else if a.filter != "all" {
			a.showChats("all")
		} else if a.open != "" {
			a.focus = "text"
		}
	case "tab", "right":
		if a.open != "" {
			a.focus = "text"
		}
	case "left":
		a.focus = "list"
	default:
		c := a.byJID[row]
		switch k.Text {
		case "/":
			a.query.focus = a.page != "settings" && a.page != "status" && a.page != "calls"
		case "?":
			a.help()
		case "q":
			a.quit = true
		case "m":
			if c != nil {
				a.chatMenu(-1, -1, row)
			}
		case "p":
			if c != nil {
				a.do(engine.Req{Do: "pin", Chat: row, On: c.Pinned == 0}, "")
			}
		case "u":
			if c != nil {
				a.toggleRead(c)
			}
		case "a":
			if c != nil {
				a.do(engine.Req{Do: "archive", Chat: row, On: !c.Archived}, "")
			}
		case "n":
			a.newMenu(-1, -1)
		}
	}
}

func (a *App) toggleRead(c *Chat) {
	if c.Unread > 0 || c.Marked {
		a.do(engine.Req{Do: "read", Chat: c.JID}, "")
	} else {
		a.do(engine.Req{Do: "unread", Chat: c.JID}, "")
	}
}
