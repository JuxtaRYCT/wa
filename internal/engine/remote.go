package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/JuxtaRYCT/wa/internal/store"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// The connection to WhatsApp lives in one background process. Windows talk to it through a
// socket that only you can open, one JSON object per line.
type frame struct {
	N       int    `json:",omitempty"` // number of the request
	Version string `json:",omitempty"`
	Built   int64  `json:",omitempty"`
	Req     *Req   `json:",omitempty"`
	Res     *Res   `json:",omitempty"`
	Err     string `json:",omitempty"`
	News    *News  `json:",omitempty"`
}

// Version changes with every build, and Built is when that was. A new wa replaces an older
// background process, but never the other way round: windows of two builds would end each
// other's process for ever.
var (
	Version = "dev"
	Built   int64
)

func newer(f frame) bool { return f.Built > Built || f.Built == Built && f.Version > Version }

const patience = 10 * time.Minute // how long it stays without windows

func socketPath(dir string) string {
	path := filepath.Join(dir, "wa.sock")
	if len(path) > 100 { // sockets can't have long names
		path = filepath.Join(os.TempDir(), "wa-"+short(dir)+".sock")
	}
	return path
}

type window struct {
	mu    sync.Mutex
	conn  net.Conn
	front bool // it has the focus
	last  int  // when it had it, counted
}

func (w *window) write(f frame) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return json.NewEncoder(w.conn).Encode(f)
}

// Serve is the background process.
func Serve(dir string, start func() (Engine, error)) error {
	hello := frame{Version: Version, Built: Built}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	// An old one may need a moment to end
	for i := 0; ; i++ {
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		} else if i > 50 {
			return errors.New("wa is already running in the background")
		}
		time.Sleep(100 * time.Millisecond)
	}
	path := socketPath(dir)
	os.Remove(path)
	old := syscall.Umask(0o077)
	listener, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	eng, err := start()
	if err != nil {
		listener.Close()
		return err
	}
	defer eng.Close()

	var mu sync.Mutex
	windows := map[*window]bool{}
	focus := 0
	idle := time.NewTimer(patience)
	end := make(chan struct{})
	// You are online while you look at a window, not just because one is open. Otherwise your
	// phone would keep quiet about new messages.
	online := false
	seen := func() {
		mu.Lock()
		looking := false
		for w := range windows {
			looking = looking || w.front
		}
		changed := looking != online
		online = looking
		mu.Unlock()
		if changed {
			go eng.Do(context.Background(), Req{Do: "presence", On: looking})
		}
	}
	var once sync.Once
	finish := func() { once.Do(func() { close(end); listener.Close() }) }
	// It also stays while something else shows the unread chats and touches the file "asked"
	background := func() bool {
		if f, err := os.Stat(filepath.Join(dir, "asked")); err == nil && time.Since(f.ModTime()) < 3*time.Minute && linked(eng) {
			return true
		}
		return eng.Store().Fact("background") == "1"
	}
	count := make(chan struct{}, 1)
	go counter(dir, eng, count, end)
	go func() {
		for {
			select {
			case <-idle.C:
				mu.Lock()
				n := len(windows)
				mu.Unlock()
				if n == 0 && !background() {
					finish()
					return
				}
				idle.Reset(patience)
			case <-end:
				return
			}
		}
	}()
	go func() {
		for n := range eng.Events() {
			if n.Kind == "chats" || n.Kind == "chat" || n.Kind == "state" {
				select {
				case count <- struct{}{}:
				default:
				}
			}
			mu.Lock()
			all := make([]*window, 0, len(windows))
			for w := range windows {
				all = append(all, w)
			}
			mu.Unlock()
			// Only one window tells you about a message: the one you used last, and only when
			// you look at none of them.
			var tell *window
			if n.Kind == "notify" {
				mu.Lock()
				looking := false
				for w := range windows {
					looking = looking || w.front
					if tell == nil || w.last > tell.last {
						tell = w
					}
				}
				mu.Unlock()
				if looking || tell != nil && tell.last == 0 { // scripts are windows that nobody looks at
					tell = nil
				}
				if tell == nil && !looking && eng.Store().Fact("background") == "1" && eng.Store().Fact("notify") != "0" {
					text := n.Text
					if eng.Store().Fact("hide_text") == "1" {
						text = "New message"
					}
					desktop(n.Who, text)
				}
			}
			for _, w := range all {
				one := n
				one.On = one.On || w == tell
				if w.write(frame{News: &one}) != nil {
					w.conn.Close()
				}
			}
		}
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			select {
			case <-end:
				return nil
			default:
				return err
			}
		}
		w := &window{conn: conn}
		mu.Lock()
		windows[w] = true
		mu.Unlock()
		w.write(hello)
		go func() {
			defer func() {
				conn.Close()
				mu.Lock()
				delete(windows, w)
				n := len(windows)
				mu.Unlock()
				seen()
				if n == 0 {
					idle.Reset(patience)
				}
			}()
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			in := json.NewDecoder(bufio.NewReader(conn))
			for {
				var f frame
				if in.Decode(&f) != nil || f.Req == nil {
					return
				}
				if f.Req.Do == "focus" {
					mu.Lock()
					focus++
					w.front, w.last = f.Req.On, focus
					mu.Unlock()
					seen()
					w.write(frame{N: f.N, Res: &Res{}})
					continue
				}
				if f.Req.Do == "show" { // a panel wants the big window to open a chat
					mu.Lock()
					for o := range windows {
						if o != w {
							go o.write(frame{News: &News{Kind: "show", Chat: f.Req.Chat}})
						}
					}
					mu.Unlock()
					w.write(frame{N: f.N, Res: &Res{}})
					continue
				}
				if f.Req.Do == "quit" {
					w.write(frame{N: f.N, Res: &Res{}})
					finish()
					return
				}
				go func() {
					res, err := eng.Do(ctx, *f.Req)
					out := frame{N: f.N, Res: &res}
					if err != nil {
						out.Err = err.Error()
					}
					w.write(out)
				}()
			}
		}()
	}
}

