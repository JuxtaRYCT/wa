package ui

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/webp"
)

// Pictures are shown with the graphics protocol of kitty and Ghostty: the terminal gets the
// picture once, and cells with a special character say which part of it they show. So
// pictures scroll and get cut like text, also inside of tmux. Other terminals get half blocks.
const picture = "\U0010eeee"

// Marks for row and column, from the kitty documentation.
var rowMarks = []rune("\u0305\u030d\u030e\u0310\u0312\u033d\u033e\u033f\u0346\u034a\u034b\u034c\u0350\u0351\u0352\u0357\u035b\u0363\u0364\u0365\u0366\u0367\u0368\u0369\u036a\u036b\u036c\u036d\u036e\u036f\u0483\u0484\u0485\u0486\u0487\u0592\u0593\u0594\u0595\u0597\u0598\u0599\u059c\u059d\u059e\u059f\u05a0\u05a1\u05a8\u05a9\u05ab\u05ac\u05af\u05c4\u0610\u0611\u0612\u0613\u0614\u0615\u0616\u0617\u0657\u0658\u0659\u065a\u065b\u065d\u065e\u06d6\u06d7\u06d8\u06d9\u06da\u06db\u06dc\u06df\u06e0\u06e1\u06e2\u06e4\u06e7\u06e8\u06eb\u06ec\u0730\u0732\u0733\u0735\u0736\u073a\u073d\u073f\u0740\u0741\u0743\u0745\u0747\u0749\u074a\u07eb\u07ec\u07ed\u07ee\u07ef\u07f0\u07f1\u07f3\u0816\u0817\u0818\u0819\u081b\u081c\u081d\u081e\u081f\u0820\u0821\u0822\u0823\u0825\u0826\u0827\u0829\u082a\u082b\u082c\u082d\u0951\u0953\u0954")

// Shape of a picture.
type Shape int

const (
	Rounded Shape = iota
	Circle
	Free
)

type Pics struct {
	mu     sync.Mutex
	kitty  bool
	direct bool // send the bytes, because the terminal is on another computer
	tmux   bool
	cw, ch int // size of a cell in pixels
	dir    string
	next   int
	all    map[string]*pic
	busy   chan struct{}
	ready  func()       // called when a picture arrived
	write  func(string) // straight to the terminal
}

type pic struct {
	key        string
	id         int
	cols, rows int
	cells      [][]Cell
	file       string
	data       []byte
	failed     bool
	used       int
}

func newPics(ready func(), write func(string)) *Pics {
	p := &Pics{cw: 10, ch: 20, all: map[string]*pic{}, busy: make(chan struct{}, 4), ready: ready, write: write, next: 0x500000 + os.Getpid()%4096*256}
	p.tmux = os.Getenv("TMUX") != ""
	term := os.Getenv("TERM") + " " + os.Getenv("TERM_PROGRAM")
	if p.tmux {
		if out, err := exec.Command("tmux", "display-message", "-p", "#{client_termname} #{client_cell_width} #{client_cell_height} #{allow-passthrough}").Output(); err == nil {
			var name, pass string
			var w, h int
			fmt.Sscan(string(out), &name, &w, &h, &pass)
			if w > 3 && h > 6 {
				p.cw, p.ch = w, h
			}
			if term = name; pass != "on" && pass != "all" {
				term = ""
			}
		}
	}
	p.kitty = strings.Contains(term, "kitty") || strings.Contains(term, "ghostty")
	p.direct = os.Getenv("SSH_CONNECTION") != ""
	if v := os.Getenv("WA_PICTURES"); v != "" {
		p.kitty = v == "kitty"
	}
	return p
}

func (p *Pics) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range p.all {
		p.drop(x)
	}
	if p.dir != "" {
		os.RemoveAll(p.dir)
	}
}

func (p *Pics) drop(x *pic) {
	if x.id != 0 && p.kitty {
		p.escape(fmt.Sprintf("a=d,d=I,i=%d,q=2", x.id), "")
	}
	if x.file != "" {
		os.Remove(x.file)
	}
}

