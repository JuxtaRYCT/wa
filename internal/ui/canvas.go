// Package ui is the screen: it draws into a grid of cells and reacts to keys, mouse and news.
package ui

import (
	"strings"

	"github.com/clipperhouse/displaywidth"
)

// Color is 0xRRGGBB. None leaves what is there.
type Color int32

const None Color = -1

type Attr uint8

const (
	Bold Attr = 1 << iota
	Italic
	Underline
	Strike
	Dim
)

type Style struct {
	Fg, Bg Color
	Attr   Attr
	URL    string
}

func fg(c Color) Style                { return Style{Fg: c, Bg: None} }
func (s Style) on(bg Color) Style     { s.Bg = bg; return s }
func (s Style) with(a Attr) Style     { s.Attr |= a; return s }
func (s Style) link(url string) Style { s.URL = url; return s }
func (s Style) color(c Color) Style   { s.Fg = c; return s }

// Cell is one place on the screen. The second half of a wide character has Wide set.
type Cell struct {
	Text  string
	Style Style
	Wide  bool
}

// Hit is a part of the screen that reacts to the mouse.
type Hit struct {
	X, Y, W, H int
	Key        string // to notice when the mouse moves to something else
	Do         func()
	Menu       func(x, y int)
	Drag       func(x, y int)
	Wheel      func(by int)
	At         func(x, y int) // a click that needs to know where
	Tip        string
}

type Canvas struct {
	W, H  int
	Cells []Cell
	Hits  []Hit
	CurX  int // where the cursor is, or -1
	CurY  int
	Page  Color
}

func NewCanvas(w, h int) *Canvas {
	w, h = max(w, 0), max(h, 0)
	c := &Canvas{W: w, H: h, Cells: make([]Cell, w*h), CurX: -1, Page: None}
	for i := range c.Cells {
		c.Cells[i] = Cell{Text: " ", Style: Style{Fg: None, Bg: None}}
	}
	return c
}

var widths = displaywidth.Options{}

// Width of a text in cells.
func Width(s string) int {
	plain := true
	for i := 0; i < len(s); i++ {
		if s[i] < 32 || s[i] > 126 {
			plain = false
			break
		}
	}
	if plain {
		return len(s)
	}
	n := 0
	g := widths.StringGraphemes(s)
	for g.Next() {
		n += cellWidth(g.Value(), g.Width())
	}
	return n
}

func cellWidth(text string, w int) int {
	for _, r := range text {
		if r >= 0xe000 && r <= 0xf8ff || r >= 0xf0000 && r <= 0x10ffff { // icons of the font, and pictures
			return 1
		}
		break
	}
	return min(w, 2)
}

// graphemes calls f for each visible character.
func graphemes(s string, f func(text string, w int) bool) {
	g := widths.StringGraphemes(s)
	for g.Next() {
		if !f(g.Value(), cellWidth(g.Value(), g.Width())) {
			return
		}
	}
}

// clean removes everything that could control a terminal. Names and messages come from others.
func clean(s string) string {
	ok := true
	for _, r := range s {
		if bad(r) {
			ok = false
			break
		}
	}
	if ok {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if bad(r) {
			return -1
		}
		return r
	}, s)
}
func bad(r rune) bool {
	return r != '\n' && (r < 32 || r >= 0x7f && r < 0xa0 || r == 0x10eeee || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0xfeff || r == 0x200e || r == 0x200f || r == 0x2028 || r == 0x2029)
}

func (c *Canvas) at(x, y int) *Cell {
	if x < 0 || y < 0 || x >= c.W || y >= c.H {
		return nil
	}
	return &c.Cells[y*c.W+x]
}

func (c *Canvas) put(x, y int, text string, w int, st Style) {
	cell := c.at(x, y)
	if cell == nil {
		return
	}
	if st.Bg == None {
		st.Bg = cell.Style.Bg
	}
	if cell.Wide && x > 0 { // half of a wide character is overwritten
		if left := c.at(x-1, y); left != nil {
			left.Text = " "
		}
	}
	if next := c.at(x+1, y); next != nil && next.Wide && w == 1 {
		next.Text, next.Wide = " ", false
	}
	if w == 2 && x+1 >= c.W {
		text, w = " ", 1
	}
	*cell = Cell{Text: text, Style: st}
	if w == 2 {
		if after := c.at(x+2, y); after != nil && after.Wide {
			after.Text, after.Wide = " ", false
		}
		*c.at(x+1, y) = Cell{Text: "", Style: st, Wide: true}
	}
}

// Text writes one line and returns where it ended.
func (c *Canvas) Text(x, y int, s string, st Style) int {
	graphemes(s, func(t string, w int) bool {
		if w == 0 || t == "\n" {
			return true
		}
		c.put(x, y, t, w, st)
		x += w
		return x < c.W
	})
	return x
}

// Fit writes at most w cells, with … when there is more.
func (c *Canvas) Fit(x, y, w int, s string, st Style) int { return c.Text(x, y, cut(s, w), st) }

// Right writes so that it ends before x.
func (c *Canvas) Right(x, y int, s string, st Style) int {
	from := x - Width(s)
	c.Text(from, y, s, st)
	return from
}