func linked(eng Engine) bool {
	s, err := eng.Do(context.Background(), Req{Do: "state"})
	return err == nil && len(s.Names) == 1 && s.Names[0] != Unlinked
}

// counter keeps the file "unread" up to date: chats with something new, how many of them
// mention you, and whether an account is linked. When the numbers change it runs
// ~/.config/wa/on-unread, if there is such a program.
func counter(dir string, eng Engine, wake, end <-chan struct{}) {
	was := ""
	for {
		chats, mentions := eng.Store().Waiting()
		is := 0
		if linked(eng) {
			is = 1
		}
		if now := fmt.Sprintf("%d %d %d\n", chats, mentions, is); now != was {
			was = now
			path := filepath.Join(dir, "unread")
			if os.WriteFile(path+".new", []byte(now), 0o600) == nil {
				os.Rename(path+".new", path)
			}
			config := os.Getenv("XDG_CONFIG_HOME")
			if home, err := os.UserHomeDir(); config == "" && err == nil {
				config = filepath.Join(home, ".config")
			}
			if hook := filepath.Join(config, "wa", "on-unread"); config != "" {
				if f, err := os.Stat(hook); err == nil && f.Mode()&0o111 != 0 && !f.IsDir() {
					c := exec.Command(hook, strconv.Itoa(chats), strconv.Itoa(mentions))
					if c.Start() == nil {
						go c.Wait()
					}
				}
			}
		}
		select {
		case <-wake:
		case <-time.After(time.Minute): // the time of a mute can end
		case <-end:
			return
		}
		select { // news come in crowds
		case <-time.After(250 * time.Millisecond):
		case <-end:
			return
		}
	}
}

// Remote is the engine as seen from a window.
type Remote struct {
	st   *store.Store
	dir  string
	mu   sync.Mutex
	conn *window
	n    int
	wait map[int]chan frame
	news chan News
	shut bool
}

// Dial connects to the background process, and starts it when it isn't there.
func Dial(dir string, command []string) (*Remote, error) {
	st, err := store.Open(dir)
	if err != nil {
		return nil, err
	}
	r := &Remote{st: st, dir: dir, wait: map[int]chan frame{}, news: make(chan News, 1024)}
	if err := r.reach(command); err != nil {
		st.Close()
		return nil, err
	}
	return r, nil
}

