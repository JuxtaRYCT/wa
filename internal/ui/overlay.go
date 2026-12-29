package ui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	. "github.com/JuxtaRYCT/wa/internal/model"
)

// Overlay is something on top of the rest: a menu, a question, a form.
type Overlay interface {
	Draw(a *App, c *Canvas)
	Key(a *App, k Key) bool
}

// ---- Menu ----

type Item struct {
	Icon, Name, Key string
	Danger, Line    bool // Line starts a new part
	On              bool // has a check mark
	Do              func()
}

type Menu struct {
	Title string
	Items []Item
	X, Y  int // where it was asked for, or -1 for the middle
	Head  func(c *Canvas, x, y, w int)
	HeadH int
	sel   int
	off   int
}

func (m *Menu) Draw(a *App, c *Canvas) {
	t, w := a.th, Width(m.Title)+4
	h := len(m.Items) + 2 + m.HeadH
	for _, i := range m.Items {
		w = max(w, Width(i.Name)+Width(i.Key)+10)
	}
	if m.HeadH > 0 {
		w = max(w, 30)
	}
	w, h = min(w, c.W), min(h, c.H)
	x, y := (c.W-w)/2, max(0, (c.H-h)/2)
	if m.X >= 0 {
		x, y = max(0, min(m.X, c.W-w)), max(0, min(m.Y, c.H-h))
	}
	c.Box(x, y, w, h, t.Edge, t.Over)
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "menu", Do: func() {}, Wheel: func(by int) { m.off += by }})
	if m.Title != "" {
		c.Fit(x+2, y, w-4, " "+m.Title+" ", fg(t.Soft))
	}
	if m.HeadH > 0 {
		m.Head(c, x+2, y+1, w-4)
	}
	room := h - 2 - m.HeadH
	if m.sel < m.off {
		m.off = m.sel
	} else if m.sel >= m.off+room {
		m.off = m.sel - room + 1
	}
	m.off = max(0, min(m.off, len(m.Items)-room))
	for n := m.off; n < min(len(m.Items), m.off+room); n++ {
		i, row := m.Items[n], y+1+m.HeadH+n-m.off
		if a.hover == "item"+i.Name && a.my == row {
			m.sel = n
		}
		st, icon := fg(t.Text), fg(t.Violet)
		if i.Danger {
			st, icon = fg(t.Red), fg(t.Red)
		}
		if n == m.sel {
			c.Fill(x+1, row, w-2, 1, t.Select)
		}
		c.Text(x+2, row, i.Icon, icon)
		c.Fit(x+5, row, w-8-Width(i.Key), clean(i.Name), st)
		if i.On {
			c.Right(x+w-2, row, "󰄬", fg(t.Accent))
		} else {
			c.Right(x+w-2, row, i.Key, fg(t.Faint))
		}
		if i.Line && n > m.off {
			for k := x + 1; k < x+w-1; k++ {
				if cell := c.at(k, row); cell.Text == " " || cell.Text == "" {
					cell.Style.Attr &^= Underline
				}
			}
		}
		c.Hit(Hit{X: x + 1, Y: row, W: w - 2, H: 1, Key: "item" + i.Name, Do: func() { a.back(); i.Do() }})
	}
}

func (m *Menu) Key(a *App, k Key) bool {
	switch k.Name {
	case "up":
		m.sel = (m.sel + len(m.Items) - 1) % len(m.Items)
	case "down", "tab":
		m.sel = (m.sel + 1) % len(m.Items)
	case "home":
		m.sel = 0
	case "end":
		m.sel = len(m.Items) - 1
	case "enter":
		do := m.Items[m.sel].Do
		a.back()
		do()
	case "esc":
		a.back()
	default:
		for _, i := range m.Items {
			if i.Key != "" && (i.Key == k.Text || i.Key == k.Name) {
				a.back()
				i.Do()
				return true
			}
		}
		return false
	}
	return true
}

func (a *App) menu(x, y int, title string, items []Item) {
	a.show(&Menu{Title: title, Items: items, X: x, Y: y})
}

// ---- Question ----

type Ask struct {
	Title, Text, Yes string
	Danger           bool
	Do               func()
	Other            string
	OtherDo          func()
	sel              int
}

