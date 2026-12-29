package ui

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
)

func (a *App) chatMenu(x, y int, jid string) {
	c := a.byJID[jid]
	if c == nil {
		c = &Chat{JID: jid, Kind: KindOf(jid), Name: a.name(jid)}
	}
	flip := func(on bool, yes, no string) string {
		if on {
			return no
		}
		return yes
	}
	var items []Item
	add := func(ok bool, i Item) {
		if ok {
			items = append(items, i)
		}
	}
	unread := c.Unread > 0 || c.Marked
	channel := c.Kind == Channel
	add(true, Item{Icon: "󰋼", Name: "Info", Key: "i", Do: func() { a.openInfo(jid) }})
	add(true, Item{Icon: "󰑇", Name: flip(unread, "Mark as unread", "Mark as read"), Key: "u", Do: func() { a.toggleRead(c) }})
	add(!channel, Item{Icon: "󰐃", Name: flip(c.Pinned > 0, "Pin", "Unpin"), Key: "p", Do: func() { a.do(engine.Req{Do: "pin", Chat: jid, On: c.Pinned == 0}, "") }})
	add(true, Item{Icon: "󰝟", Name: flip(c.Muted(), "Mute", "Unmute"), Key: "m", Do: func() { a.muteMenu(c) }})
	add(!channel, Item{Icon: "󰀼", Name: flip(c.Archived, "Archive", "Take out of the archive"), Key: "a", Do: func() { a.do(engine.Req{Do: "archive", Chat: jid, On: !c.Archived}, "") }})
	add(!channel, Item{Icon: "󰌾", Name: flip(c.Locked, "Lock", "Unlock"), Key: "L", Do: func() { a.do(engine.Req{Do: "lock", Chat: jid, On: !c.Locked}, "") }})
	add(!channel, Item{Icon: "󰓹", Name: "Lists and labels", Key: "l", Do: func() { a.labelChat(c) }})
	add(!channel, Item{Icon: "󰔟", Name: "Disappearing messages", Key: "t", Do: func() { a.timerMenu(c) }})
	add(true, Item{Icon: "󰈇", Name: "Export", Key: "x", Do: func() { a.export(c) }})
	add(!channel, Item{Icon: "󰃢", Name: "Clear", Key: "C", Danger: true, Do: func() {
		a.show(&Ask{Title: "Clear this chat?", Text: "All messages in it disappear from your devices. The others keep theirs.", Yes: "Clear, keep starred", Danger: true, Do: func() { a.do(engine.Req{Do: "clear", Chat: jid, On: true}, "Cleared") }, Other: "Clear all", OtherDo: func() { a.do(engine.Req{Do: "clear", Chat: jid}, "Cleared") }})
	}})
	add(c.Kind == Person, Item{Icon: "󰂭", Name: flip(a.people[jid].Blocked, "Block", "Unblock"), Key: "b", Danger: true, Do: func() { a.blockPerson(jid) }})
	add(c.Kind == Group && !c.Left, Item{Icon: "󰗼", Name: "Leave the group", Key: "X", Danger: true, Do: func() { a.leave(jid) }})
	add(channel, Item{Icon: "󰗼", Name: "Unfollow", Key: "X", Danger: true, Do: func() { a.leave(jid) }})
	add(!channel && (c.Kind != Group || c.Left), Item{Icon: "󰩹", Name: "Delete the chat", Key: "D", Danger: true, Do: func() {
		a.show(&Ask{Title: "Delete this chat?", Text: "It disappears from all your devices.", Yes: "Delete", Danger: true, Do: func() {
			a.do(engine.Req{Do: "delete_chat", Chat: jid}, "Deleted")
			if a.open == jid {
				a.open, a.msgs, a.focus, a.info = "", nil, "list", nil
			}
		}})
	}})
	a.menu(x, y, "", items)
}