func (r *Remote) reach(command []string) error {
	started := false
	var last error
	for i := 0; i < 120; i++ {
		conn, err := net.Dial("unix", socketPath(r.dir))
		if err == nil {
			in := json.NewDecoder(bufio.NewReader(conn))
			var hello frame
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			if err = in.Decode(&hello); err == nil && (hello.Version == Version || newer(hello)) {
				conn.SetReadDeadline(time.Time{})
				r.mu.Lock()
				r.conn = &window{conn: conn}
				r.mu.Unlock()
				go r.listen(in, command)
				if len(command) > 0 && hello.Version != Version {
					if f, err := os.Stat(command[0]); err == nil && f.ModTime().UnixNano() != Built { // this program was replaced
						r.news <- News{Kind: "updated"}
					}
				}
				return nil
			}
			if err == nil { // from an older build
				json.NewEncoder(conn).Encode(frame{N: 1, Req: &Req{Do: "quit"}})
				io.Copy(io.Discard, conn)
				started = false
			}
			conn.Close()
		}
		last = err
		if !started && len(command) > 0 {
			if err := background(r.dir, command); err != nil {
				return err
			}
			started = true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("the background process does not answer (see %s): %v", filepath.Join(r.dir, "wa.log"), last)
}

func background(dir string, command []string) error {
	c := exec.Command(command[0], command[1:]...)
	c.Dir = "/"
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if f, err := os.OpenFile(filepath.Join(dir, "wa.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		defer f.Close()
		c.Stderr = f
	}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

func (r *Remote) listen(in *json.Decoder, command []string) {
	for {
		var f frame
		if err := in.Decode(&f); err != nil {
			break
		}
		if f.News != nil {
			select {
			case r.news <- *f.News:
			default:
			}
			continue
		}
		r.mu.Lock()
		c := r.wait[f.N]
		delete(r.wait, f.N)
		r.mu.Unlock()
		if c != nil {
			c <- f
		}
	}
	r.mu.Lock()
	for n, c := range r.wait {
		c <- frame{Err: "the background process ended"}
		delete(r.wait, n)
	}
	shut := r.shut
	r.mu.Unlock()
	if shut {
		return
	}
	r.news <- News{Kind: "state", Who: Offline}
	if err := r.reach(command); err != nil {
		r.news <- News{Kind: "toast", Text: err.Error()}
		return
	}
	if res, err := r.Do(context.Background(), Req{Do: "state"}); err == nil {
		r.news <- News{Kind: "state", Who: res.Names[0], Text: res.Text, ID: res.ID}
	}
}

func (r *Remote) Do(ctx context.Context, q Req) (Res, error) {
	c := make(chan frame, 1)
	r.mu.Lock()
	r.n++
	n := r.n
	r.wait[n] = c
	conn := r.conn
	r.mu.Unlock()
	if err := conn.write(frame{N: n, Req: &q}); err != nil {
		r.mu.Lock()
		delete(r.wait, n)
		r.mu.Unlock()
		return Res{}, err
	}
	select {
	case f := <-c:
		var res Res
		if f.Res != nil {
			res = *f.Res
		}
		if f.Err != "" {
			return res, errors.New(f.Err)
		}
		return res, nil
	case <-ctx.Done():
		return Res{}, ctx.Err()
	}
}
func (r *Remote) Events() <-chan News { return r.news }
func (r *Remote) Store() *store.Store { return r.st }
func (r *Remote) Close() {
	r.mu.Lock()
	r.shut = true
	conn := r.conn
	r.mu.Unlock()
	if conn != nil {
		conn.conn.Close()
	}
	r.st.Close()
}

// FileLog writes warnings and errors, without message contents.
type FileLog struct {
	Name string
	Out  io.Writer
	Loud bool
}

func (l FileLog) line(level, f string, a ...any) {
	fmt.Fprintf(l.Out, "%s %s %s: %s\n", time.Now().Format("2006-01-02 15:04:05"), level, l.Name, fmt.Sprintf(f, a...))
}
func (l FileLog) Errorf(f string, a ...any) { l.line("error", f, a...) }
func (l FileLog) Warnf(f string, a ...any)  { l.line("warning", f, a...) }
func (l FileLog) Infof(f string, a ...any) {
	if l.Loud {
		l.line("info", f, a...)
	}
}
func (l FileLog) Debugf(string, ...any) {}
func (l FileLog) Sub(name string) waLog.Logger {
	l.Name += "/" + name
	return l
}

// desktop shows a notification when no window is open.
func desktop(title, text string) {
	if _, err := exec.LookPath("osascript"); err == nil {
		// The words are handed over as arguments, never as part of the script
		exec.Command("osascript", "-e", "on run a", "-e", "display notification (item 2 of a) with title (item 1 of a) subtitle \"WhatsApp\"", "-e", "end run", title, text).Start()
	} else if _, err := exec.LookPath("notify-send"); err == nil {
		exec.Command("notify-send", "--", title, text).Start()
	}
}