func (q *Ask) Draw(a *App, c *Canvas) {
	t, w := a.th, min(60, c.W-2)
	lines := wrap(a.format(q.Text, fg(t.Soft), nil), w-6)
	h := len(lines) + 6
	x, y := (c.W-w)/2, max(0, (c.H-h)/2)
	line := t.Violet
	if q.Danger {
		line = t.Red
	}
	c.Box(x, y, w, h, line, t.Over)
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "ask", Do: func() {}})
	c.Fit(x+3, y+1, w-6, q.Title, fg(t.Text).with(Bold))
	for i, l := range lines {
		c.Line(x+3, y+3+i, l)
	}
	at := x + 3
	for i, b := range q.buttons(a) {
		text, bg := t.Text, t.Raised
		if a.hover == "answer"+b.Name {
			q.sel = i
		}
		if i == q.sel {
			if text, bg = t.Ink, t.Accent; b.Danger {
				bg = t.Red
			}
		}
		end := c.Pill(at, y+h-2, b.Name, text, bg, Bold)
		c.Hit(Hit{X: at, Y: y + h - 2, W: end - at, H: 1, Key: "answer" + b.Name, Do: b.Do})
		at = end + 1
	}
}
func (q *Ask) buttons(a *App) []Item {
	out := []Item{{Name: q.Yes, Danger: q.Danger, Do: func() { a.back(); q.Do() }}}
	if q.Other != "" {
		out = append(out, Item{Name: q.Other, Danger: q.Danger, Do: func() { a.back(); q.OtherDo() }})
	}
	return append(out, Item{Name: "Cancel", Do: a.back})
}
func (q *Ask) Key(a *App, k Key) bool {
	all := q.buttons(a)
	switch k.Name {
	case "left", "up", "backtab":
		q.sel = (q.sel + len(all) - 1) % len(all)
	case "right", "down", "tab":
		q.sel = (q.sel + 1) % len(all)
	case "enter":
		all[q.sel].Do()
	default:
		return false
	}
	return true
}

// ---- Form ----

type Field struct {
	Name, Hint string
	Value      string
	Kind       string   // text, long, yes, choice, file, date
	Choices    []string // for choice
	edit       *Editor
	on         bool
	at         int
}

type Form struct {
	Title  string
	Fields []*Field
	Yes    string
	Do     func(f *Form) string // returns what is wrong, or nothing
	Grow   func(f *Form)        // may add fields while you type
	sel    int
	wrong  string
	ready  bool
}

func (f *Form) get(name string) string {
	for _, x := range f.Fields {
		if x.Name == name && x.edit != nil {
			return strings.TrimSpace(x.edit.String())
		} else if x.Name == name && x.Kind == "choice" {
			return x.Choices[x.at]
		}
	}
	return ""
}
func (f *Form) is(name string) bool {
	for _, x := range f.Fields {
		if x.Name == name {
			return x.on
		}
	}
	return false
}

func (f *Form) start() {
	for _, x := range f.Fields {
		switch x.Kind {
		case "yes":
			x.on = x.on || x.Value == "yes"
		case "choice":
		default:
			if x.edit == nil {
				x.edit = NewEditor()
				x.edit.One = x.Kind != "long"
				x.edit.Set(x.Value)
			}
		}
	}
}