func (a *App) muteMenu(c *Chat) {
	if c.Muted() || c.Kind == Channel {
		n := int64(0)
		if !c.Muted() {
			n = -1
		}
		a.do(engine.Req{Do: "mute", Chat: c.JID, N: n}, "")
		return
	}
	var items []Item
	for _, o := range []struct {
		name string
		n    int64
	}{{"8 hours", 8 * 3600}, {"1 week", 7 * 86400}, {"Always", -1}} {
		items = append(items, Item{Icon: "󰝟", Name: o.name, Do: func() { a.do(engine.Req{Do: "mute", Chat: c.JID, N: o.n}, "Muted") }})
	}
	a.menu(-1, -1, "Mute for", items)
}

func (a *App) timerMenu(c *Chat) {
	var items []Item
	for _, d := range []int64{86400, 7 * 86400, 90 * 86400, 0} {
		name := TimerName(uint32(d))
		name = strings.ToUpper(name[:1]) + name[1:]
		items = append(items, Item{Icon: "󰔟", Name: name, On: int64(c.Timer) == d, Do: func() { a.do(engine.Req{Do: "timer", Chat: c.JID, N: d}, "") }})
	}
	a.menu(-1, -1, "New messages disappear after", items)
}

func (a *App) labelChat(c *Chat) {
	has := map[string]bool{}
	for _, l := range c.Labels {
		has[l] = true
	}
	var items []Item
	for _, l := range a.labels {
		items = append(items, Item{Icon: "󰓹", Name: clean(l.Name), On: has[l.ID], Do: func() { a.do(engine.Req{Do: "label", Chat: c.JID, ID: l.ID, On: !has[l.ID]}, "") }})
	}
	items = append(items, Item{Icon: "󰐕", Name: "New list", Key: "n", Do: func() {
		a.prompt("New list", "Name", "", "Make it", func(name string) string {
			if name == "" {
				return "It needs a name"
			}
			a.ask(engine.Req{Do: "label_edit", Text: name}, func(r engine.Res, err error) {
				if err != nil {
					a.problem(err)
					return
				}
				for _, l := range a.st.Labels() {
					if l.Name == name {
						a.do(engine.Req{Do: "label", Chat: c.JID, ID: l.ID, On: true}, "")
					}
				}
			})
			return ""
		})
	}})
	a.menu(-1, -1, "Lists", items)
}

func (a *App) labelMessage(m *Msg) {
	var items []Item
	for _, l := range a.labels {
		items = append(items, Item{Icon: "󰓹", Name: clean(l.Name), Do: func() {
			a.do(engine.Req{Do: "label_message", Chat: m.Chat, ID: l.ID, IDs: []string{m.ID}, On: true}, "Labeled")
		}})
	}
	a.menu(-1, -1, "Label", items)
}

func (a *App) labelMenu(x, y int, id string) {
	name := ""
	for _, l := range a.labels {
		if l.ID == id {
			name = l.Name
		}
	}
	a.menu(x, y, "", []Item{
		{Icon: "󰏫", Name: "Rename", Do: func() {
			a.prompt("Rename the list", "Name", name, "Rename", func(s string) string {
				if s == "" {
					return "It needs a name"
				}
				a.do(engine.Req{Do: "label_edit", ID: id, Text: s}, "")
				return ""
			})
		}},
		{Icon: "󰩹", Name: "Delete the list", Danger: true, Do: func() { a.filter = "all"; a.do(engine.Req{Do: "label_edit", ID: id, Text: name, On: true}, "") }},
	})
}

func (a *App) blockPerson(jid string) {
	if a.people[jid].Blocked {
		a.do(engine.Req{Do: "block", Who: jid}, "Unblocked")
		return
	}
	a.show(&Ask{Title: "Block " + a.name(jid) + "?", Text: "They can't call or write to you any more. They are not told.", Yes: "Block", Danger: true, Do: func() { a.do(engine.Req{Do: "block", Who: jid, On: true}, "Blocked") }})
}

