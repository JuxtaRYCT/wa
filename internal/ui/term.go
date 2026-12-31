package ui

import (
	"encoding/base64"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/JuxtaRYCT/wa/internal/engine"
	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/color"
)

var names = map[tcell.Key]string{tcell.KeyEnter: "enter", tcell.KeyTab: "tab", tcell.KeyBacktab: "backtab", tcell.KeyEsc: "esc", tcell.KeyBackspace: "backspace", tcell.KeyBackspace2: "backspace", tcell.KeyDelete: "delete", tcell.KeyUp: "up", tcell.KeyDown: "down", tcell.KeyLeft: "left", tcell.KeyRight: "right",
	tcell.KeyHome: "home", tcell.KeyEnd: "end", tcell.KeyPgUp: "pgup", tcell.KeyPgDn: "pgdn", tcell.KeyF1: "f1", tcell.KeyF10: "f10", tcell.KeyMenu: "menu"}

func keyOf(e *tcell.EventKey) Key {
	mod := e.Modifiers()
	name, text := names[e.Key()], ""
	if name == "" && e.Key() >= tcell.KeyCtrlA && e.Key() <= tcell.KeyCtrlZ {
		name = string(rune('a' + e.Key() - tcell.KeyCtrlA))
		mod |= tcell.ModCtrl
	} else if name == "" {
		text = e.Str()
		name = strings.ToLower(text)
	}
	if mod&tcell.ModShift != 0 && text == "" {
		name = "shift+" + name
		if name == "shift+tab" || name == "shift+backtab" {
			name = "backtab"
		}
	}
	if mod&tcell.ModAlt != 0 {
		name, text = "alt+"+name, ""
	}
	if mod&tcell.ModCtrl != 0 {
		name, text = "ctrl+"+name, ""
	}
	switch name { // how terminals without the newer key protocol send them
	case "ctrl+alt+m", "ctrl+alt+j":
		name = "alt+enter"
	case "ctrl+m":
		name = "enter"
	case "ctrl+i":
		name = "tab"
	}
	return Key{Name: name, Text: text}
}

func styleOf(s Style) tcell.Style {
	out := tcell.StyleDefault
	if s.Fg != None {
		out = out.Foreground(color.NewHexColor(int32(s.Fg)))
	}
	if s.Bg != None {
		out = out.Background(color.NewHexColor(int32(s.Bg)))
	}
	if s.Attr != 0 {
		out = out.Bold(s.Attr&Bold != 0).Italic(s.Attr&Italic != 0).StrikeThrough(s.Attr&Strike != 0).Dim(s.Attr&Dim != 0)
		if s.Attr&Underline != 0 {
			out = out.Underline(true)
		}
	}
	if s.URL != "" {
		out = out.Url(s.URL)
	}
	return out
}

// Run shows the app in the terminal until you quit.
func Run(e engine.Engine, open string) error { return run(e, open, nil) }

// RunPanel shows only the chats with something new and the newest ones, for a corner of a
// dashboard. launch opens a chat elsewhere.
func RunPanel(e engine.Engine, launch func(chat string)) error { return run(e, "", launch) }

// Renew is what Run returns when there is a new version of this program to start instead.
type Renew struct {
	Chat string // that was open
	Away bool   // nobody was looking at the window
}

func (Renew) Error() string { return "wa was updated" }