func (f *Form) Draw(a *App, c *Canvas) {
	f.start()
	t, w := a.th, min(66, c.W-2)
	h := 5
	size := func(x *Field) int {
		switch x.Kind {
		case "yes":
			return 1
		case "long":
			return 1 + max(3, min(6, x.edit.Height(w-8)))
		}
		return 2
	}
	for _, x := range f.Fields {
		h += size(x)
	}
	if f.wrong != "" {
		h++
	}
	h = min(h, c.H)
	x, y := (c.W-w)/2, max(0, (c.H-h)/2)
	c.Box(x, y, w, h, t.Violet, t.Over)
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "form", Do: func() {}})
	c.Fit(x+3, y+1, w-6, f.Title, fg(t.Text).with(Bold))
	row := y + 3
	for i, fd := range f.Fields {
		if row >= y+h-2 {
			break
		}
		label := fg(t.Low)
		if i == f.sel {
			label = fg(t.Accent)
		}
		i, fd := i, fd
		switch fd.Kind {
		case "yes":
			knob, color := "󰨙", t.Faint
			if fd.on {
				knob, color = "󰨚", t.Accent
			}
			c.Text(x+3, row, knob, fg(color))
			c.Fit(x+6, row, w-9, fd.Name, fg(t.Text))
			if i == f.sel {
				c.Tint(x+2, row, w-4, 1, t.Select)
			}
			c.Hit(Hit{X: x + 2, Y: row, W: w - 4, H: 1, Key: "field" + fd.Name, Do: func() { f.sel = i; fd.on = !fd.on }})
		case "choice":
			c.Text(x+3, row, fd.Name, label)
			at := x + 3
			for n, o := range fd.Choices {
				text, bg := t.Soft, t.Raised
				if n == fd.at {
					text, bg = t.Ink, t.Accent
				}
				end := c.Pill(at, row+1, o, text, bg, 0)
				n := n
				c.Hit(Hit{X: at, Y: row + 1, W: end - at, H: 1, Key: "choice" + o, Do: func() { f.sel, fd.at = i, n }})
				at = end + 1
			}
		default:
			k := size(fd) - 1
			c.Text(x+3, row, fd.Name, label)
			c.Fill(x+3, row+1, w-6, k, t.Raised)
			hint := fd.Hint
			if fd.Kind == "file" && hint == "" {
				hint = "Path, or press ctrl+o"
			}
			fd.edit.Draw(c, x+4, row+1, w-8, k, fg(t.Text), hint, fg(t.Faint), i == f.sel)
			hit := &c.Hits[len(c.Hits)-1]
			at := hit.At
			hit.At = func(px, py int) { f.sel = i; at(px, py) }
		}
		row += size(fd)
	}
	if f.wrong != "" {
		c.Fit(x+3, y+h-3, w-6, "󰀦 "+f.wrong, fg(t.Red))
	}
	text, bg := t.Text, t.Raised
	if f.sel == len(f.Fields) {
		text, bg = t.Ink, t.Accent
	}
	end := c.Pill(x+3, y+h-2, f.Yes, text, bg, Bold)
	c.Hit(Hit{X: x + 3, Y: y + h - 2, W: end - x - 3, H: 1, Key: "formyes", Do: func() { f.submit(a) }})
	c.Text(end+2, y+h-2, "tab next  ·  ctrl+s done  ·  esc cancel", fg(t.Faint))
}

func (f *Form) submit(a *App) {
	if f.wrong = f.Do(f); f.wrong == "" {
		for i, o := range a.over {
			if o == Overlay(f) {
				a.over = append(a.over[:i:i], a.over[i+1:]...)
				break
			}
		}
	}
}

func (f *Form) Key(a *App, k Key) bool {
	f.start()
	n := len(f.Fields) + 1
	var fd *Field
	if f.sel < len(f.Fields) {
		fd = f.Fields[f.sel]
	}
	switch k.Name {
	case "tab":
		f.sel = (f.sel + 1) % n
		return true
	case "backtab":
		f.sel = (f.sel + n - 1) % n
		return true
	case "ctrl+s":
		f.submit(a)
		return true
	case "esc":
		return false
	case "ctrl+o":
		if fd != nil && fd.Kind == "file" {
			a.pickFile("Choose a picture", func(path string) { fd.edit.Set(path) })
		}
		return true
	case "enter":
		if fd == nil {
			f.submit(a)
			return true
		}
		if fd.Kind == "yes" {
			fd.on = !fd.on
			return true
		}
		if fd.Kind == "long" {
			fd.edit.Insert("\n")
			return true
		}
		if len(f.Fields) == 1 {
			f.submit(a)
			return true
		}
		f.sel++
		return true
	}
	if fd == nil {
		if k.Name == "up" {
			f.sel--
		}
		return true
	}
	switch fd.Kind {
	case "yes":
		if k.Text == " " || k.Name == "left" || k.Name == "right" {
			fd.on = !fd.on
			return true
		}
	case "choice":
		if k.Name == "left" || k.Name == "right" || k.Text == " " {
			by := 1
			if k.Name == "left" {
				by = len(fd.Choices) - 1
			}
			fd.at = (fd.at + by) % len(fd.Choices)
			return true
		}
	default:
		if fd.edit.Key(k) {
			f.wrong = ""
			if f.Grow != nil {
				f.Grow(f)
			}
			return true
		}
	}
	if k.Name == "up" {
		f.sel = max(0, f.sel-1)
	} else if k.Name == "down" {
		f.sel++
	}
	return true
}
func (f *Form) Paste(a *App, s string) {
	if f.sel < len(f.Fields) && f.Fields[f.sel].edit != nil {
		if p := pathsIn(s); len(p) == 1 {
			s = p[0]
		}
		f.Fields[f.sel].edit.Insert(clean(s))
		if f.Grow != nil {
			f.Grow(f)
		}
	}
}

