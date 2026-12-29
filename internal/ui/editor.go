package ui

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Editor is a small text field with one or more lines.
type Editor struct {
	parts []string // visible characters
	cur   int
	One   bool
	focus bool
	from  int // first line that is shown
	undo  []string
	width int
}

func NewEditor() *Editor { return &Editor{} }

func split(s string) []string {
	var out []string
	graphemes(strings.ReplaceAll(s, "\r", ""), func(t string, _ int) bool { out = append(out, t); return true })
	return out
}

func (e *Editor) String() string { return strings.Join(e.parts, "") }
func (e *Editor) Empty() bool    { return len(e.parts) == 0 }
func (e *Editor) Set(s string)   { e.parts, e.undo = split(s), nil; e.cur, e.from = len(e.parts), 0 }
func (e *Editor) Before() string { return strings.Join(e.parts[:e.cur], "") }

func (e *Editor) Insert(s string) {
	if e.One {
		s = strings.ReplaceAll(s, "\n", " ")
	}
	e.remember()
	tail := strings.Join(e.parts[e.cur:], "")
	head := split(e.Before() + s) // marks join the letter before them
	e.parts = append(head, split(tail)...)
	e.cur = len(head)
}

// Replace puts something in place of the last n characters before the cursor.
func (e *Editor) Replace(n int, s string) {
	e.remember()
	n = min(n, e.cur)
	e.parts = append(e.parts[:e.cur-n:e.cur-n], e.parts[e.cur:]...)
	e.cur -= n
	e.Insert(s)
}

func (e *Editor) remember() {
	if s := e.String(); len(e.undo) == 0 || e.undo[len(e.undo)-1] != s {
		e.undo = append(e.undo, s)
		if len(e.undo) > 100 {
			e.undo = e.undo[1:]
		}
	}
}

func (e *Editor) word(dir int) int {
	i := e.cur
	isWord := func(k int) bool {
		r, _ := utf8.DecodeRuneInString(e.parts[k])
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	}
	if dir < 0 {
		for i > 0 && !isWord(i-1) {
			i--
		}
		for i > 0 && isWord(i-1) {
			i--
		}
		return i
	}
	for i < len(e.parts) && !isWord(i) {
		i++
	}
	for i < len(e.parts) && isWord(i) {
		i++
	}
	return i
}

func (e *Editor) cutTo(i int) {
	a, b := min(i, e.cur), max(i, e.cur)
	if a == b {
		return
	}
	e.remember()
	e.parts = append(e.parts[:a:a], e.parts[b:]...)
	e.cur = a
}

// Key returns false for keys it does not use.
func (e *Editor) Key(k Key) bool {
	lineStart := func() int {
		i := e.cur
		for i > 0 && e.parts[i-1] != "\n" {
			i--
		}
		return i
	}
	lineEnd := func() int {
		i := e.cur
		for i < len(e.parts) && e.parts[i] != "\n" {
			i++
		}
		return i
	}
	switch k.Name {
	case "left", "ctrl+b":
		e.cur = max(0, e.cur-1)
	case "right":
		e.cur = min(len(e.parts), e.cur+1)
	case "alt+left", "ctrl+left", "alt+b":
		e.cur = e.word(-1)
	case "alt+right", "ctrl+right", "alt+f":
		e.cur = e.word(1)
	case "home", "ctrl+a":
		e.cur = lineStart()
	case "end":
		e.cur = lineEnd()
	case "backspace", "ctrl+h":
		e.cutTo(max(0, e.cur-1))
	case "delete":
		if e.cur < len(e.parts) {
			e.cur++
			e.cutTo(e.cur - 1)
		}
	case "alt+backspace", "ctrl+w", "ctrl+backspace":
		e.cutTo(e.word(-1))
	case "alt+delete", "alt+d":
		e.cutTo(e.word(1))
	case "ctrl+u":
		e.cutTo(lineStart())
	case "ctrl+z":
		if n := len(e.undo); n > 0 {
			s := e.undo[n-1]
			e.undo = e.undo[:n-1]
			e.parts = split(s)
			e.cur = min(e.cur, len(e.parts))
			if s != "" {
				e.cur = len(e.parts)
			}
		}
	case "up", "down":
		if e.One || e.width == 0 {
			return false
		}
		rows, y, x := e.rows(e.width)
		to := y + map[string]int{"up": -1, "down": 1}[k.Name]
		if to < 0 || to >= len(rows) {
			return false
		}
		i, n := rows[to][0], 0
		for i < rows[to][1] && n+Width(e.parts[i]) <= x {
			n += Width(e.parts[i])
			i++
		}
		e.cur = i
	default:
		if k.Text == "" || k.Text < " " {
			return false
		}
		e.Insert(k.Text)
	}
	return true
}

// rows breaks the text for a width: from and to of each row, and where the cursor is.
func (e *Editor) rows(w int) (out [][2]int, cy, cx int) {
	from, n, space := 0, 0, -1
	add := func(to, next int) { out = append(out, [2]int{from, to}); from, n, space = next, 0, -1 }
	for i := 0; i < len(e.parts); i++ {
		p := e.parts[i]
		if p == "\n" {
			add(i, i+1)
			continue
		}
		k := Width(p)
		if n+k > w && !e.One {
			if space > from {
				next := space + 1
				out = append(out, [2]int{from, next})
				from, space = next, -1
				n = 0
				for j := from; j < i; j++ {
					n += Width(e.parts[j])
				}
			} else {
				add(i, i)
			}
		}
		n += k
		if p == " " {
			space = i
		}
	}
	out = append(out, [2]int{from, len(e.parts)})
	for y, r := range out {
		if e.cur >= r[0] && (e.cur <= r[1]) {
			cy, cx = y, 0
			for _, p := range e.parts[r[0]:e.cur] {
				cx += Width(p)
			}
			if e.cur == r[1] && y+1 < len(out) && out[y+1][0] == e.cur {
				continue // the cursor is at the start of the next row
			}
			break
		}
	}
	return
}

// Height says how many rows the text needs.
func (e *Editor) Height(w int) int { r, _, _ := e.rows(w); return len(r) }

// Draw shows the text and, if it has the focus, the cursor.
func (e *Editor) Draw(c *Canvas, x, y, w, h int, st Style, hint string, hintStyle Style, active bool) {
	e.width = w
	rows, cy, cx := e.rows(w)
	if e.One { // scroll sideways
		skip := max(0, cx-w+1)
		n := 0
		for _, p := range e.parts {
			k := Width(p)
			if n >= skip && n-skip+k <= w {
				c.Text(x+n-skip, y, p, st)
			}
			n += k
		}
		cx -= skip
	} else {
		e.from = max(0, min(e.from, len(rows)-h))
		if cy < e.from {
			e.from = cy
		} else if cy >= e.from+h {
			e.from = cy - h + 1
		}
		for i := e.from; i < min(len(rows), e.from+h); i++ {
			c.Text(x, y+i-e.from, strings.Join(e.parts[rows[i][0]:rows[i][1]], ""), st)
		}
		cy -= e.from
	}
	if e.Empty() && hint != "" {
		c.Fit(x, y, w, hint, hintStyle)
	}
	if active {
		c.CurX, c.CurY = x+min(cx, w), y+cy
	}
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "editor", At: func(px, py int) {
		if e.One {
			py = 0
		} else {
			py += e.from
		}
		if py < len(rows) {
			i, n := rows[py][0], 0
			for i < rows[py][1] && n+Width(e.parts[i]) <= px {
				n += Width(e.parts[i])
				i++
			}
			e.cur = min(i, len(e.parts))
		}
	}})
}
