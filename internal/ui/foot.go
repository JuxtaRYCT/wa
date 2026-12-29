package ui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
)

// hinter shows names after @ and emoji after : while you type.
type hinter struct {
	rows []hintRow
	sel  int
	n    int // how many characters are replaced
}
type hintRow struct{ show, put, jid string }

// drawFoot draws where you write, and returns its height.
func (a *App) drawFoot(c *Canvas, x, w int, ch *Chat) int {
	t := a.th
	bottom := a.h
	if ch.ReadOnly || ch.Left {
		text := "Only admins can write here"
		if ch.Left {
			text = "You are not in this group any more"
		}
		if ch.Kind == Channel {
			text = "󰋼 Only the owner writes here. React with e"
		}
		c.Text(x+(w-Width(text))/2, bottom-1, cut(text, w), fg(t.Low))
		return 2
	}
	if p := a.people[a.open]; p.Blocked {
		text := "You blocked this contact. Press ctrl+d to unblock"
		c.Text(x+(w-Width(text))/2, bottom-1, cut(text, w), fg(t.Low))
		return 2
	}
	if a.rec != nil {
		return a.drawRecorder(c, x, w)
	}
	if len(a.picked) > 0 {
		text := itoa(len(a.picked)) + " selected   f forward   s star   c copy   d delete   esc none"
		c.Fill(x, bottom-1, w, 1, t.Over)
		c.Fit(x+2, bottom-1, w-4, text, fg(t.Text))
		return 2
	}
	rows := max(1, min(a.text.Height(w-20), 8))
	h := rows + 2
	y := bottom - h
	line := t.Edge
	if a.focus == "text" {
		line = t.Violet
	}
	c.Box(x+1, y, w-3, h, line, None)
	hit := func(px, py, pw int, key, tip string, do func()) {
		c.Hit(Hit{X: px, Y: py, W: pw, H: 1, Key: key, Tip: tip, Do: do})
	}
	icon := func(px int, icon, tip string, color Color, do func()) {
		st := fg(color)
		if a.hover == "foot"+tip {
			st = fg(t.Accent)
		}
		c.Text(px, y+h-2, icon, st)
		hit(px-1, y+h-2, 3, "foot"+tip, tip, do)
	}
	icon(x+3, "󰁦", "Attach  ctrl+o", t.Low, func() { a.attachMenu(x+2, y-1) })
	hint := "Message"
	if a.editing != nil {
		hint = "Edit the message"
	} else if len(a.files) > 0 {
		hint = "Add a caption"
	}
	if a.focus == "chat" && a.sel != "" {
		hint = "r answer  e react  f forward  s star  m more  esc back"
	}
	a.text.Draw(c, x+6, y+1, w-20, rows, fg(t.Text), hint, fg(t.Faint), a.focus == "text")
	at := c.Hits[len(c.Hits)-1].At
	c.Hits[len(c.Hits)-1].At = func(px, py int) { a.focus, a.sel = "text", ""; at(px, py) }
	icon(x+w-12, "󰇵", "Emoji  ctrl+e", t.Low, func() { a.emoji(func(e string) { a.text.Insert(e) }) })
	icon(x+w-9, "󰞅", "Stickers  ctrl+s", t.Low, a.stickerPicker)
	if a.text.Empty() && len(a.files) == 0 && a.editing == nil {
		icon(x+w-6, "󰍬", "Voice message  ctrl+r", t.Low, a.startRecording)
	} else {
		icon(x+w-6, "󰒊", "Send  enter", t.Accent, a.sendText)
	}
	top := y
	bar := func(icon, title, text string, color Color, close func()) {
		top--
		c.Fill(x+2, top, w-5, 1, t.Over)
		c.Text(x+2, top, "▎"+icon, fg(color))
		n := c.Text(x+6, top, title+"  ", fg(color).with(Bold))
		c.Fit(n, top, x+w-6-n, text, fg(t.Soft))
		c.Text(x+w-5, top, "󰅖", fg(t.Low))
		hit(x+w-6, top, 3, "close"+title, "", close)
	}
	for i := len(a.files) - 1; i >= 0; i-- {
		i := i
		name := filepath.Base(a.files[i])
		size := ""
		if f, err := os.Stat(a.files[i]); err == nil {
			size = Size(f.Size())
		}
		how := a.fileHow["kind"]
		if how != "" {
			size += "  as " + map[string]string{"file": "file", "sticker": "sticker", "note": "video message", "gif": "GIF", "voice": "voice message"}[how]
		}
		if a.fileHow["hd"] == "yes" {
			size += "  HD"
		}
		if a.fileHow["once"] == "yes" {
			size += "  view once"
		}
		bar(fileIcon(name), clean(name), size, t.Blue, func() { a.files = append(a.files[:i:i], a.files[i+1:]...) })
		if i == 0 {
			c.Pill(x+w-22, top, "󰒓 How", t.Text, t.Raised, 0)
			hit(x+w-22, top, 8, "how", "How to send it", func() { a.howMenu(x+w-30, top) })
		}
	}
	if m := a.reply; m != nil {
		bar("󰑚", a.short(m.Sender), a.plain(m), t.person(m.Sender), func() { a.reply = nil })
	}
	if a.editing != nil {
		bar("󰏫", "Editing", a.plain(a.editing), t.Yellow, a.stopEdit)
	}
	if h := a.hint; h != nil && a.focus == "text" {
		n := min(len(h.rows), 8)
		wide := 24
		for _, r := range h.rows[:n] {
			wide = max(wide, Width(r.show)+8)
		}
		c.Box(x+5, top-n-2, wide, n+2, t.Edge, t.Over)
		for i, r := range h.rows[:n] {
			yy := top - n - 1 + i
			if i == h.sel {
				c.Fill(x+6, yy, wide-2, 1, t.Select)
			}
			c.Fit(x+7, yy, wide-4, r.show, fg(t.Text))
			i := i
			c.Hit(Hit{X: x + 6, Y: yy, W: wide - 2, H: 1, Key: "hint" + r.show, Do: func() { h.sel = i; a.takeHint() }})
		}
	}
	return bottom - top
}