func (p *Pics) escape(head, body string) {
	s := "\x1b_G" + head + ";" + body + "\x1b\\"
	if p.tmux {
		s = "\x1bPtmux;" + strings.ReplaceAll(s, "\x1b", "\x1b\x1b") + "\x1b\\"
	}
	p.write(s)
}

func (p *Pics) send(x *pic) {
	head := fmt.Sprintf("a=T,U=1,q=2,f=100,i=%d,c=%d,r=%d", x.id, x.cols, x.rows)
	if !p.direct && x.file != "" {
		p.escape(head+",t=f", base64.StdEncoding.EncodeToString([]byte(x.file)))
		return
	}
	data := base64.StdEncoding.EncodeToString(x.data)
	for first := true; first || data != ""; first = false {
		n := min(len(data), 4096)
		more := 0
		if n < len(data) {
			more = 1
		}
		if first {
			p.escape(fmt.Sprintf("%s,t=d,m=%d", head, more), data[:n])
		} else {
			p.escape(fmt.Sprintf("q=2,m=%d", more), data[:n])
		}
		data = data[n:]
	}
}

// resend is needed when another terminal shows the session now.
func (p *Pics) resend() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.kitty {
		return
	}
	for _, x := range p.all {
		if x.id != 0 && x.cells != nil {
			p.send(x)
		}
	}
}

// get returns the cells of a picture, or nil while it is being prepared. Bytes are used
// instead of a file for the small previews inside of messages.
func (p *Pics) get(path string, data []byte, cols, rows int, shape Shape, frame int) [][]Cell {
	if cols < 1 || rows < 1 || path == "" && len(data) == 0 {
		return nil
	}
	cols, rows = min(cols, len(rowMarks)), min(rows, len(rowMarks))
	key := fmt.Sprintf("%s|%d|%d|%d|%d", path, cols, rows, shape, frame)
	if path == "" {
		key = fmt.Sprintf("%x|%d|%d|%d", hashOf(data), cols, rows, shape)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if x := p.all[key]; x != nil {
		x.used = p.next
		return x.cells
	}
	if len(p.all) > 260 { // forget what was not on the screen for long
		for k, x := range p.all {
			if x.cells != nil && x.used < p.next-160 {
				p.drop(x)
				delete(p.all, k)
			}
		}
	}
	p.next++
	x := &pic{key: key, cols: cols, rows: rows, used: p.next}
	p.all[key] = x
	id := p.next & 0xffffff
	go func() {
		p.busy <- struct{}{}
		defer func() { <-p.busy }()
		img, err := load(path, data, frame)
		if err != nil {
			p.mu.Lock()
			x.failed = true
			p.mu.Unlock()
			return
		}
		out := p.shape(img, cols, rows, shape)
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.kitty {
			var b bytes.Buffer
			(&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, out)
			x.id, x.data = id, b.Bytes()
			if !p.direct {
				if p.dir == "" {
					p.dir, _ = os.MkdirTemp("", "wa-pictures-")
				}
				x.file = filepath.Join(p.dir, fmt.Sprintf("%d.png", id))
				os.WriteFile(x.file, x.data, 0o600)
				x.data = nil
			}
			p.send(x)
			x.cells = marked(id, cols, rows)
		} else {
			x.cells = blocks(out, cols, rows)
		}
		p.ready()
	}()
	return nil
}

// letters paints the first letters of a name, for people without a picture.
func letters(text string, front, back Color) image.Image {
	const size = 192
	paint := func(c Color) image.Image {
		return image.NewUniform(color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 255})
	}
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(out, out.Bounds(), paint(back), image.Point{}, draw.Src)
	f, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return out
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 84, DPI: 72})
	if err != nil {
		return out
	}
	d := font.Drawer{Dst: out, Src: paint(front), Face: face}
	for _, r := range text { // other scripts get a figure instead
		if _, ok := face.GlyphAdvance(r); !ok || r > 0x530 {
			text = ""
		}
	}
	if text == "" {
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				X, Y := float64(x)/size-.5, float64(y)/size-.5
				if math.Hypot(X, Y+.1) < .16 || math.Hypot(X/1.3, Y-.42) < .24 {
					out.Set(x, y, paint(front).At(0, 0))
				}
			}
		}
		return out
	}
	d.Dot = fixed.P(size/2, size/2+30)
	d.Dot.X -= d.MeasureString(text) / 2
	d.DrawString(text)
	return out
}

