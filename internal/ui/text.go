package ui

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Span is a piece of text in one style.
type Span struct {
	Text  string
	Style Style
	Do    func()
}

// Line is what fits beside each other.
type Line []Span

func (l Line) width() int {
	n := 0
	for _, s := range l {
		n += Width(s.Text)
	}
	return n
}

var urls = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"]+|\b[a-z0-9-]+\.(?:com|org|net|dev|io|app|me|gg|co|in|de|uk)(?:/[^\s<>"]*)?\b`)
var numbers = regexp.MustCompile(`\+\d[\d ()-]{7,16}\d`)

// format turns WhatsApp's marks (*bold*, _italic_, ~gone~, `code`, > quote, lists) into styles.
func (a *App) format(text string, base Style, mentions map[string]string) []Line {
	t := a.th
	text = clean(text)
	var out []Line
	mono := base.color(mixColor(t.Text, t.Cyan, .5))
	blocks := strings.Split(text, "```")
	if len(blocks)%2 == 0 { // a mark that never ends is just text
		blocks[len(blocks)-2] += "```" + blocks[len(blocks)-1]
		blocks = blocks[:len(blocks)-1]
	}
	for i, b := range blocks {
		if i%2 == 1 {
			for _, l := range strings.Split(strings.Trim(b, "\n"), "\n") {
				out = append(out, Line{{Text: l, Style: mono}})
			}
			continue
		}
		if i > 0 {
			b = strings.TrimPrefix(b, "\n")
		}
		if i < len(blocks)-1 {
			b = strings.TrimSuffix(b, "\n")
		}
		if b == "" && len(blocks) > 1 {
			continue
		}
		for _, l := range strings.Split(b, "\n") {
			st := base
			var head Line
			switch {
			case strings.HasPrefix(l, "> "):
				l, st = l[2:], base.color(t.Soft)
				head = Line{{Text: "▎", Style: base.color(t.Violet)}}
			case strings.HasPrefix(l, "- ") || strings.HasPrefix(l, "* "):
				l = l[2:]
				head = Line{{Text: "• ", Style: base.color(t.Accent)}}
			}
			out = append(out, append(head, a.inline(l, st, mentions)...))
		}
	}
	return out
}

var marks = map[byte]Attr{'*': Bold, '_': Italic, '~': Strike}

func (a *App) inline(s string, st Style, mentions map[string]string) Line {
	var out Line
	plain := func(s string) { out = append(out, a.links(s, st, mentions)...) }
	from := 0
	for i := 0; i < len(s); i++ {
		attr, ok := marks[s[i]]
		code := s[i] == '`'
		if !ok && !code || i+1 >= len(s) || s[i+1] == ' ' || s[i+1] == s[i] {
			continue
		}
		if before, _ := utf8.DecodeLastRuneInString(s[:i]); i > 0 && (unicode.IsLetter(before) || unicode.IsDigit(before)) {
			continue
		}
		end := -1
		for j := i + 2; j < len(s); j++ {
			after, _ := utf8.DecodeRuneInString(s[j+1:])
			if s[j] == s[i] && s[j-1] != ' ' && (j+1 == len(s) || !unicode.IsLetter(after) && !unicode.IsDigit(after)) {
				end = j
				break
			}
		}
		if end < 0 {
			continue
		}
		plain(s[from:i])
		if code {
			out = append(out, Span{Text: s[i+1 : end], Style: st.color(mixColor(a.th.Text, a.th.Cyan, .5))})
		} else {
			out = append(out, a.inline(s[i+1:end], st.with(attr), mentions)...)
		}
		i, from = end, end+1
	}
	plain(s[from:])
	return out
}

