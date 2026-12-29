package ui

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
)

// ---- Playing ----

type player struct {
	on     bool
	chat   string
	id     string
	path   string
	length float64
	from   float64
	since  time.Time
	speed  float64
	cmd    *exec.Cmd
	begin  func(path string, from, speed float64) (*exec.Cmd, error)
}

func startSound(path string, from, speed float64) (*exec.Cmd, error) {
	var c *exec.Cmd
	if _, err := exec.LookPath("ffplay"); err == nil {
		c = exec.Command("ffplay", "-v", "quiet", "-nodisp", "-autoexit", "-ss", fmt.Sprintf("%.2f", from), "-af", fmt.Sprintf("atempo=%.2f", speed), path)
	} else if _, err := exec.LookPath("mpv"); err == nil {
		c = exec.Command("mpv", "--no-video", "--really-quiet", fmt.Sprintf("--start=%.2f", from), fmt.Sprintf("--speed=%.2f", speed), "--", path)
	} else {
		return nil, fmt.Errorf("playing sound needs ffmpeg. Install it with: brew install ffmpeg")
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	go c.Wait()
	return c, nil
}

func (p *player) now() float64 {
	if !p.on {
		return p.from
	}
	return min(p.length, p.from+time.Since(p.since).Seconds()*p.speed)
}
func (p *player) stop() {
	if p.on {
		p.from = p.now()
	}
	p.on = false
	if p.cmd != nil && p.cmd.Process != nil {
		p.cmd.Process.Kill()
	}
	p.cmd = nil
}
func (p *player) tick(a *App) bool {
	if !p.on {
		return false
	}
	if p.now() >= p.length {
		p.stop()
		p.from = 0
		a.nextVoice(p.chat, p.id)
	}
	a.redraw(p.id)
	return true
}

func (a *App) redraw(id string) {
	for _, m := range a.msgs {
		if m.ID == id {
			delete(a.blocks, m)
		}
	}
}

// playSound starts, pauses or goes on.
func (a *App) playSound(m *Msg, at float64) {
	p := &a.play
	if p.id == m.ID && p.on && at < 0 {
		p.stop()
		a.redraw(m.ID)
		return
	}
	if m.Media.Path == "" {
		a.ask(engine.Req{Do: "download", Chat: m.Chat, ID: m.ID}, func(r engine.Res, err error) {
			if err != nil {
				a.problem(err)
				return
			}
			m.Media.Path = r.Text
			a.playSound(m, at)
		})
		return
	}
	speed := p.speed
	old := p.id
	if p.id != m.ID {
		p.stop()
		a.redraw(old)
		p.from = 0
	} else {
		p.stop()
	}
	if speed == 0 {
		speed = 1
	}
	p.chat, p.id, p.path, p.length, p.speed = m.Chat, m.ID, m.Media.Path, float64(max(1, m.Media.Seconds)), speed
	if at >= 0 {
		p.from = at * p.length
	}
	begin := p.begin
	if begin == nil {
		begin = startSound
	}
	cmd, err := begin(p.path, p.from, p.speed)
	if err != nil {
		a.problem(err)
		return
	}
	p.cmd, p.on, p.since = cmd, true, time.Now()
	a.redraw(m.ID)
	if !m.Mine && m.State < Played {
		a.ask(engine.Req{Do: "played", Chat: m.Chat, ID: m.ID}, func(engine.Res, error) {})
	}
}

// nextVoice plays the voice message that follows, like the phone does.
func (a *App) nextVoice(chat, id string) {
	if chat != a.open {
		return
	}
	for i, m := range a.msgs {
		if m.ID == id && m.Kind == "voice" && i+1 < len(a.msgs) && a.msgs[i+1].Kind == "voice" && !a.msgs[i+1].Mine {
			a.playSound(a.msgs[i+1], 0)
			return
		}
	}
}

func (a *App) faster(m *Msg) {
	p := &a.play
	next := map[float64]float64{0: 1.5, 1: 1.5, 1.5: 2, 2: 1}[p.speed]
	if p.on && p.id == m.ID {
		p.stop()
		p.speed = next
		a.playSound(m, p.from/p.length)
	} else {
		p.speed = next
	}
	a.blocks = map[*Msg]*block{}
}

var bars = []string{"▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}

func (a *App) soundPiece(m *Msg, w int, bg Color) piece {
	t := a.th
	n := max(10, min(w-14, 34))
	wave := m.Media.Wave
	return piece{w: n + 13, h: 1, draw: func(c *Canvas, x, y, _ int) {
		p := &a.play
		here := p.id == m.ID
		icon, done, clock := "󰐊", 0.0, Length(m.Media.Seconds)
		if here {
			done = p.now() / p.length
			if p.on {
				icon = "󰏤"
			}
			if p.on || p.from > 0 {
				clock = Length(int(p.now()))
			}
		}
		color := t.Accent
		if m.State >= Played && !m.Mine {
			color = t.Cyan
		}
		c.Text(x, y, icon, fg(color))
		c.Hit(Hit{X: x - 1, Y: y, W: 3, H: 1, Key: "play" + m.ID, Do: func() { a.playSound(m, -1) }})
		for i := 0; i < n; i++ {
			level := 0
			if len(wave) > 0 {
				level = int(wave[i*len(wave)/n]) * 7 / 100
			}
			st := fg(mixColor(bg, t.Text, .4))
			if float64(i)/float64(n) < done {
				st = fg(color)
			}
			c.Text(x+3+i, y, bars[min(level, 7)], st)
		}
		c.Hit(Hit{X: x + 3, Y: y, W: n, H: 1, Key: "wave" + m.ID, At: func(px, _ int) { a.playSound(m, float64(px)/float64(n)) }})
		c.Text(x+4+n, y, clock, fg(t.Soft))
		speed := map[float64]string{0: "1×", 1: "1×", 1.5: "1.5×", 2: "2×"}[p.speed]
		c.Text(x+9+n, y, speed, fg(t.Low))
		c.Hit(Hit{X: x + 9 + n, Y: y, W: 4, H: 1, Key: "speed" + m.ID, Tip: "Speed", Do: func() { a.faster(m) }})
	}}
}

// ---- Recording ----

type recorder struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	path   string
	since  time.Time
	levels []float64
	chat   string
	ended  chan error
}

func (a *App) startRecording() {
	if a.rec != nil || a.open == "" {
		return
	}
	if c := a.byJID[a.open]; c != nil && (c.ReadOnly || c.Left) {
		return
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		a.problem(fmt.Errorf("recording needs ffmpeg. Install it with: brew install ffmpeg"))
		return
	}
	dir, err := os.MkdirTemp("", "wa-voice-")
	if err != nil {
		a.problem(err)
		return
	}
	a.play.stop()
	in := []string{"-f", "pulse", "-i", "default"}
	if runtime.GOOS == "darwin" {
		in = []string{"-f", "avfoundation", "-i", ":default"}
	}
	r := &recorder{path: filepath.Join(dir, "voice.ogg"), since: time.Now(), chat: a.open, ended: make(chan error, 1)}
	args := append([]string{"-v", "error", "-y"}, in...)
	args = append(args, "-ac", "1", "-ar", "48000", "-c:a", "libopus", "-b:a", "32k", "-application", "voip", r.path, "-ac", "1", "-ar", "8000", "-f", "s16le", "pipe:1")
	r.cmd = exec.Command("ffmpeg", args...)
	out, _ := r.cmd.StdoutPipe()
	r.stdin, _ = r.cmd.StdinPipe()
	if err := r.cmd.Start(); err != nil {
		os.RemoveAll(dir)
		a.problem(err)
		return
	}
	a.rec = r
	a.ask(engine.Req{Do: "typing", Chat: a.open, Text: "recording"}, func(engine.Res, error) {})
	go func() { // how loud it is, ten times a second
		in, buf := bufio.NewReader(out), make([]byte, 1600)
		for {
			if _, err := io.ReadFull(in, buf); err != nil {
				break
			}
			sum := 0.0
			for i := 0; i < len(buf); i += 2 {
				v := float64(int16(binary.LittleEndian.Uint16(buf[i:]))) / 32768
				sum += v * v
			}
			level := min(1, math.Sqrt(sum/float64(len(buf)/2))*6)
			a.later(func() { r.levels = append(r.levels, level) })
		}
		r.ended <- r.cmd.Wait()
	}()
}

func (r *recorder) finish() error {
	r.cmd.Process.Signal(syscall.SIGINT)
	select {
	case <-r.ended:
	case <-time.After(3 * time.Second):
		r.cmd.Process.Kill()
	}
	if f, err := os.Stat(r.path); err != nil || f.Size() < 300 {
		return fmt.Errorf("nothing was recorded. Your terminal may need permission for the microphone")
	}
	return nil
}
func (r *recorder) cancel() {
	r.cmd.Process.Kill()
	os.RemoveAll(filepath.Dir(r.path))
}

func (a *App) recKey(k Key) bool {
	switch {
	case k.Name == "enter":
		a.sendRecording(false)
	case k.Name == "esc", k.Name == "ctrl+c", k.Name == "backspace":
		a.rec.cancel()
		a.rec = nil
		a.ask(engine.Req{Do: "typing", Chat: a.open}, func(engine.Res, error) {})
	case k.Text == "1":
		a.sendRecording(true)
	default:
		return false
	}
	return true
}

func (a *App) sendRecording(once bool) {
	r := a.rec
	a.rec = nil
	q := engine.Req{Do: "file", Chat: r.chat, Path: r.path, Options: map[string]string{"kind": "voice"}}
	if once {
		q.Options["once"] = "yes"
	}
	if a.reply != nil {
		q.Quote, a.reply = a.reply.ID, nil
	}
	go func() {
		err := r.finish()
		a.later(func() {
			if err != nil {
				os.RemoveAll(filepath.Dir(r.path))
				a.problem(err)
				return
			}
			a.ask(q, func(_ engine.Res, err error) {
				os.RemoveAll(filepath.Dir(r.path))
				if err != nil {
					a.problem(err)
				}
			})
		})
	}()
}

func (a *App) drawRecorder(c *Canvas, x, w int) int {
	t, r, y := a.th, a.rec, a.h-3
	c.Box(x+1, y, w-3, 3, t.Red, None)
	dot := t.Red
	if int(time.Since(r.since).Seconds()*2)%2 == 1 {
		dot = t.Edge
	}
	c.Text(x+3, y+1, "󰑊", fg(dot))
	c.Text(x+6, y+1, Length(int(time.Since(r.since).Seconds())), fg(t.Text).with(Bold))
	n := w - 62
	for i := 0; i < n; i++ {
		level := 0.0
		if k := len(r.levels) - n + i; k >= 0 {
			level = r.levels[k]
		}
		c.Text(x+12+i, y+1, bars[min(7, int(level*7.9))], fg(mixColor(t.Violet, t.Accent, level)))
	}
	c.Right(x+w-5, y+1, "enter send  ·  1 send to hear once  ·  esc throw away", fg(t.Low))
	c.Hit(Hit{X: x + 1, Y: y, W: w - 3, H: 3, Key: "rec", Do: func() { a.sendRecording(false) }})
	return 3
}

// ---- Pictures in the clipboard ----

func (a *App) pastePicture() {
	go func() {
		dir, err := os.MkdirTemp("", "wa-paste-")
		if err != nil {
			return
		}
		path := filepath.Join(dir, "picture.png")
		if runtime.GOOS == "darwin" {
			script := `on run a
set f to open for access (POSIX file (item 1 of a)) with write permission
write (the clipboard as «class PNGf») to f
close access f
end run`
			err = exec.Command("osascript", "-e", script, path).Run()
		} else if out, e := exec.Command("wl-paste", "-t", "image/png").Output(); e == nil {
			err = os.WriteFile(path, out, 0o600)
		} else if out, e := exec.Command("xclip", "-selection", "clipboard", "-t", "image/png", "-o").Output(); e == nil {
			err = os.WriteFile(path, out, 0o600)
		} else {
			err = e
		}
		a.later(func() {
			if f, e := os.Stat(path); err != nil || e != nil || f.Size() == 0 {
				os.RemoveAll(dir)
				a.toast("󰅌", "There is no picture in the clipboard", "", nil)
				return
			}
			a.attach(path)
		})
	}()
}

var pair = regexp.MustCompile(`(-?\d{1,3}(?:\.\d+)?)\s*[, ]\s*(-?\d{1,3}(?:\.\d+)?)`)

func coordinates(s string) (lat, lon string, ok bool) {
	if i := strings.Index(s, "/@"); i >= 0 {
		s = s[i+2:]
	} else if i := strings.Index(s, "q="); i >= 0 {
		s = s[i+2:]
	}
	m := pair.FindStringSubmatch(s)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}