func hashOf(b []byte) uint64 {
	h := uint64(14695981039346656037)
	for _, c := range b {
		h = (h ^ uint64(c)) * 1099511628211
	}
	return h
}

func marked(id, cols, rows int) [][]Cell {
	out := make([][]Cell, rows)
	for y := range out {
		out[y] = make([]Cell, cols)
		for x := range out[y] {
			out[y][x] = Cell{Text: picture + string(rowMarks[y]) + string(rowMarks[x]), Style: Style{Fg: Color(id), Bg: None}}
		}
	}
	return out
}

// blocks shows two pixels in each cell.
func blocks(img *image.RGBA, cols, rows int) [][]Cell {
	small := image.NewRGBA(image.Rect(0, 0, cols, rows*2))
	xdraw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), xdraw.Src, nil)
	out := make([][]Cell, rows)
	for y := range out {
		out[y] = make([]Cell, cols)
		for x := range out[y] {
			a, b := small.RGBAAt(x, y*2), small.RGBAAt(x, y*2+1)
			hex := func(c color.RGBA) Color { return Color(c.R)<<16 | Color(c.G)<<8 | Color(c.B) }
			switch {
			case a.A < 128 && b.A < 128:
				out[y][x] = Cell{Text: " ", Style: Style{Fg: None, Bg: None}}
			case a.A < 128:
				out[y][x] = Cell{Text: "▄", Style: Style{Fg: hex(b), Bg: None}}
			case b.A < 128:
				out[y][x] = Cell{Text: "▀", Style: Style{Fg: hex(a), Bg: None}}
			default:
				out[y][x] = Cell{Text: "▀", Style: Style{Fg: hex(a), Bg: hex(b)}}
			}
		}
	}
	return out
}

func load(path string, data []byte, frame int) (image.Image, error) {
	var err error
	if rest, ok := strings.CutPrefix(path, "letters:"); ok { // letters:ff6fb5:0b1020:AB
		var front, back int
		text := ""
		fmt.Sscanf(rest, "%06x:%06x:", &front, &back)
		if len(rest) > 14 {
			text = rest[14:]
		}
		return letters(text, Color(front), Color(back)), nil
	}
	if data == nil || path != "" {
		if data, err = os.ReadFile(path); err != nil {
			return nil, err
		}
	}
	if len(data) > 12 && string(data[8:12]) == "WEBP" {
		if frames := webpFrames(data); len(frames) > 0 {
			return compose(data, frames, frame%len(frames))
		}
		return webp.Decode(bytes.NewReader(data))
	}
	if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
		return img, nil
	}
	if path == "" {
		return nil, fmt.Errorf("unknown picture")
	}
	// Videos and other formats: ask ffmpeg for the first picture
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-frames:v", "1", "-f", "image2pipe", "-c:v", "png", "pipe:1").Output()
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(out))
}