// prompt asks for one line.
func (a *App) prompt(title, name, value, yes string, do func(string) string) {
	a.show(&Form{Title: title, Yes: yes, Fields: []*Field{{Name: name, Value: value}}, Do: func(f *Form) string { return do(f.get(name)) }})
}

// ---- Picking from a list ----

type Pick struct {
	Title string
	Many  bool
	Yes   string
	Max   int
	Rows  func(q string) []Row // Key is the value
	Done  func(keys []string)
	query *Editor
	list  List
	taken map[string]bool
	order []string
}

func (p *Pick) init() {
	if p.query == nil {
		p.query, p.taken = NewEditor(), map[string]bool{}
		p.query.One = true
	}
}
func (p *Pick) take(a *App, key string) {
	if !p.Many {
		a.back()
		p.Done([]string{key})
		return
	}
	if p.taken[key] {
		delete(p.taken, key)
		for i, k := range p.order {
			if k == key {
				p.order = append(p.order[:i:i], p.order[i+1:]...)
				break
			}
		}
	} else if p.Max == 0 || len(p.order) < p.Max {
		p.taken[key] = true
		p.order = append(p.order, key)
	}
}

func (p *Pick) Draw(a *App, c *Canvas) {
	p.init()
	t, w, h := a.th, min(64, c.W-2), min(34, c.H-2)
	x, y := (c.W-w)/2, max(0, (c.H-h)/2)
	c.Box(x, y, w, h, t.Violet, t.Over)
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "pick", Do: func() {}})
	c.Fit(x+3, y+1, w-6, p.Title, fg(t.Text).with(Bold))
	c.Fill(x+2, y+2, w-4, 1, t.Raised)
	c.Text(x+3, y+2, "󰍉", fg(t.Low))
	p.query.Draw(c, x+5, y+2, w-9, 1, fg(t.Text), "Type to search", fg(t.Faint), true)
	rows := p.Rows(strings.ToLower(strings.TrimSpace(p.query.String())))
	for i := range rows {
		key := rows[i].Key
		if rows[i].Do == nil && !rows[i].Header {
			rows[i].Do = func() { p.take(a, key) }
		}
		if p.taken[key] {
			rows[i].Right, rows[i].Badge = "󰄬", ""
			rows[i].Tint = t.Accent
		}
	}
	p.list.set(rows)
	foot := 1
	if p.Many {
		foot = 2
		text, bg := t.Text, t.Raised
		if len(p.order) > 0 {
			text, bg = t.Ink, t.Accent
		}
		label := p.Yes
		if n := len(p.order); n > 0 {
			label += " (" + itoa(n) + ")"
		}
		end := c.Pill(x+2, y+h-2, label, text, bg, Bold)
		c.Hit(Hit{X: x + 2, Y: y + h - 2, W: end - x - 2, H: 1, Key: "pickyes", Do: func() { p.finish(a) }})
		c.Fit(end+2, y+h-2, x+w-end-4, "enter takes one  ·  ctrl+s done", fg(t.Faint))
	}
	p.list.Draw(a, c, x+1, y+4, w-2, h-4-foot, true)
}
func (p *Pick) finish(a *App) {
	if len(p.order) > 0 {
		a.back()
		p.Done(p.order)
	}
}
func (p *Pick) Key(a *App, k Key) bool {
	p.init()
	if k.Name == "ctrl+s" && p.Many {
		p.finish(a)
		return true
	}
	if k.Name == "enter" && p.Many && p.query.Empty() && len(p.order) > 0 && p.taken[p.list.key()] {
		p.finish(a)
		return true
	}
	if k.Name == "home" || k.Name == "end" || !p.list.Key(k) {
		if p.query.Key(k) {
			p.list.sel, p.list.off = 0, 0
			return true
		}
		return false
	}
	if k.Name == "enter" && p.Many && !p.query.Empty() {
		p.query.Set("")
	}
	return true
}
func (p *Pick) Paste(a *App, s string) { p.init(); p.query.Insert(clean(s)) }