func (a *App) stopEdit() {
	a.editing = nil
	draft := ""
	if c := a.byJID[a.open]; c != nil {
		draft = c.Draft
	}
	a.text.Set(draft)
}

func (a *App) textKey(k Key) {
	if h := a.hint; h != nil {
		n := min(len(h.rows), 8)
		switch k.Name {
		case "up":
			h.sel = (h.sel + n - 1) % n
			return
		case "down":
			h.sel = (h.sel + 1) % n
			return
		case "tab", "enter":
			a.takeHint()
			return
		case "esc":
			a.hint = nil
			return
		}
	}
	switch k.Name {
	case "enter":
		a.sendText()
		return
	case "alt+enter", "shift+enter", "ctrl+enter":
		a.text.Insert("\n")
		return
	case "esc":
		switch {
		case a.editing != nil:
			a.stopEdit()
		case a.reply != nil:
			a.reply = nil
		case len(a.files) > 0:
			a.files, a.fileHow = nil, map[string]string{}
		case a.info != nil && a.w < 130:
			a.info = nil
		default:
			a.focus = "list"
			a.list.last = ""
		}
		return
	case "ctrl+e":
		a.emoji(func(e string) { a.text.Insert(e) })
		return
	case "ctrl+s":
		a.stickerPicker()
		return
	case "ctrl+o":
		a.attachMenu(-1, -1)
		return
	case "ctrl+r":
		a.startRecording()
		return
	case "ctrl+v":
		a.pastePicture()
		return
	case "pgup", "pgdn":
		a.chatKey(k)
		return
	case "tab":
		a.moveSel(-1)
		if a.sel != "" {
			a.focus = "chat"
		}
		return
	}
	if k.Name == "up" && a.text.cur == 0 || k.Name == "up" && a.text.Empty() {
		a.focus, a.sel = "chat", ""
		a.moveSel(-1)
		return
	}
	if a.text.Key(k) {
		if k.Text != "" || strings.Contains(k.Name, "backspace") {
			a.isTyping()
		}
		a.findHints()
	}
}

func (a *App) findHints() {
	a.hint = nil
	before := a.text.Before()
	at := strings.LastIndexAny(before, " \n") + 1
	word := before[at:]
	if len(word) < 2 {
		return
	}
	n := len(split(word))
	switch word[0] {
	case '@':
		g := a.st.Group(a.open)
		if g == nil {
			return
		}
		var rows []hintRow
		q := strings.ToLower(word[1:])
		for _, m := range g.Members {
			name := strings.TrimPrefix(a.name(m.JID), "~")
			if m.JID == a.me {
				continue
			}
			low := strings.ToLower(name)
			if strings.HasPrefix(low, q) || strings.Contains(low, " "+q) {
				rows = append(rows, hintRow{show: name, put: "@" + name + " ", jid: m.JID})
			}
		}
		if len(rows) > 0 {
			sort.Slice(rows, func(i, j int) bool { return rows[i].show < rows[j].show })
			a.hint = &hinter{rows: rows, n: n}
		}
	case ':':
		if len(word) < 3 {
			return
		}
		var rows []hintRow
		for _, e := range findEmoji(strings.TrimSuffix(word[1:], ":"), 8) {
			rows = append(rows, hintRow{show: e.char + "  " + e.name, put: e.char})
		}
		if len(rows) > 0 {
			a.hint = &hinter{rows: rows, n: n}
		}
	}
}