func (a *App) links(s string, st Style, mentions map[string]string) Line {
	var out Line
	add := func(s string) {
		for s != "" { // names of people that are mentioned
			best, who := -1, ""
			for user := range mentions {
				if i := strings.Index(s, "@"+user); i >= 0 && (best < 0 || i < best) {
					best, who = i, user
				}
			}
			if best < 0 {
				out = append(out, Span{Text: s, Style: st})
				return
			}
			if best > 0 {
				out = append(out, Span{Text: s[:best], Style: st})
			}
			jid := mentions[who]
			out = append(out, Span{Text: "@" + a.short(jid), Style: st.color(a.th.Accent).with(Bold), Do: func() { a.openInfo(jid) }})
			s = s[best+1+len(who):]
		}
	}
	for s != "" {
		loc := urls.FindStringIndex(s)
		if n := numbers.FindStringIndex(s); n != nil && (loc == nil || n[0] < loc[0]) {
			add(s[:n[0]])
			number := s[n[0]:n[1]]
			out = append(out, Span{Text: number, Style: st.color(a.th.Link), Do: func() { a.numberMenu(number) }})
			s = s[n[1]:]
			continue
		}
		if loc == nil {
			add(s)
			break
		}
		url := strings.TrimRight(s[loc[0]:loc[1]], ".,;:!?)'*_~")
		add(s[:loc[0]])
		full := url
		if !strings.Contains(url, "://") {
			full = "https://" + url
		}
		out = append(out, Span{Text: url, Style: st.color(a.th.Link).with(Underline).link(full), Do: func() { a.openURL(full) }})
		s = s[loc[0]+len(url):]
	}
	return out
}

// wrap breaks lines at spaces so that they are at most w wide.
func wrap(lines []Line, w int) []Line {
	w = max(w, 4)
	var out []Line
	for _, l := range lines {
		if l.width() <= w {
			out = append(out, l)
			continue
		}
		indent := 0
		if len(l) > 0 && (l[0].Text == "▎" || l[0].Text == "• ") {
			indent = Width(l[0].Text)
		}
		var now Line
		n := 0
		flush := func() {
			out = append(out, now)
			now, n = nil, 0
			if indent > 0 {
				if l[0].Text == "▎" {
					now = Line{l[0]}
				} else {
					now = Line{{Text: strings.Repeat(" ", indent), Style: l[0].Style}}
				}
				n = indent
			}
		}
		add := func(s string, span Span) {
			if len(now) > 0 && now[len(now)-1].Style == span.Style && now[len(now)-1].Do == nil && span.Do == nil {
				now[len(now)-1].Text += s
			} else {
				now = append(now, Span{Text: s, Style: span.Style, Do: span.Do})
			}
			n += Width(s)
		}
		for _, span := range l {
			for _, word := range words(span.Text) {
				k := Width(word)
				if n+k <= w {
					add(word, span)
					continue
				}
				if strings.TrimSpace(word) == "" { // spaces at the end of a line vanish
					flush()
					continue
				}
				if n > indent && k <= w-indent {
					flush()
					add(word, span)
					continue
				}
				graphemes(word, func(t string, k int) bool { // longer than a line
					if n+k > w {
						flush()
					}
					add(t, span)
					return true
				})
			}
		}
		if len(now) > 0 {
			out = append(out, now)
		}
	}
	return out
}

func words(s string) []string {
	var out []string
	from := 0
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' {
			continue
		}
		if i > from {
			out = append(out, s[from:i])
		}
		out = append(out, " ")
		from = i + 1
	}
	if from < len(s) {
		out = append(out, s[from:])
	}
	return out
}

func (c *Canvas) Line(x, y int, l Line) int {
	for _, s := range l {
		end := c.Text(x, y, s.Text, s.Style)
		if s.Do != nil && end > x {
			c.Hit(Hit{X: x, Y: y, W: end - x, H: 1, Key: s.Text, Do: s.Do})
		}
		x = end
	}
	return x
}

// onlyEmoji tells whether a message has nothing but up to five emoji.
func onlyEmoji(s string) bool {
	n, ok := 0, true
	graphemes(strings.TrimSpace(s), func(t string, w int) bool {
		r, _ := utf8.DecodeRuneInString(t)
		if t == " " {
			return true
		}
		if n++; r < 0x2000 || unicode.IsLetter(r) {
			ok = false
		}
		return ok && n < 6
	})
	return ok && n > 0 && n < 6
}
