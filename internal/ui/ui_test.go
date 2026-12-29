package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JuxtaRYCT/wa/internal/engine"
)

// bench is the app with made-up people, driven by the test instead of a terminal.
type bench struct {
	*testing.T
	a      *App
	d      *engine.Demo
	copied string
	opened []string
	told   []string
}

func TestMain(m *testing.M) {
	home, _ := os.MkdirTemp("", "wa-test-")
	for k, v := range map[string]string{"WA_PICTURES": "kitty", "TMUX": "", "HOME": home} {
		os.Setenv(k, v)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

func start(t *testing.T, w, h int) *bench {
	t.Helper()
	t.Parallel()
	d, err := engine.NewDemo(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.Quiet = true
	b := &bench{T: t, d: d}
	b.a = New(d, func(string) {})
	b.a.pics.cw, b.a.pics.ch = 17, 37
	b.a.Copy = func(s string) { b.copied = s }
	b.a.Open = func(s string) error { b.opened = append(b.opened, s); return nil }
	b.a.Notify = func(a, c string) { b.told = append(b.told, a+": "+c) }
	b.a.Resize(w, h)
	b.wait()
	t.Cleanup(func() { b.a.Close(); b.a.Settle(20 * time.Millisecond); d.Close() })
	return b
}

func (b *bench) wait() {
	for i := 0; i < 3; i++ {
		b.a.Settle(25 * time.Millisecond)
		b.a.Draw()
	}
}

// keys presses keys: names in < >, everything else is typed.
func (b *bench) keys(s string) {
	for s != "" {
		if s[0] == '<' {
			if i := strings.IndexByte(s, '>'); i > 0 {
				b.a.Press(Key{Name: s[1:i]})
				b.a.Draw()
				s = s[i+1:]
				continue
			}
		}
		graphemes(s, func(t string, _ int) bool { b.a.Press(Key{Name: t, Text: t}); s = s[len(t):]; return false })
		b.a.Draw()
	}
	b.wait()
}
func (b *bench) screen() string { return b.a.Draw().String() }
func (b *bench) has(want ...string) {
	b.Helper()
	s := b.screen()
	for _, w := range want {
		if !strings.Contains(s, w) {
			b.Fatalf("not on the screen: %q\n%s", w, s)
		}
	}
}
func (b *bench) hasNot(want ...string) {
	b.Helper()
	s := b.screen()
	for _, w := range want {
		if strings.Contains(s, w) {
			b.Fatalf("should not be on the screen: %q\n%s", w, s)
		}
	}
}

// at finds a text on the screen; the last one, since menus are drawn last.
func (b *bench) at(text string) (int, int) {
	b.Helper()
	c := b.a.Draw()
	fx, fy := -1, -1
	for y := 0; y < c.H; y++ {
		for x := 0; x < c.W; x++ {
			s := ""
			for k := x; k < c.W && len(s) < len(text); k++ {
				s += c.Cells[y*c.W+k].Text
			}
			if s == text {
				fx, fy = x, y
			}
		}
	}
	if fx < 0 {
		b.Fatalf("nothing to click: %q\n%s", text, c.String())
	}
	return fx, fy
}
func (b *bench) click(text string) {
	b.Helper()
	x, y := b.at(text)
	b.a.Mouse(Mouse{Do: "move", X: x, Y: y})
	b.a.Draw()
	b.a.Mouse(Mouse{Do: "click", X: x, Y: y})
	b.a.Mouse(Mouse{Do: "up", X: x, Y: y})
	b.wait()
}
func (b *bench) right(text string) {
	b.Helper()
	x, y := b.at(text)
	b.a.Draw()
	b.a.Mouse(Mouse{Do: "menu", X: x, Y: y})
	b.wait()
}

// asked returns the last request of a kind.
func (b *bench) asked(do string) engine.Req {
	b.Helper()
	b.wait()
	for i := len(b.d.Asked) - 1; i >= 0; i-- {
		if b.d.Asked[i].Do == do {
			return b.d.Asked[i]
		}
	}
	b.Fatalf("nobody asked for %q", do)
	return engine.Req{}
}

// shot writes what is on the screen for tools/shot.py, if WA_SHOTS names a folder.
func (b *bench) shot(name string) {
	dir := os.Getenv("WA_SHOTS")
	if dir == "" {
		return
	}
	for i := 0; i < 40; i++ { // pictures need a moment
		b.wait()
		b.a.pics.mu.Lock()
		busy := false
		for _, p := range b.a.pics.all {
			busy = busy || p.cells == nil && !p.failed
		}
		b.a.pics.mu.Unlock()
		if !busy {
			break
		}
	}
	b.wait()
	c := b.a.Draw()
	os.MkdirAll(dir, 0o755)
	files := map[int]string{}
	for _, p := range b.a.pics.all {
		if p.file != "" {
			data, _ := os.ReadFile(p.file)
			to := filepath.Join(dir, name+"-"+itoa(p.id)+".png")
			os.WriteFile(to, data, 0o644)
			files[p.id] = to
		}
	}
	marks := map[rune]int{}
	for i, r := range rowMarks {
		marks[r] = i
	}
	type cell struct {
		T    string
		F, B Color
		A    Attr
		P    string `json:",omitempty"`
		X, Y int
	}
	out := struct {
		W, H, CX, CY int
		Cells        []cell
	}{c.W, c.H, c.CurX, c.CurY, nil}
	for _, x := range c.Cells {
		k := cell{T: x.Text, F: x.Style.Fg, B: x.Style.Bg, A: x.Style.Attr}
		if strings.HasPrefix(x.Text, picture) {
			r := []rune(x.Text)
			k = cell{T: " ", F: None, B: x.Style.Bg, P: files[int(x.Style.Fg)], Y: marks[r[1]], X: marks[r[2]]}
		}
		out.Cells = append(out.Cells, k)
	}
	data, _ := json.Marshal(out)
	os.WriteFile(filepath.Join(dir, name+".json"), data, 0o644)
}

func TestLook(t *testing.T) {
	b := start(t, 200, 52)
	b.has("Island trip", "Ada Moreau", "Kai Lindqvist", "Pick a chat")
	b.shot("chats")
	b.click("Island trip")
	b.has("ferry-tickets.pdf", "Meet at the pier", "Packing list")
	b.shot("group")
}