func (a *App) leave(jid string) {
	if KindOf(jid) == Channel {
		a.do(engine.Req{Do: "channel_unfollow", Chat: jid}, "Unfollowed")
		if a.open == jid {
			a.open, a.focus, a.info = "", "list", nil
		}
		return
	}
	a.show(&Ask{Title: "Leave " + a.name(jid) + "?", Text: "Only the admins are told. You need an invitation to come back.", Yes: "Leave", Danger: true, Do: func() { a.do(engine.Req{Do: "group_leave", Chat: jid}, "You left") }})
}

// export writes a chat as text, with the files that are here.
func (a *App) export(c *Chat) {
	home, _ := os.UserHomeDir()
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return '-'
		}
		return r
	}, strings.TrimLeft(clean(c.Name), ". "))
	dir := filepath.Join(home, "Downloads", "WhatsApp "+name+" "+a.Now().Format("2006-01-02 1504"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		a.problem(err)
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "chat.txt"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		a.problem(err)
		return
	}
	defer f.Close()
	n, files := 0, 0
	for _, m := range a.st.Before(c.JID, nil, 1<<30) {
		at := time.Unix(m.At, 0).Format("2006-01-02 15:04")
		if m.Kind == "system" {
			fmt.Fprintf(f, "%s  %s\n", at, m.Text)
			continue
		}
		text := a.withNames(m)
		if text == "" || m.Kind != "text" {
			text = strings.TrimSpace(m.Summary())
		}
		if m.Media != nil && m.Media.Path != "" {
			if to := filepath.Base(m.Media.Path); copyFile(m.Media.Path, filepath.Join(dir, to)) == nil {
				text += "  (" + to + ")"
				files++
			}
		}
		fmt.Fprintf(f, "%s  %s: %s\n", at, a.name(m.Sender), strings.ReplaceAll(text, "\n", "\n    "))
		n++
	}
	a.toast("󰈇", fmt.Sprintf("%d messages and %d files", n, files), dir, func() { a.Open(dir) })
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// ---- New chats ----

func (a *App) newMenu(x, y int) {
	if x == 0 && y == 0 {
		x, y = -1, -1
	}
	a.menu(x, y, "", []Item{
		{Icon: "󰭹", Name: "Chat with a contact", Key: "c", Do: func() { a.pickPeople("New chat", "", false, nil, func(all []string) { a.startOrOpen(all[0]) }) }},
		{Icon: "󰏲", Name: "Chat with a number", Key: "n", Do: func() {
			a.prompt("Chat with a number", "Number with country code", "+", "Open", func(s string) string {
				if len(digits(s)) < 7 {
					return "Write the number with the country code, like +91 98765 43210"
				}
				a.startChat(s)
				return ""
			})
		}},
		{Icon: "󰀔", Name: "New contact", Key: "k", Do: func() { a.saveContact("", "") }},
		{Icon: "󰡉", Name: "New group", Key: "g", Do: func() { a.newGroup(false, "") }},
		{Icon: "󰌷", Name: "Join with a link", Key: "j", Do: func() {
			a.prompt("Join a group or follow a channel", "Link", "", "Look", func(s string) string {
				if !strings.Contains(s, "whatsapp.com/") {
					return "Links look like https://chat.whatsapp.com/…"
				}
				a.peek(s)
				return ""
			})
		}},
		{Icon: "󰍡", Name: "Write to yourself", Key: "y", Do: func() { a.openChat(a.me) }},
	})
}

func (a *App) startOrOpen(jid string) {
	if a.people[jid].JID != "" || a.byJID[jid] != nil {
		a.openChat(jid)
		return
	}
	a.startChat("+" + digits(jid))
}

// startChat asks WhatsApp whether a number exists before it opens the chat.
func (a *App) startChat(number string) {
	a.ask(engine.Req{Do: "check", Text: number}, func(r engine.Res, err error) {
		if err != nil {
			a.problem(err)
			return
		}
		a.query.Set("")
		a.query.focus = false
		a.openChat(r.ID)
	})
}

func (a *App) numberMenu(number string) {
	a.menu(a.mx, a.my+1, number, []Item{{Icon: "󰭹", Name: "Write", Do: func() { a.startChat(number) }}, {Icon: "󰆏", Name: "Copy", Do: func() { a.Copy(number) }}, {Icon: "󰀔", Name: "Save as contact", Do: func() { a.saveContact(digits(number)+"@s.whatsapp.net", "") }}})
}

func (a *App) saveContact(jid, name string) {
	number := ""
	if jid != "" {
		number = "+" + digits(jid)
	}
	a.show(&Form{Title: "Save contact", Yes: "Save", Fields: []*Field{{Name: "Name", Value: name}, {Name: "Number", Value: number, Hint: "+91 98765 43210"}}, Do: func(f *Form) string {
		if f.get("Name") == "" || len(digits(f.get("Number"))) < 7 {
			return "Name and number, please"
		}
		name := f.get("Name")
		a.ask(engine.Req{Do: "check", Text: f.get("Number")}, func(r engine.Res, err error) {
			if err != nil {
				a.problem(err)
				return
			}
			a.do(engine.Req{Do: "add_contact", Who: r.ID, Text: name}, "Saved")
		})
		return ""
	}})
}

func (a *App) newGroup(community bool, parent string) {
	what, do := "New group", "group_create"
	if community {
		what, do = "New community", "community_create"
	}
	form := func(people []string) {
		a.show(&Form{Title: what, Yes: "Create", Fields: []*Field{{Name: "Name"}, {Name: "Description", Kind: "long"}, {Name: "Picture", Kind: "file"}}, Do: func(f *Form) string {
			if f.get("Name") == "" {
				return "It needs a name"
			}
			a.ask(engine.Req{Do: do, Chat: parent, Text: f.get("Name"), People: people, Path: expand(f.get("Picture")), Options: map[string]string{"about": f.get("Description")}}, func(r engine.Res, err error) {
				if err != nil {
					a.problem(err)
					return
				}
				a.reload()
				a.openChat(r.ID)
			})
			return ""
		}})
	}
	if community {
		form(nil)
		return
	}
	a.pickPeople("Who is in the group?", "Next", true, nil, form)
}

// peek shows what is behind a link before you join.
func (a *App) peek(link string) {
	a.ask(engine.Req{Do: "peek", Text: link}, func(r engine.Res, err error) {
		if err != nil {
			a.problem(err)
			return
		}
		title, text, yes := "", "", "Join"
		if r.Info != nil {
			title, yes = r.Info.Name, "Follow"
			text = clean(r.Info.About) + "\n" + thousands(r.Info.Followers) + " followers"
		} else if r.Group != nil {
			title = r.Group.Name
			text = clean(r.Group.About) + "\n" + r.Text + " members"
			if r.Group.Approval {
				text += "\nAn admin has to let you in."
			}
		}
		a.show(&Ask{Title: clean(title), Text: strings.TrimSpace(text), Yes: yes, Do: func() {
			a.ask(engine.Req{Do: "join", Text: link}, func(r engine.Res, err error) {
				if err != nil {
					a.problem(err)
					return
				}
				a.reload()
				if KindOf(r.ID) == Channel {
					a.page = "channels"
				}
				a.openChat(r.ID)
			})
		}})
	})
}

func (a *App) channelMenu(x, y int) {
	a.menu(x, y, "", []Item{
		{Icon: "󰌷", Name: "Follow with a link", Key: "f", Do: func() {
			a.prompt("Follow a channel", "Link", "", "Look", func(s string) string {
				if !strings.Contains(s, "whatsapp.com/channel/") {
					return "Links look like https://whatsapp.com/channel/…"
				}
				a.peek(s)
				return ""
			})
		}},
		{Icon: "󰐕", Name: "Make a channel", Key: "n", Do: func() {
			a.show(&Form{Title: "New channel", Yes: "Create", Fields: []*Field{{Name: "Name"}, {Name: "Description", Kind: "long"}, {Name: "Picture", Kind: "file"}}, Do: func(f *Form) string {
				if f.get("Name") == "" {
					return "It needs a name"
				}
				a.ask(engine.Req{Do: "channel_create", Text: f.get("Name"), Path: expand(f.get("Picture")), Options: map[string]string{"about": f.get("Description")}}, func(r engine.Res, err error) {
					if err != nil {
						a.problem(err)
						return
					}
					a.reload()
					a.openChat(r.ID)
				})
				return ""
			}})
		}},
	})
}

// jumpTo finds a chat by a few letters.
func (a *App) jumpTo() {
	a.show(&Pick{Title: "Jump to", Done: func(k []string) { a.openChat(k[0]) }, Rows: func(q string) []Row {
		var out []Row
		for _, c := range a.chats {
			if c.Locked || q == "" && c.Archived || !strings.Contains(strings.ToLower(c.Name), q) {
				continue
			}
			r := a.chatRow(c)
			r.Do, r.Menu, r.Now = nil, nil, false
			out = append(out, r)
		}
		for _, p := range a.contacts() {
			if q != "" && a.byJID[p.JID] == nil && strings.Contains(strings.ToLower(p.Name()), q) {
				out = append(out, Row{Key: p.JID, Avatar: p.JID, Title: a.name(p.JID), Sub: clean(p.About)})
			}
		}
		return out
	}})
}

// ---- Files of messages ----

func (a *App) openMedia(m *Msg) {
	if m.Kind == "poll" || m.Kind == "event" || m.Kind == "gone" || m.Kind == "system" {
		return
	}
	if m.Media == nil || m.Kind == "place" {
		if u := urls.FindString(m.Text); u != "" {
			if !strings.Contains(u, "://") {
				u = "https://" + u
			}
			a.openURL(u)
		} else if m.Place != nil {
			a.openURL(fmt.Sprintf("https://maps.google.com/?q=%.6f,%.6f", m.Place.Lat, m.Place.Lon))
		}
		return
	}
	switch m.Kind {
	case "voice", "audio":
		a.playSound(m, -1)
	case "sticker":
		a.stickerMenu(m)
	case "image":
		if m.Once {
			a.toast("󰈈", "View-once pictures open on your phone", "", nil)
			return
		}
		a.withFile(m, func(string) { a.show(&viewer{chat: m.Chat, id: m.ID}) })
	default:
		a.openOutside(m)
	}
}

func (a *App) withFile(m *Msg, do func(path string)) {
	if m.Media == nil {
		return
	}
	if m.Media.Path != "" {
		if _, err := os.Stat(m.Media.Path); err == nil {
			do(m.Media.Path)
			return
		}
	}
	if m.Media.Size > 1<<20 {
		a.toast("󰇚", "Downloading "+Size(m.Media.Size), "", nil)
	}
	a.getting[m.ID] = true
	a.redraw(m.ID)
	a.ask(engine.Req{Do: "download", Chat: m.Chat, ID: m.ID}, func(r engine.Res, err error) {
		delete(a.getting, m.ID)
		if err != nil {
			a.problem(err)
			return
		}
		m.Media.Path = r.Text
		a.redraw(m.ID)
		do(r.Text)
	})
}

// Files that run something when they are opened are only shown in their folder.
var risky = map[string]bool{".app": true, ".command": true, ".sh": true, ".exe": true, ".scpt": true, ".pkg": true, ".dmg": true, ".terminal": true, ".workflow": true, ".jar": true, ".py": true, ".desktop": true, ".bat": true, ".msi": true, ".action": true, ".webloc": true, ".inetloc": true, ".fileloc": true, ".tool": true, ".zsh": true, ".bash": true, ".applescript": true, ".mobileconfig": true, ".prefpane": true}

func (a *App) openOutside(m *Msg) {
	a.withFile(m, func(path string) {
		if risky[strings.ToLower(filepath.Ext(path))] {
			a.show(&Ask{Title: "This file can run programs", Text: clean(filepath.Base(path)) + " came from " + a.name(m.Sender) + ". Only its folder is opened, so that you can decide.", Yes: "Open the folder", Do: func() { a.Open(filepath.Dir(path)) }})
			return
		}
		if err := a.Open(path); err != nil {
			a.problem(err)
		}
	})
}

func (a *App) saveMedia(m *Msg) {
	a.withFile(m, func(path string) {
		home, _ := os.UserHomeDir()
		name := filepath.Base(path)
		if m.Media.Name == "" {
			name = "WhatsApp " + time.Unix(m.At, 0).Format("2006-01-02 150405") + filepath.Ext(path)
		} else if _, after, ok := strings.Cut(name, " "); ok {
			name = after
		}
		to := filepath.Join(home, "Downloads", name)
		for i := 2; ; i++ {
			err := copyFile(path, to)
			if err == nil {
				break
			}
			if !os.IsExist(err) || i > 99 {
				a.problem(err)
				return
			}
			ext := filepath.Ext(name)
			to = filepath.Join(home, "Downloads", strings.TrimSuffix(name, ext)+" "+strconv.Itoa(i)+ext)
		}
		a.toast("󰇚", "Saved", to, func() { a.Open(filepath.Dir(to)) })
	})
}

// ---- Large pictures ----

type viewer struct{ chat, id string }

func (v *viewer) Draw(a *App, c *Canvas) {
	t := a.th
	m := a.st.Message(v.chat, v.id)
	if m == nil || m.Media == nil {
		a.back()
		return
	}
	bg := t.Shade
	c.Fill(0, 0, c.W, c.H, bg)
	c.Hit(Hit{W: c.W, H: c.H, Key: "viewer", Do: a.back})
	rows := c.H - 3
	cols, high := a.fitCells(m.Media.W, m.Media.H, c.W-4, rows)
	if m.Media.Path == "" {
		a.need(m)
	}
	if cells := a.pics.get(m.Media.Path, nil, cols, high, Rounded, 0); cells != nil {
		x, y := (c.W-cols)/2, 1+(rows-high)/2
		for j := range cells {
			for i, cell := range cells[j] {
				if at := c.at(x+i, y+j); at != nil {
					if cell.Style.Bg == None {
						cell.Style.Bg = bg
					}
					*at = cell
				}
			}
		}
	} else {
		c.Text(c.W/2-5, c.H/2, "󰑓 Loading", fg(t.Low))
	}
	c.Fit(2, 0, c.W-20, a.name(m.Sender)+"  ·  "+a.whenLong(m.At), fg(t.Soft))
	c.Fit(2, c.H-1, c.W-60, clean(strings.ReplaceAll(m.Text, "\n", " ")), fg(t.Text))
	c.Right(c.W-2, c.H-1, "←→ others  ·  o open  ·  S save  ·  r answer  ·  esc close", fg(t.Faint))
}
func (v *viewer) Key(a *App, k Key) bool {
	step := func(by int) {
		var all []*Msg
		for _, m := range a.msgs {
			if m.Kind == "image" && !m.Once {
				all = append(all, m)
			}
		}
		for i, m := range all {
			if m.ID == v.id && i+by >= 0 && i+by < len(all) {
				v.id = all[i+by].ID
				return
			}
		}
	}
	m := a.st.Message(v.chat, v.id)
	switch {
	case k.Name == "left", k.Name == "up":
		step(-1)
	case k.Name == "right", k.Name == "down":
		step(1)
	case k.Name == "enter", k.Text == "q":
		a.back()
	case k.Text == "o" && m != nil:
		a.openOutside(m)
	case k.Text == "S" && m != nil:
		a.saveMedia(m)
	case k.Text == "r" && m != nil:
		a.back()
		a.answer(m)
	default:
		return false
	}
	return true
}
