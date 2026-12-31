// wa is WhatsApp in the terminal.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
	"github.com/JuxtaRYCT/wa/internal/store"
	"github.com/JuxtaRYCT/wa/internal/ui"
)

const usage = `wa: WhatsApp in the terminal

  wa                         open it; the first time, scan the QR code with your phone
  wa NAME                    open it with a chat, like: wa ada
  wa panel                   only what is new, for a corner of your screen
  wa --demo                  look around with made-up people, without an account

For scripts:
  wa chats [--json]          the newest chats
  wa unread [--json]         chats with new messages; ends with 1 if there are none
  wa read NAME [N]           the last N messages of a chat (20)
  wa send NAME TEXT…         send a text; without TEXT it comes from the input
  wa file NAME PATH [TEXT]   send a photo, video or file
  wa search WORDS…           search in all messages
  wa status                  how the connection is doing
  wa stop                    end the background process
  wa logout                  unlink this computer

NAME is a contact, a group, or a number with country code like +91 98765 43210.
Your messages are kept in %s.
`

// folder is where everything is kept.
func folder() string {
	if d := os.Getenv("WA_HOME"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "wa")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "wa")
}

func main() {
	engine.Version, engine.Built = build()
	if err := run(os.Args[1:]); err != nil {
		var renew ui.Renew
		if exe, wrong := os.Executable(); wrong == nil && errors.As(err, &renew) {
			args := []string{exe}
			if len(os.Args) == 2 && os.Args[1] == "panel" {
				args = append(args, "panel")
			} else if renew.Chat != "" {
				args = append(args, renew.Chat)
			}
			if renew.Away {
				os.Setenv("WA_AWAY", "1")
			}
			err = syscall.Exec(exe, args, os.Environ())
		}
		var quiet silent
		if errors.As(err, &quiet) {
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "wa:", err)
		os.Exit(1)
	}
}

type silent struct{}

func (silent) Error() string { return "" }

// build names this program, so that a newer one replaces the background process.
func build() (string, int64) {
	exe, err := os.Executable()
	if err != nil {
		return "unknown", 0
	}
	f, err := os.Stat(exe)
	if err != nil {
		return "unknown", 0
	}
	return fmt.Sprintf("%s-%d-%d", version(), f.Size(), f.ModTime().Unix()), f.ModTime().UnixNano()
}
func version() string {
	if i, ok := debug.ReadBuildInfo(); ok && i.Main.Version != "" {
		return i.Main.Version
	}
	return "dev"
}