func run(e engine.Engine, open string, launch func(string)) error {
	if t := os.Getenv("TERM"); os.Getenv("COLORTERM") == "" && (strings.Contains(t, "ghostty") || strings.Contains(t, "kitty")) {
		os.Setenv("COLORTERM", "truecolor") // pictures are numbered by color
	}
	s, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err = s.Init(); err != nil {
		return err
	}
	defer s.Fini()
	s.EnableMouse(tcell.MouseMotionEvents)
	s.EnablePaste()
	s.EnableFocus()
	s.SetTitle("WhatsApp")
	raw := func(text string) {
		if tty, ok := s.Tty(); ok {
			tty.Write([]byte(text))
		}
	}
	inTmux := os.Getenv("TMUX") != ""
	pass := func(seq string) {
		if inTmux {
			seq = "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
		}
		raw(seq)
	}
	a := New(e, raw)
	defer a.Close()
	a.launch = launch
	if launch == nil {
		a.Focus(os.Getenv("WA_AWAY") == "")
	}
	os.Unsetenv("WA_AWAY")
	a.Copy = func(text string) { pass("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07") }
	a.Notify = func(title, text string) {
		plain := func(s string) string {
			return strings.Map(func(r rune) rune {
				if r < 32 || r == 127 || r == ';' || r >= 0x80 && r < 0xa0 {
					return ' '
				}
				return r
			}, s)
		}
		pass("\x1b]777;notify;" + plain(title) + ";" + plain(text) + "\x07")
	}
	w, h := s.Size()
	a.Resize(w, h)
	if open != "" {
		a.openChat(open)
	}

	// When the window is closed, drafts are saved and copies of pictures deleted as well
	closed := make(chan os.Signal, 1)
	signal.Notify(closed, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(closed)

	var last time.Time
	var lastClick time.Time
	var lastX, lastY int
	down := false
	pasting := false
	paint := func() {
		if !a.dirty {
			return
		}
		c := a.Draw()
		for y := 0; y < c.H; y++ {
			for x := 0; x < c.W; x++ {
				cell := &c.Cells[y*c.W+x]
				if cell.Wide {
					continue
				}
				s.Put(x, y, cell.Text, styleOf(cell.Style))
			}
		}
		if c.CurX >= 0 && a.focused {
			s.SetCursorStyle(tcell.CursorStyleSteadyBar)
			s.ShowCursor(c.CurX, c.CurY)
		} else {
			s.HideCursor()
		}
		s.Show()
		last = time.Now()
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	resting := false
	for !a.quit {
		if a.dirty && time.Since(last) > 6*time.Millisecond {
			paint()
		}
		if busy := a.Busy(); busy == resting { // no clock while nothing moves
			if resting = !busy; resting {
				tick.Reset(time.Minute)
			} else {
				tick.Reset(100 * time.Millisecond)
			}
		}
		var soon <-chan time.Time
		if a.dirty {
			soon = time.After(6 * time.Millisecond)
		}
		select {
		case <-closed:
			return nil
		case <-soon:
		case f := <-a.tasks:
			f()
			a.dirty = true
		case n := <-e.Events():
			a.news(n)
		case <-tick.C:
			a.Tick()
		case ev, ok := <-s.EventQ():
			if !ok {
				return nil
			}
			switch ev := ev.(type) {
			case *tcell.EventResize:
				w, h := ev.Size()
				if pw, ph := ev.PixelSize(); pw > 0 && ph > 0 && w > 0 && h > 0 && !inTmux {
					a.pics.mu.Lock()
					a.pics.cw, a.pics.ch = max(4, pw/w), max(8, ph/h)
					a.pics.mu.Unlock()
				}
				a.Resize(w, h)
				s.Sync()
				a.pics.resend()
			case *tcell.EventKey:
				if !ev.Pressed() {
					continue
				}
				k := keyOf(ev)
				if pasting {
					if k.Name == "enter" || k.Name == "ctrl+j" {
						a.pasted.WriteString("\n")
					} else if k.Name == "tab" {
						a.pasted.WriteString(" ")
					} else {
						a.pasted.WriteString(ev.Str())
					}
					continue
				}
				a.Press(k)
			case *tcell.EventPaste:
				if pasting = ev.Start(); !pasting {
					text := a.pasted.String()
					a.pasted.Reset()
					a.Paste(text)
				}
			case *tcell.EventFocus:
				a.Focus(ev.Focused)
			case *tcell.EventMouse:
				x, y := ev.Position()
				b := ev.Buttons()
				m := Mouse{Do: "move", X: x, Y: y}
				switch {
				case b&tcell.WheelUp != 0:
					m.Do, m.By = "wheel", -1
				case b&tcell.WheelDown != 0:
					m.Do, m.By = "wheel", 1
				case b&tcell.ButtonPrimary != 0:
					if down {
						m.Do = "drag"
					} else {
						down = true
						m.Do = "click"
						if time.Since(lastClick) < 350*time.Millisecond && x == lastX && y == lastY {
							m.Do = "double"
						}
						lastClick, lastX, lastY = time.Now(), x, y
					}
				case b&tcell.ButtonSecondary != 0:
					if !down {
						m.Do = "menu"
					}
					down = true
				default:
					if down {
						a.Mouse(Mouse{Do: "up", X: x, Y: y})
					}
					down = false
				}
				a.Mouse(m)
			}
		}
	}
	if a.renew {
		return Renew{Chat: a.open, Away: !a.focused}
	}
	return nil
}