// pickChats lets you choose chats, with the newest first, and then people.
func (a *App) pickChats(title, yes string, many bool, ok func(*Chat) bool, done func([]string)) {
	a.show(&Pick{Title: title, Yes: yes, Many: many, Max: 30, Done: done, Rows: func(q string) []Row {
		var out []Row
		for _, c := range a.chats {
			if (ok == nil || ok(c)) && !c.Left && !c.ReadOnly && c.Kind != Community && strings.Contains(strings.ToLower(c.Name), q) {
				out = append(out, Row{Key: c.JID, Avatar: c.JID, Title: clean(c.Name), Sub: map[Kind]string{Group: "Group", Channel: "Channel"}[c.Kind]})
			}
		}
		for _, p := range a.contacts() {
			if a.byJID[p.JID] == nil && strings.Contains(strings.ToLower(p.Name()), q) {
				out = append(out, Row{Key: p.JID, Avatar: p.JID, Title: a.name(p.JID), Sub: clean(p.About)})
			}
		}
		return out
	}})
}

// pickPeople lets you choose people; some can be left out.
func (a *App) pickPeople(title, yes string, many bool, not map[string]bool, done func([]string)) {
	a.show(&Pick{Title: title, Yes: yes, Many: many, Done: done, Rows: func(q string) []Row {
		var out []Row
		for _, p := range a.contacts() {
			if !not[p.JID] && (strings.Contains(strings.ToLower(p.Name()), q) || q != "" && strings.Contains(p.JID, digits(q)) && digits(q) != "") {
				out = append(out, Row{Key: p.JID, Avatar: p.JID, Title: a.name(p.JID), Sub: clean(p.About)})
			}
		}
		if n := digits(q); len(n) >= 7 {
			out = append(out, Row{Key: n + "@s.whatsapp.net", Icon: "󰏲", Title: "+" + n})
		}
		return out
	}})
}

// ---- Files ----

type fileEntry struct {
	name string
	dir  bool
	size int64
	at   time.Time
}

func (a *App) pickFiles(title string, many bool, done func([]string)) {
	dir := a.st.Fact("folder")
	if _, err := os.Stat(dir); dir == "" || err != nil {
		home, _ := os.UserHomeDir()
		if dir = filepath.Join(home, "Downloads"); !isDir(dir) {
			dir = home
		}
	}
	p := &Pick{Title: title, Many: many, Yes: "Attach", Max: 30}
	var was string
	var entries []fileEntry
	read := func() {
		if was == dir {
			return
		}
		was, entries = dir, nil
		all, _ := os.ReadDir(dir)
		for _, e := range all {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if i, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				entries = append(entries, fileEntry{e.Name(), i.IsDir(), i.Size(), i.ModTime()})
			}
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].dir != entries[j].dir {
				return entries[i].dir
			}
			if entries[i].dir {
				return strings.ToLower(entries[i].name) < strings.ToLower(entries[j].name)
			}
			return entries[i].at.After(entries[j].at) // new files first
		})
	}
	enter := func(to string) { dir = to; p.query.Set(""); p.list = List{} }
	p.Rows = func(q string) []Row {
		if strings.HasPrefix(p.query.String(), "/") || strings.HasPrefix(p.query.String(), "~") { // a path was typed or pasted
			path := expand(strings.TrimSpace(p.query.String()))
			if isDir(path) && strings.HasSuffix(path, "/") {
				enter(filepath.Clean(path))
				q = ""
			} else if i, err := os.Stat(path); err == nil && !i.IsDir() {
				return []Row{{Key: path, Icon: "󰈔", Title: path}}
			}
		}
		read()
		home, _ := os.UserHomeDir()
		out := []Row{{Header: true, Title: strings.Replace(dir, home, "~", 1)}}
		if up := filepath.Dir(dir); up != dir && q == "" {
			out = append(out, Row{Key: "..", Icon: "󰁞", Title: "Up", Do: func() { enter(up) }})
		}
		for _, e := range entries {
			if !strings.Contains(strings.ToLower(e.name), q) || len(out) > 400 {
				continue
			}
			path := filepath.Join(dir, e.name)
			if e.dir {
				out = append(out, Row{Key: path, Icon: "󰉋", Title: clean(e.name), Do: func() { enter(path) }})
			} else {
				out = append(out, Row{Key: path, Icon: fileIcon(e.name), Title: clean(e.name), Right: Size(e.size) + "  " + a.when(e.at.Unix())})
			}
		}
		return out
	}
	p.Done = func(keys []string) {
		a.st.SetFact("folder", dir)
		done(keys)
	}
	a.show(p)
}
func (a *App) pickFile(title string, done func(string)) {
	a.pickFiles(title, false, func(all []string) { done(all[0]) })
}