func (a *App) takeHint() {
	r := a.hint.rows[a.hint.sel]
	a.text.Replace(a.hint.n, r.put)
	a.hint = nil
}

// mentionsIn turns @Name into the number that WhatsApp wants, and lists who is meant.
func (a *App) mentionsIn(s string) (string, []string) {
	g := a.st.Group(a.open)
	if g == nil || !strings.Contains(s, "@") {
		return s, nil
	}
	type who struct{ name, jid string }
	var all []who
	for _, m := range g.Members {
		if m.JID != a.me {
			all = append(all, who{strings.TrimPrefix(a.name(m.JID), "~"), m.JID})
		}
	}
	sort.Slice(all, func(i, j int) bool { return len(all[i].name) > len(all[j].name) }) // longer names first
	var out []string
	for _, p := range all {
		at := 0
		for {
			i := strings.Index(s[at:], "@"+p.name)
			if i < 0 {
				break
			}
			i += at
			end := i + 1 + len(p.name)
			if r, _ := utf8.DecodeRuneInString(s[end:]); end < len(s) && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
				at = end
				continue
			}
			u, _, _ := strings.Cut(p.jid, "@")
			s = s[:i] + "@" + u + s[end:]
			at = i + 1 + len(u)
			if len(out) == 0 || out[len(out)-1] != p.jid {
				out = append(out, p.jid)
			}
		}
	}
	return s, out
}

func (a *App) sendText() {
	text := strings.TrimSpace(a.text.String())
	chat := a.open
	if chat == "" {
		return
	}
	words, people := a.mentionsIn(text)
	if m := a.editing; m != nil {
		if words != "" && words != m.Text {
			a.do(engine.Req{Do: "edit", Chat: m.Chat, ID: m.ID, Text: words, People: people}, "")
		}
		a.stopEdit()
		return
	}
	q := engine.Req{Do: "text", Chat: chat, Text: words, People: people}
	if a.reply != nil {
		q.Quote = a.reply.ID
		if a.reply.Chat != chat {
			q.From = a.reply.Chat
		}
	}
	if len(a.files) > 0 {
		for i, f := range a.files {
			one := q
			one.Do, one.Path, one.Options = "file", f, map[string]string{}
			for k, v := range a.fileHow {
				one.Options[k] = v
			}
			if i > 0 {
				one.Text, one.People = "", nil
			}
			name := filepath.Base(f)
			a.toast("󰕒", "Sending "+name, "", nil)
			a.ask(one, func(_ engine.Res, err error) {
				if err != nil {
					a.problem(err)
				}
			})
		}
		a.files, a.fileHow = nil, map[string]string{}
	} else if text == "" {
		return
	} else {
		a.ask(q, func(_ engine.Res, err error) {
			if err != nil {
				a.problem(err)
			}
		})
	}
	a.text.Set("")
	a.reply, a.hint, a.unreadAt, a.scroll = nil, nil, "", 0
	a.typedAt = time.Time{}
	a.keepDraft()
}

// ---- Attaching ----

func (a *App) attach(paths ...string) {
	if c := a.byJID[a.open]; a.open == "" || c != nil && (c.ReadOnly || c.Left) {
		return
	}
	a.files = append(a.files, paths...)
	a.focus = "text"
}

func (a *App) attachMenu(x, y int) {
	send := func(how string) func() {
		return func() {
			a.pickFiles("Choose files", how != "sticker", func(all []string) {
				if a.fileHow = map[string]string{}; how != "" {
					a.fileHow["kind"] = how
				}
				a.attach(all...)
			})
		}
	}
	group := KindOf(a.open) == Group
	items := []Item{
		{Icon: "󰋩", Name: "Photos, videos, music", Key: "p", Do: send("")},
		{Icon: "󰈔", Name: "File, unchanged", Key: "f", Do: send("file")},
		{Icon: "󰅌", Name: "Picture from the clipboard", Key: "v", Do: a.pastePicture},
		{Icon: "󰞅", Name: "Picture as sticker", Key: "s", Do: send("sticker")},
		{Icon: "󰀄", Name: "Contact", Key: "c", Do: func() {
			a.pickPeople("Send contacts", "Send", true, nil, func(all []string) { a.do(engine.Req{Do: "contact", Chat: a.open, People: all}, "") })
		}},
		{Icon: "󰍎", Name: "Location", Key: "l", Do: a.placeForm},
		{Icon: "󰐟", Name: "Poll", Key: "o", Do: a.pollForm},
	}
	if group {
		items = append(items, Item{Icon: "󰃭", Name: "Event", Key: "e", Do: a.eventForm})
	}
	if y > 0 {
		y -= len(items) + 1
	}
	a.menu(x, y, "", items)
}

