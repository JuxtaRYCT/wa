package ui

import (
	_ "embed"
	"sort"
	"strings"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
)

//go:embed emoji.txt
var emojiList string

type emoji struct{ char, name, group string }

var allEmoji = func() []emoji {
	var out []emoji
	group := ""
	for _, l := range strings.Split(emojiList, "\n") {
		if strings.HasPrefix(l, "# ") {
			group = l[2:]
		} else if char, name, ok := strings.Cut(l, " "); ok {
			out = append(out, emoji{char, name, group})
		}
	}
	return out
}()

// Words that people use for emoji but that are not in their names.
var nicknames = map[string]string{"lol": "😂", "haha": "😂", "lmao": "🤣", "love": "❤️", "yes": "👍", "ok": "👌", "no": "👎", "thanks": "🙏", "please": "🙏", "party": "🎉", "tada": "🎉", "cool": "😎", "sad": "😢", "cry": "😭", "wow": "😮", "omg": "😱", "think": "🤔", "shrug": "🤷", "facepalm": "🤦", "clap": "👏", "wave": "👋", "hi": "👋", "strong": "💪", "poop": "💩", "100": "💯", "fire": "🔥", "lit": "🔥", "rocket": "🚀", "eyes": "👀", "check": "✅", "x": "❌", "done": "✅", "bug": "🐛", "beer": "🍺", "coffee": "☕", "heart": "❤️", "thumbsup": "👍", "thumbsdown": "👎", "pray": "🙏", "namaste": "🙏"}

func findEmoji(q string, limit int) []emoji {
	q = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(q), "_", " "))
	type hit struct {
		e    emoji
		rank int
	}
	var hits []hit
	first := nicknames[q]
	for _, e := range allEmoji {
		rank := -1
		switch {
		case e.char == first:
			rank = 0
		case e.name == q:
			rank = 1
		case strings.HasPrefix(e.name, q):
			rank = 2 + len(e.name)/8
		case strings.Contains(e.name, " "+q):
			rank = 6 + len(e.name)/8
		case strings.Contains(e.name, q) && len(q) > 2:
			rank = 14
		}
		if rank >= 0 {
			hits = append(hits, hit{e, rank})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].rank < hits[j].rank })
	var out []emoji
	for _, h := range hits[:min(limit, len(hits))] {
		out = append(out, h.e)
	}
	return out
}

func (a *App) recentEmoji() []string {
	return strings.Fields(a.st.Fact("emoji"))
}
func (a *App) useEmoji(e string) {
	all := []string{e}
	for _, x := range a.recentEmoji() {
		if x != e && len(all) < 32 {
			all = append(all, x)
		}
	}
	a.st.SetFact("emoji", strings.Join(all, " "))
}

// ---- Picking an emoji ----

type emojiPicker struct {
	done  func(string)
	query *Editor
	sel   int
	off   int
	cols  int
	shown []emoji
	tab   string
}

func (a *App) emoji(done func(string)) {
	p := &emojiPicker{done: done, query: NewEditor()}
	p.query.One = true
	a.show(p)
}

func (p *emojiPicker) all(a *App) []emoji {
	if q := strings.TrimSpace(p.query.String()); q != "" {
		return findEmoji(q, 300)
	}
	if p.tab != "" {
		var out []emoji
		for _, e := range allEmoji {
			if e.group == p.tab {
				out = append(out, e)
			}
		}
		return out
	}
	var out []emoji
	for _, r := range a.recentEmoji() {
		out = append(out, emoji{char: r, name: "recent"})
	}
	return append(out, allEmoji...)
}

var emojiTabs = []struct{ icon, group string }{{"󰋚", ""}, {"😀", "Smileys & Emotion"}, {"👋", "People & Body"}, {"🐻", "Animals & Nature"}, {"🍔", "Food & Drink"}, {"🚗", "Travel & Places"}, {"⚽", "Activities"}, {"💡", "Objects"}, {"🔣", "Symbols"}, {"🏁", "Flags"}}