// shape scales a picture into its cells and gives it round corners.
func (p *Pics) shape(img image.Image, cols, rows int, shape Shape) *image.RGBA {
	w, h := cols*p.cw, rows*p.ch
	if !p.kitty {
		w, h = cols*8, rows*16
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	b := img.Bounds()
	if shape == Free { // all of it, in the middle
		k := min(float64(w)/float64(b.Dx()), float64(h)/float64(b.Dy()))
		W, H := int(float64(b.Dx())*k), int(float64(b.Dy())*k)
		xdraw.CatmullRom.Scale(out, image.Rect((w-W)/2, (h-H)/2, (w-W)/2+W, (h-H)/2+H), img, b, xdraw.Src, nil)
		return out
	}
	// Fill the space and cut off what is too much
	from := b
	if b.Dx()*h > b.Dy()*w {
		n := b.Dy() * w / h
		from = image.Rect(b.Min.X+(b.Dx()-n)/2, b.Min.Y, b.Min.X+(b.Dx()-n)/2+n, b.Max.Y)
	} else {
		n := b.Dx() * h / w
		from = image.Rect(b.Min.X, b.Min.Y+(b.Dy()-n)/2, b.Max.X, b.Min.Y+(b.Dy()-n)/2+n)
	}
	xdraw.CatmullRom.Scale(out, out.Bounds(), img, from, xdraw.Src, nil)
	r := float64(min(w, h)) * .5
	if shape == Rounded {
		r = min(r, float64(p.cw)*1.1)
	}
	cx, cy := float64(w)/2, float64(h)/2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			X, Y := float64(x)+.5, float64(y)+.5
			var d float64
			if shape == Circle {
				d = math.Hypot(X-cx, Y-cy) - r + .5
			} else {
				dx, dy := math.Max(math.Abs(X-cx)-cx+r, 0), math.Max(math.Abs(Y-cy)-cy+r, 0)
				d = math.Hypot(dx, dy) - r + .5
			}
			if d > 0 {
				k := math.Max(0, 1-d)
				c := out.RGBAAt(x, y)
				out.SetRGBA(x, y, color.RGBA{uint8(float64(c.R) * k), uint8(float64(c.G) * k), uint8(float64(c.B) * k), uint8(float64(c.A) * k)})
			}
		}
	}
	return out
}

// ---- Animated stickers: Go reads only still WebP, so the frames are taken apart here ----

type webpFrame struct {
	x, y, w, h, ms int
	over, clear    bool
	chunks         []byte
}

func webpFrames(d []byte) []webpFrame {
	var out []webpFrame
	u24 := func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }
	for at := 12; at+8 <= len(d); {
		size := int(binary.LittleEndian.Uint32(d[at+4:]))
		end := at + 8 + size
		if size < 0 || end > len(d) {
			break
		}
		if string(d[at:at+4]) == "ANMF" && size > 24 {
			b := d[at+8 : end]
			out = append(out, webpFrame{x: u24(b) * 2, y: u24(b[3:]) * 2, w: u24(b[6:]) + 1, h: u24(b[9:]) + 1, ms: u24(b[12:]), over: b[15]&2 == 0, clear: b[15]&1 == 1, chunks: b[16:]})
		}
		at = end + size&1
	}
	return out
}

func compose(d []byte, frames []webpFrame, n int) (image.Image, error) {
	if len(d) < 30 {
		return nil, fmt.Errorf("broken sticker")
	}
	W := int(d[24]) | int(d[25])<<8 | int(d[26])<<16
	H := int(d[27]) | int(d[28])<<8 | int(d[29])<<16
	if W >= 4096 || H >= 4096 {
		return nil, fmt.Errorf("sticker too large")
	}
	out := image.NewRGBA(image.Rect(0, 0, W+1, H+1))
	for i := 0; i <= n; i++ {
		f := frames[i]
		img, err := still(f)
		if err != nil {
			return nil, err
		}
		area := image.Rect(f.x, f.y, f.x+f.w, f.y+f.h)
		op := draw.Src
		if f.over {
			op = draw.Over
		}
		draw.Draw(out, area, img, img.Bounds().Min, op)
		if f.clear && i < n {
			draw.Draw(out, area, image.Transparent, image.Point{}, draw.Src)
		}
	}
	return out, nil
}

// still wraps one frame so that it is a picture of its own.
func still(f webpFrame) (image.Image, error) {
	head := make([]byte, 18)
	copy(head, "VP8X")
	binary.LittleEndian.PutUint32(head[4:], 10)
	if bytes.HasPrefix(f.chunks, []byte("ALPH")) {
		head[8] = 0x10
	}
	w, h := f.w-1, f.h-1
	copy(head[12:], []byte{byte(w), byte(w >> 8), byte(w >> 16), byte(h), byte(h >> 8), byte(h >> 16)})
	body := f.chunks
	if head[8] != 0 {
		body = append(head, body...)
	}
	file := append([]byte("RIFF\x00\x00\x00\x00WEBP"), body...)
	binary.LittleEndian.PutUint32(file[4:], uint32(len(file)-8))
	return webp.Decode(bytes.NewReader(file))
}