func (a *App) howMenu(x, y int) {
	set := func(k, v string) func() {
		return func() {
			if a.fileHow[k] == v {
				delete(a.fileHow, k)
			} else {
				a.fileHow[k] = v
			}
		}
	}
	on := func(k, v string) bool { return a.fileHow[k] == v }
	a.menu(x, y-8, "", []Item{
		{Icon: "󰟏", Name: "HD", On: on("hd", "yes"), Do: set("hd", "yes")},
		{Icon: "󰈈", Name: "View once", On: on("once", "yes"), Do: set("once", "yes")},
		{Icon: "󰈔", Name: "As a file, unchanged", On: on("kind", "file"), Do: set("kind", "file")},
		{Icon: "󰵸", Name: "Video as GIF", On: on("kind", "gif"), Do: set("kind", "gif")},
		{Icon: "󰄀", Name: "Video as round video message", On: on("kind", "note"), Do: set("kind", "note")},
		{Icon: "󰍬", Name: "Sound as voice message", On: on("kind", "voice"), Do: set("kind", "voice")},
	})
}

func (a *App) placeForm() {
	chat := a.open
	a.show(&Form{Title: "Send a location", Yes: "Send", Fields: []*Field{{Name: "Place", Hint: "48.3904, -4.4861 or a Google Maps link"}, {Name: "Name"}, {Name: "Address"}}, Do: func(f *Form) string {
		lat, lon, ok := coordinates(f.get("Place"))
		if !ok {
			return "Latitude and longitude look like 48.39, -4.49"
		}
		a.do(engine.Req{Do: "place", Chat: chat, Text: f.get("Name"), Options: map[string]string{"lat": lat, "lon": lon, "address": f.get("Address")}}, "")
		return ""
	}})
}

func (a *App) pollForm() {
	chat := a.open
	f := &Form{Title: "New poll", Yes: "Send", Fields: []*Field{{Name: "Question"}, {Name: "Answer 1"}, {Name: "Answer 2"}, {Name: "Several answers allowed", Kind: "yes"}}}
	f.Grow = func(f *Form) { // there is always one free line, up to twelve
		n := len(f.Fields) - 2
		if last := f.Fields[n]; n < 12 && !last.edit.Empty() {
			more := &Field{Name: "Answer " + itoa(n+1)}
			f.Fields = append(f.Fields[:n+1:n+1], more, f.Fields[n+1])
		}
	}
	f.Do = func(f *Form) string {
		var answers []string
		seen := map[string]bool{}
		for _, x := range f.Fields[1 : len(f.Fields)-1] {
			if s := f.get(x.Name); s != "" {
				if seen[s] {
					return "Two answers are the same"
				}
				seen[s] = true
				answers = append(answers, s)
			}
		}
		if f.get("Question") == "" || len(answers) < 2 {
			return "A poll needs a question and at least two answers"
		}
		a.do(engine.Req{Do: "poll", Chat: chat, Text: f.get("Question"), IDs: answers, On: f.is("Several answers allowed")}, "")
		return ""
	}
	a.show(f)
}

func (a *App) eventForm() {
	chat := a.open
	next := a.Now().Add(24 * time.Hour).Truncate(time.Hour)
	a.show(&Form{Title: "New event", Yes: "Send", Fields: []*Field{{Name: "Name"}, {Name: "Day", Value: next.Format("2006-01-02")}, {Name: "Time", Value: next.Format("15:04")}, {Name: "Until", Hint: "optional, like 18:30"}, {Name: "Place"}, {Name: "Link"}, {Name: "Description", Kind: "long"}, {Name: "Guests may bring others", Kind: "yes"}}, Do: func(f *Form) string {
		from, err := time.ParseInLocation("2006-01-02 15:04", f.get("Day")+" "+f.get("Time"), time.Local)
		if f.get("Name") == "" {
			return "The event needs a name"
		}
		if err != nil {
			return "Write the day like 2027-01-31 and the time like 18:30"
		}
		o := map[string]string{"from": itoa(int(from.Unix())), "place": f.get("Place"), "link": f.get("Link"), "about": f.get("Description")}
		if u := f.get("Until"); u != "" {
			to, err := time.ParseInLocation("2006-01-02 15:04", f.get("Day")+" "+u, time.Local)
			if err != nil {
				return "Write the time like 18:30"
			}
			if to.Before(from) {
				to = to.Add(24 * time.Hour)
			}
			o["to"] = itoa(int(to.Unix()))
		}
		a.do(engine.Req{Do: "event", Chat: chat, Text: f.get("Name"), On: f.is("Guests may bring others"), Options: o}, "")
		return ""
	}})
}