func run(args []string) error {
	dir := folder()
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "-h", "--help", "help":
		fmt.Printf(usage, dir)
		return nil
	case "--version", "version":
		fmt.Println("wa", version())
		return nil
	case "--demo", "demo":
		tmp, err := os.MkdirTemp("", "wa-demo-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		d, err := engine.NewDemo(tmp)
		if err != nil {
			return err
		}
		defer d.Close()
		if len(args) > 1 && args[1] == "link" {
			d.State = engine.Unlinked
		}
		return ui.Run(d, "")
	case "serve": // the background process
		log := engine.FileLog{Name: "wa", Out: os.Stderr, Loud: os.Getenv("WA_LOG") != ""}
		if f, err := os.Stat(filepath.Join(dir, "wa.log")); err == nil && f.Size() > 4<<20 {
			os.Truncate(filepath.Join(dir, "wa.log"), 0)
		}
		signal.Ignore(syscall.SIGHUP)
		return engine.Serve(dir, func() (engine.Engine, error) {
			if os.Getenv("WA_DEMO") != "" { // to try windows without an account
				return engine.NewDemo(dir)
			}
			return engine.NewReal(dir, log)
		})
	case "stop":
		r, err := engine.Dial(dir, nil)
		if err != nil {
			fmt.Println("It is not running.")
			return nil
		}
		_, err = r.Do(context.Background(), engine.Req{Do: "quit"})
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	r, err := engine.Dial(dir, []string{exe, "serve"})
	if err != nil {
		return err
	}
	defer r.Close()
	if cmd == "panel" && len(args) == 1 {
		return panel(r, exe)
	}
	if done, err := script(r, cmd, args); done {
		return err
	}
	open := ""
	if len(args) > 0 {
		if strings.HasPrefix(cmd, "-") {
			return fmt.Errorf("unknown option %s, see wa --help", cmd)
		}
		if open, err = find(r, strings.Join(args, " ")); err != nil {
			return err
		}
	}
	return ui.Run(r, open)
}

// panel opens chats in a tmux window named wa, or in its own place without tmux.
func panel(r engine.Engine, exe string) error {
	if os.Getenv("TMUX") != "" {
		return ui.RunPanel(r, func(chat string) {
			r.Do(context.Background(), engine.Req{Do: "show", Chat: chat})
			exec.Command("tmux", "new-window", "-S", "-n", "wa", exe, chat).Run()
		})
	}
	for {
		chosen := ""
		if err := ui.RunPanel(r, func(chat string) { chosen = chat; syscall.Kill(os.Getpid(), syscall.SIGTERM) }); err != nil || chosen == "" {
			return err
		}
		if err := ui.Run(r, chosen); err != nil {
			return err
		}
	}
}

// ready waits until the connection stands.
func ready(r engine.Engine) error {
	for i := 0; i < 200; i++ {
		s, err := r.Do(context.Background(), engine.Req{Do: "state"})
		if err != nil {
			return err
		}
		switch s.Names[0] {
		case engine.Online:
			return nil
		case engine.Unlinked:
			return errors.New("not linked yet. Run wa and scan the code with your phone")
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("no connection to WhatsApp")
}

func script(r engine.Engine, cmd string, args []string) (bool, error) {
	st := r.Store()
	asJSON := false
	var rest []string
	for i, a := range args {
		if a == "--json" {
			asJSON = true
		} else if i > 0 {
			rest = append(rest, a)
		}
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Minute)
	defer stop()
	switch cmd {
	case "chats", "unread":
		var out []*Chat
		for _, c := range st.Chats() {
			if cmd == "chats" && !c.Archived && !c.Locked && !c.Empty() || cmd == "unread" && (c.Unread > 0 || c.Marked) && !c.Muted() && !c.Archived && !c.Locked {
				out = append(out, c)
			}
		}
		if asJSON {
			return true, print(out)
		}
		for _, c := range out[:min(len(out), 40)] {
			n := ""
			if c.Unread > 0 {
				n = fmt.Sprintf("(%d) ", c.Unread)
			}
			fmt.Printf("%-16s %s%s: %s\n", time.Unix(c.At, 0).Format("2006-01-02 15:04"), n, plain(c.Name), plain(c.Preview))
		}
		if cmd == "unread" && len(out) == 0 {
			return true, silent{}
		}
		return true, nil
	case "read":
		if len(rest) == 0 {
			return true, errors.New("which chat? Like: wa read ada")
		}
		n := 20
		if len(rest) > 1 {
			if _, err := fmt.Sscan(rest[len(rest)-1], &n); err == nil {
				rest = rest[:len(rest)-1]
			}
		}
		j, err := find(r, strings.Join(rest, " "))
		if err != nil {
			return true, err
		}
		return true, messages(st, st.Before(j, nil, n), asJSON, false)
	case "search":
		return true, messages(st, st.Search(strings.Join(rest, " "), "", "", 50), asJSON, true)
	case "send", "file":
		if len(rest) == 0 || cmd == "file" && len(rest) < 2 {
			return true, errors.New("to whom, and what? Like: wa send ada \"on my way\"")
		}
		if err := ready(r); err != nil {
			return true, err
		}
		j, err := find(r, rest[0])
		if err != nil {
			return true, err
		}
		q := engine.Req{Do: "text", Chat: j, Text: strings.Join(rest[1:], " ")}
		if cmd == "file" {
			path, err := filepath.Abs(rest[1])
			if err != nil {
				return true, err
			}
			q = engine.Req{Do: "file", Chat: j, Path: path, Text: strings.Join(rest[2:], " ")}
		} else if q.Text == "" {
			b, err := io.ReadAll(io.LimitReader(os.Stdin, 60_000))
			if err != nil {
				return true, err
			}
			if q.Text = strings.TrimSpace(string(b)); q.Text == "" {
				return true, errors.New("there is nothing to send")
			}
		}
		_, err = r.Do(ctx, q)
		return true, err
	case "status":
		s, err := r.Do(ctx, engine.Req{Do: "state"})
		if err != nil {
			return true, err
		}
		fmt.Println(s.Names[0])
		if s.ID != "" {
			fmt.Println(Phone(s.ID))
		}
		return true, nil
	case "logout":
		if err := ready(r); err != nil {
			return true, err
		}
		_, err := r.Do(ctx, engine.Req{Do: "logout"})
		return true, err
	}
	return false, nil
}

func print(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

// plain removes what could control the terminal.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return ' '
		}
		if r < 32 || r >= 127 && r < 160 {
			return -1
		}
		return r
	}, s)
}