func isDir(p string) bool { i, err := os.Stat(p); return err == nil && i.IsDir() }
func expand(p string) string {
	if strings.HasPrefix(p, "~") {
		home, _ := os.UserHomeDir()
		return home + p[1:]
	}
	return p
}

func fileIcon(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".heic", ".svg":
		return "󰈟"
	case ".mp4", ".mov", ".mkv", ".webm", ".m4v":
		return "󰈫"
	case ".mp3", ".ogg", ".m4a", ".wav", ".flac", ".opus":
		return "󰈣"
	case ".pdf":
		return "󰈦"
	case ".zip", ".gz", ".tar", ".7z", ".rar":
		return "󰛫"
	case ".doc", ".docx":
		return "󰈬"
	case ".xls", ".xlsx", ".csv":
		return "󰈛"
	case ".ppt", ".pptx":
		return "󰈧"
	case ".go", ".rs", ".js", ".ts", ".py", ".c", ".sh", ".html", ".json":
		return "󰈮"
	}
	return "󰈔"
}

// pathsIn finds files in a text that was dropped on the window. Terminals put a backslash
// before spaces, or quotes around the name.
func pathsIn(s string) []string {
	var out []string
	var b strings.Builder
	quote := rune(0)
	flush := func() bool {
		p := b.String()
		b.Reset()
		if p == "" {
			return true
		}
		p = expand(strings.TrimPrefix(p, "file://"))
		if i, err := os.Stat(p); !filepath.IsAbs(p) || err != nil || i.IsDir() {
			return false
		}
		out = append(out, p)
		return true
	}
	if p := strings.TrimSpace(s); filepath.IsAbs(p) && !strings.Contains(p, "\n") {
		if i, err := os.Stat(p); err == nil && !i.IsDir() {
			return []string{p}
		}
	}
	runes := []rune(strings.TrimSpace(s))
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			b.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
		case r == '\\' && i+1 < len(runes):
			i++
			b.WriteRune(runes[i])
		case r == ' ' || r == '\n':
			if !flush() {
				return nil
			}
		default:
			b.WriteRune(r)
		}
	}
	if !flush() {
		return nil
	}
	return out
}

// ---- A page of text ----

type Page struct {
	Title string
	Lines func(a *App, w int) []Line
	off   int
}

func (p *Page) Draw(a *App, c *Canvas) {
	t, w, h := a.th, min(84, c.W-2), c.H-2
	lines := p.Lines(a, w-6)
	h = min(h, len(lines)+4)
	x, y := (c.W-w)/2, max(0, (c.H-h)/2)
	c.Box(x, y, w, h, t.Violet, t.Over)
	p.off = max(0, min(p.off, len(lines)-h+4))
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "page", Do: func() {}, Wheel: func(by int) { p.off += by * 3 }})
	c.Fit(x+3, y+1, w-6, p.Title, fg(t.Text).with(Bold))
	for i := 0; i < h-4 && p.off+i < len(lines); i++ {
		c.Line(x+3, y+3+i, lines[p.off+i])
	}
}
func (p *Page) Key(a *App, k Key) bool {
	switch k.Name {
	case "up":
		p.off--
	case "down":
		p.off++
	case "pgup":
		p.off -= 15
	case "pgdn":
		p.off += 15
	case "home":
		p.off = 0
	case "enter":
		a.back()
	default:
		if k.Text == "q" || k.Text == "?" {
			a.back()
			return true
		}
		return false
	}
	return true
}