func (p *emojiPicker) Draw(a *App, c *Canvas) {
	t, w, h := a.th, min(54, c.W-2), min(20, c.H-2)
	x, y := (c.W-w)/2, max(0, c.H-h-5)
	c.Box(x, y, w, h, t.Violet, t.Over)
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "emojis", Do: func() {}, Wheel: func(by int) { p.off = max(0, p.off+by*2) }})
	c.Fill(x+2, y+1, w-4, 1, t.Raised)
	c.Text(x+3, y+1, "󰍉", fg(t.Low))
	p.query.Draw(c, x+5, y+1, w-9, 1, fg(t.Text), "Type a word, like heart or party", fg(t.Faint), true)
	for i, k := range emojiTabs {
		px := x + 3 + i*5
		if k.group == p.tab {
			c.Fill(px-1, y+2, 4, 1, t.Select)
		}
		c.Text(px, y+2, k.icon, fg(t.Text))
		k := k
		c.Hit(Hit{X: px - 1, Y: y + 2, W: 4, H: 1, Key: "tab" + k.group, Tip: k.group, Do: func() { p.tab, p.sel, p.off = k.group, 0, 0; p.query.Set("") }})
	}
	p.shown = p.all(a)
	p.cols = (w - 4) / 4
	rows := h - 5
	p.sel = max(0, min(p.sel, len(p.shown)-1))
	lines := (len(p.shown) + p.cols - 1) / p.cols
	p.off = max(0, min(p.off, lines-rows))
	for i := p.off * p.cols; i < min(len(p.shown), (p.off+rows)*p.cols); i++ {
		px, py := x+2+(i%p.cols)*4, y+3+i/p.cols-p.off
		if i == p.sel || a.mx >= px && a.mx < px+4 && a.my == py {
			c.Fill(px, py, 4, 1, t.Select)
		}
		c.Text(px+1, py, p.shown[i].char, fg(t.Text))
		i := i
		c.Hit(Hit{X: px, Y: py, W: 4, H: 1, Key: "e" + p.shown[i].char, Do: func() { p.sel = i; p.take(a) }})
	}
	if len(p.shown) > 0 {
		c.Fit(x+3, y+h-2, w-6, p.shown[p.sel].name, fg(t.Low))
	}
}
func (p *emojiPicker) take(a *App) {
	if len(p.shown) == 0 {
		return
	}
	e := p.shown[p.sel].char
	a.useEmoji(e)
	a.back()
	p.done(e)
}
func (p *emojiPicker) Key(a *App, k Key) bool {
	if p.cols == 0 {
		p.cols = 12
	}
	switch k.Name {
	case "left":
		p.sel--
	case "right":
		p.sel++
	case "up":
		p.sel -= p.cols
	case "down":
		p.sel += p.cols
	case "tab":
		for i, x := range emojiTabs {
			if x.group == p.tab {
				p.tab, p.sel, p.off = emojiTabs[(i+1)%len(emojiTabs)].group, 0, 0
				break
			}
		}
	case "enter":
		p.shown = p.all(a)
		p.take(a)
		return true
	default:
		if p.query.Key(k) {
			p.sel, p.off = 0, 0
			return true
		}
		return false
	}
	p.sel = max(0, min(p.sel, len(p.shown)-1))
	if r := p.sel / p.cols; r < p.off {
		p.off = r
	} else if r >= p.off+15 {
		p.off = r - 14
	}
	return true
}

// ---- Reacting ----

type reactBar struct {
	m    *Msg
	x, y int
	sel  int
}

func (a *App) quickReactions() []string {
	out := []string{"👍", "❤️", "😂", "😮", "😢", "🙏"}
	for _, e := range a.recentEmoji() {
		has := false
		for _, o := range out {
			has = has || o == e
		}
		if !has && len(out) < 8 {
			out = append(out, e)
		}
	}
	return out
}

func (a *App) reactMenu(x, y int, m *Msg) { a.show(&reactBar{m: m, x: x, y: y}) }

func (r *reactBar) react(a *App, e string) {
	for _, x := range r.m.Reacts {
		if x.By == a.me && x.Emoji == e {
			e = "" // the same again takes it away
		}
	}
	a.do(engine.Req{Do: "react", Chat: r.m.Chat, ID: r.m.ID, Text: e}, "")
}
func (r *reactBar) Draw(a *App, c *Canvas) {
	t, all := a.th, a.quickReactions()
	w := (len(all)+1)*4 + 3
	x, y := r.x, r.y
	if x < 0 {
		x, y = (c.W-w)/2, c.H/2-1
	}
	x, y = max(0, min(x, c.W-w)), max(0, min(y, c.H-3))
	c.Box(x, y, w, 3, t.Violet, t.Over)
	c.Hit(Hit{X: x, Y: y, W: w, H: 3, Key: "react", Do: func() {}})
	for i, e := range append(all, "󰐕") {
		px := x + 2 + i*4
		if i == r.sel || a.my == y+1 && a.mx >= px && a.mx < px+4 {
			c.Fill(px-1, y+1, 4, 1, t.Select)
		}
		c.Text(px, y+1, e, fg(t.Text))
		i := i
		c.Hit(Hit{X: px - 1, Y: y + 1, W: 4, H: 1, Key: "r" + e, Do: func() { r.sel = i; r.take(a) }})
	}
}
func (r *reactBar) take(a *App) {
	all := a.quickReactions()
	a.back()
	if r.sel < len(all) {
		r.react(a, all[r.sel])
		return
	}
	a.emoji(func(e string) { r.react(a, e) })
}
func (r *reactBar) Key(a *App, k Key) bool {
	n := len(a.quickReactions()) + 1
	switch k.Name {
	case "left", "backtab":
		r.sel = (r.sel + n - 1) % n
	case "right", "tab":
		r.sel = (r.sel + 1) % n
	case "enter":
		r.take(a)
	default:
		if len(k.Text) == 1 && k.Text[0] >= '1' && int(k.Text[0]-'0') <= n {
			r.sel = int(k.Text[0] - '1')
			r.take(a)
			return true
		}
		if k.Text == "+" || k.Text == "e" {
			r.sel = n - 1
			r.take(a)
			return true
		}
		return false
	}
	return true
}

// ---- Stickers ----