func messages(st *store.Store, all []*Msg, asJSON, chats bool) error {
	if asJSON {
		return print(all)
	}
	people := st.People()
	names := map[string]string{}
	for _, c := range st.Chats() {
		names[c.JID] = c.Name
	}
	for _, m := range all {
		who := "You"
		if !m.Mine {
			p := people[m.Sender]
			p.JID = m.Sender
			who = p.Name()
		}
		if m.Kind == "system" {
			who = "·"
		}
		if chats {
			who = names[m.Chat] + ", " + who
		}
		fmt.Printf("%s  %s: %s\n", time.Unix(m.At, 0).Format("2006-01-02 15:04"), plain(who), plain(m.Summary()))
	}
	return nil
}

// find gets one chat for a name. It never guesses between two.
func find(r engine.Engine, name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.Contains(name, "@") && !strings.Contains(name, " ") {
		return name, nil
	}
	low := strings.ToLower(name)
	type hit struct {
		jid, name string
		rank      int
	}
	var hits []hit
	seen := map[string]bool{}
	add := func(jid, n string) {
		s := strings.ToLower(strings.TrimPrefix(n, "~"))
		rank := 0
		switch {
		case seen[jid]:
			return
		case s == low:
			rank = 1
		case strings.HasPrefix(s, low):
			rank = 2
		case strings.Contains(s, " "+low):
			rank = 3
		case strings.Contains(s, low):
			rank = 4
		default:
			return
		}
		seen[jid] = true
		hits = append(hits, hit{jid, n, rank})
	}
	if low != "" {
		for _, c := range r.Store().Chats() {
			add(c.JID, c.Name)
		}
		for j, p := range r.Store().People() {
			p.JID = j
			if p.Full != "" || p.Business != "" {
				add(j, p.Name())
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].rank < hits[j].rank })
	if len(hits) > 0 {
		if len(hits) == 1 || hits[1].rank > hits[0].rank {
			return hits[0].jid, nil
		}
		var all []string
		for _, h := range hits {
			if h.rank == hits[0].rank {
				all = append(all, plain(h.name))
			}
		}
		return "", fmt.Errorf("%q fits more than one: %s", name, strings.Join(all[:min(len(all), 8)], ", "))
	}
	digits := strings.Map(func(c rune) rune {
		if c >= '0' && c <= '9' {
			return c
		}
		return -1
	}, name)
	if len(digits) >= 7 && strings.Trim(name, "+0123456789 ()-") == "" {
		if err := ready(r); err != nil {
			return "", err
		}
		res, err := r.Do(context.Background(), engine.Req{Do: "check", Text: name})
		return res.ID, err
	}
	return "", fmt.Errorf("nobody here is called %q", name)
}