func cut(s string, w int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if w <= 0 {
		return ""
	}
	if Width(s) <= w {
		return s
	}
	var b strings.Builder
	n := 0
	graphemes(s, func(t string, k int) bool {
		if n+k > w-1 {
			return false
		}
		b.WriteString(t)
		n += k
		return true
	})
	return b.String() + "…"
}

func (c *Canvas) Fill(x, y, w, h int, bg Color) {
	for j := max(y, 0); j < min(y+h, c.H); j++ {
		for i := max(x, 0); i < min(x+w, c.W); i++ {
			c.put(i, j, " ", 1, Style{Fg: None, Bg: bg})
		}
	}
}

// Tint changes only the background, for hovering and selecting.
func (c *Canvas) Tint(x, y, w, h int, bg Color) {
	for j := max(y, 0); j < min(y+h, c.H); j++ {
		for i := max(x, 0); i < min(x+w, c.W); i++ {
			if cell := c.at(i, j); !strings.HasPrefix(cell.Text, picture) {
				cell.Style.Bg = bg
			}
		}
	}
}

// Swap changes one background into another inside of an area.
func (c *Canvas) Swap(x, y, w, h int, from, to Color) {
	for j := max(y, 0); j < min(y+h, c.H); j++ {
		for i := max(x, 0); i < min(x+w, c.W); i++ {
			cell := c.at(i, j)
			if cell.Style.Bg == from {
				cell.Style.Bg = to
			}
			if cell.Style.Fg == from && (cell.Text == capL || cell.Text == capR) {
				cell.Style.Fg = to
			}
		}
	}
}

// Paste copies another canvas, cut to a range of its rows.
func (c *Canvas) Paste(o *Canvas, x, y, from, rows int) {
	for j := 0; j < rows && from+j < o.H; j++ {
		if y+j < 0 || y+j >= c.H || from+j < 0 {
			continue
		}
		for i := 0; i < o.W; i++ {
			src := o.Cells[(from+j)*o.W+i]
			dst := c.at(x+i, y+j)
			if dst == nil {
				continue
			}
			if src.Style.Bg == None {
				src.Style.Bg = dst.Style.Bg
			}
			*dst = src
		}
	}
	for _, h := range o.Hits {
		h.Y -= from
		if h.Y < 0 {
			h.H += h.Y
			h.Y = 0
		}
		h.H = min(h.H, rows-h.Y)
		if h.H > 0 {
			h.X, h.Y = h.X+x, h.Y+y
			c.Hits = append(c.Hits, h)
		}
	}
}

func (c *Canvas) Hit(h Hit) { c.Hits = append(c.Hits, h) }

// Find returns the top part of the screen under the mouse.
func (c *Canvas) Find(x, y int, ok func(*Hit) bool) *Hit {
	for i := len(c.Hits) - 1; i >= 0; i-- {
		h := &c.Hits[i]
		if x >= h.X && y >= h.Y && x < h.X+h.W && y < h.Y+h.H && ok(h) {
			return h
		}
	}
	return nil
}

const capL, capR = "\ue0b6", "\ue0b4"

// Pill writes a text with round ends and returns where it ended.
func (c *Canvas) Pill(x, y int, s string, text, bg Color, attr Attr) int {
	c.Text(x, y, capL, fg(bg))
	end := c.Text(x+1, y, s, Style{Fg: text, Bg: bg, Attr: attr})
	c.Text(end, y, capR, fg(bg))
	return end + 1
}
func pillWidth(s string) int { return Width(s) + 2 }

// Box draws a round frame.
func (c *Canvas) Box(x, y, w, h int, line, bg Color) {
	c.Fill(x, y, w, h, bg)
	st := fg(line)
	defer func() { // outside of the round line is the page, not the box
		for j := y; j < y+h; j++ {
			for i := x; i < x+w; i++ {
				if cell := c.at(i, j); cell != nil && (j == y || j == y+h-1 || i == x || i == x+w-1) {
					cell.Style.Bg = c.Page
				}
			}
		}
	}()
	for i := x + 1; i < x+w-1; i++ {
		c.Text(i, y, "─", st)
		c.Text(i, y+h-1, "─", st)
	}
	for j := y + 1; j < y+h-1; j++ {
		c.Text(x, j, "│", st)
		c.Text(x+w-1, j, "│", st)
	}
	c.Text(x, y, "╭", st)
	c.Text(x+w-1, y, "╮", st)
	c.Text(x, y+h-1, "╰", st)
	c.Text(x+w-1, y+h-1, "╯", st)
}

// String shows the canvas as plain text, for tests.
func (c *Canvas) String() string {
	var b strings.Builder
	for y := 0; y < c.H; y++ {
		line := ""
		for x := 0; x < c.W; x++ {
			if t := c.Cells[y*c.W+x].Text; strings.HasPrefix(t, picture) {
				line += "▒"
			} else {
				line += t
			}
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	return b.String()
}

func mixColor(a, b Color, t float64) Color {
	f := func(s uint) Color {
		x, y := float64(a>>s&255), float64(b>>s&255)
		return Color(x+(y-x)*t) << s
	}
	return f(16) | f(8) | f(0)
}