type stickerPicker struct{ sel, off int }

func (a *App) stickerPicker() {
	if a.open != "" {
		a.show(&stickerPicker{})
		a.fetchStickers()
	}
}
func (s *stickerPicker) Draw(a *App, c *Canvas) {
	t, all := a.th, a.st.Stickers()
	w, h := min(72, c.W-2), min(24, c.H-2)
	x, y := (c.W-w)/2, max(0, c.H-h-4)
	c.Box(x, y, w, h, t.Violet, t.Over)
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "stickers", Do: func() {}, Wheel: func(by int) { s.off += by }})
	c.Fit(x+3, y+1, w-6, "Stickers", fg(t.Text).with(Bold))
	c.Right(x+w-3, y+1, "f favorite  ·  a make one  ·  l pack from a link", fg(t.Faint))
	if len(all) == 0 {
		for i, l := range wrap([]Line{{{Text: "No stickers yet. The ones you get appear here, and a makes one from a picture.", Style: fg(t.Low)}}}, w-8) {
			c.Line(x+4, y+4+i, l)
		}
		return
	}
	const cw, chh = 11, 5
	cols := (w - 4) / cw
	rows := (h - 4) / chh
	s.sel = max(0, min(s.sel, len(all)-1))
	s.off = max(0, min(s.off, (len(all)+cols-1)/cols-rows))
	if r := s.sel / cols; r < s.off {
		s.off = r
	} else if r >= s.off+rows {
		s.off = r - rows + 1
	}
	for i := s.off * cols; i < min(len(all), (s.off+rows)*cols); i++ {
		px, py := x+2+(i%cols)*cw, y+3+(i/cols-s.off)*chh
		if i == s.sel {
			c.Fill(px, py, cw, chh, t.Select)
		}
		if cells := a.pics.get(all[i].Path, nil, cw-2, chh-1, Free, 0); cells != nil {
			for j := range cells {
				for n, cell := range cells[j] {
					if at := c.at(px+1+n, py+j); at != nil {
						if cell.Style.Bg == None {
							cell.Style.Bg = at.Style.Bg
						}
						*at = cell
					}
				}
			}
		}
		if all[i].Favorite {
			c.Text(px+cw-2, py, "󰓎", fg(t.Yellow))
		}
		i := i
		c.Hit(Hit{X: px, Y: py, W: cw, H: chh, Key: "st" + all[i].Hash, Do: func() { s.sel = i; s.take(a) }})
	}
}
func (s *stickerPicker) take(a *App) {
	all := a.st.Stickers()
	if s.sel >= len(all) {
		return
	}
	a.back()
	q := engine.Req{Do: "sticker", Chat: a.open, ID: all[s.sel].Hash}
	if a.reply != nil {
		q.Quote, a.reply = a.reply.ID, nil
	}
	a.do(q, "")
}
func (s *stickerPicker) Key(a *App, k Key) bool {
	all := a.st.Stickers()
	cols := (min(72, a.w-2) - 4) / 11
	switch k.Name {
	case "left":
		s.sel--
	case "right":
		s.sel++
	case "up":
		s.sel -= cols
	case "down":
		s.sel += cols
	case "enter":
		s.take(a)
		return true
	default:
		switch k.Text {
		case "f":
			if s.sel < len(all) {
				a.do(engine.Req{Do: "sticker_favorite", ID: all[s.sel].Hash, On: !all[s.sel].Favorite}, "")
			}
			return true
		case "a":
			a.back()
			a.pickFile("Choose a picture, GIF or video", func(p string) {
				a.do(engine.Req{Do: "file", Chat: a.open, Path: p, Options: map[string]string{"kind": "sticker"}}, "")
			})
			return true
		case "l":
			a.back()
			a.prompt("Sticker pack", "Link", "", "Get it", func(link string) string {
				a.ask(engine.Req{Do: "sticker_pack", Text: link}, func(r engine.Res, err error) {
					if err != nil {
						a.problem(err)
						return
					}
					a.toast("󰞅", r.Text, r.ID+" stickers", nil)
					a.fetchStickers()
				})
				return ""
			})
			return true
		}
		return false
	}
	s.sel = max(0, min(s.sel, len(all)-1))
	return true
}

// fetchStickers gets the pictures of stickers that are only known by name.
func (a *App) fetchStickers() {
	rows, err := a.st.DB.Query(`SELECT hash FROM stickers WHERE path = '' ORDER BY favorite DESC, used DESC LIMIT 60`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var h string
		rows.Scan(&h)
		a.ask(engine.Req{Do: "sticker_get", ID: h}, func(engine.Res, error) {})
	}
}

func (a *App) stickerMenu(m *Msg) {
	a.sel = m.ID
	a.focus = "chat"
	if m.Media.Moves && a.moving {
		a.frame = 40
	}
}

// stickerFrame says which picture of a moving sticker is shown.
func (a *App) stickerFrame(m *Msg) int {
	if a.frame > 0 && m.Media.Moves && m.ID == a.sel {
		return 40 - a.frame
	}
	return 0
}
func (a *App) stickers() {
	a.redraw(a.sel)
	a.dirty = true
}
