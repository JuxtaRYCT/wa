package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
	"rsc.io/qr"
)

func (a *App) flag(key string) bool { return a.st.Fact(key) == "1" }
func (a *App) flip(key string) {
	v := "1"
	if a.flag(key) {
		v = "0"
	}
	a.st.SetFact(key, v)
	a.blocks = map[*Msg]*block{}
}

func (a *App) settingRows() []Row {
	name := a.st.Fact("name")
	if name == "" {
		name = "You"
	}
	section := func(s string) Row { return Row{Header: true, Title: s} }
	// yes is a switch that is on unless it was turned off
	yes := func(icon, title, key string) Row {
		on := a.st.Fact(key) != "0"
		return Row{Key: key, Icon: icon, Title: title, Toggle: toggle(on), Do: func() { a.st.SetFact(key, map[bool]string{true: "0", false: "1"}[on]) }}
	}
	no := func(icon, title, key string) Row {
		return Row{Key: key, Icon: icon, Title: title, Toggle: toggle(a.flag(key)), Do: func() { a.flip(key) }}
	}
	auto := func(icon, title, key string, usual bool) Row {
		v := a.st.Fact("auto_" + key)
		on := v == "1" || v == "" && usual
		return Row{Key: "auto_" + key, Icon: icon, Title: title, Toggle: toggle(on), Do: func() { a.st.SetFact("auto_"+key, map[bool]string{true: "0", false: "1"}[on]) }}
	}
	compact := no("󰉹", "Tight list of chats", "compact")
	compact.Do = func() { a.flip("compact"); a.Compact = a.flag("compact") }
	still := no("󰏤", "Stickers don't move", "still")
	still.Do = func() { a.flip("still"); a.moving = !a.flag("still") }
	return []Row{
		{Key: "profile", Avatar: a.me, Title: clean(name), Sub: clean(a.st.Fact("about")), Strong: true, Do: a.profile},
		section("Account"),
		{Icon: "󰒃", Key: "privacy", Title: "Privacy", Do: a.privacy},
		{Icon: "󰂭", Key: "blocked", Title: "Blocked contacts", Do: a.blockedList},
		{Icon: "󰔟", Key: "timer", Title: "Timer for new chats", Do: func() {
			var items []Item
			for _, d := range []int64{86400, 7 * 86400, 90 * 86400, 0} {
				n := TimerName(uint32(d))
				items = append(items, Item{Icon: "󰔟", Name: strings.ToUpper(n[:1]) + n[1:], Do: func() { a.do(engine.Req{Do: "default_timer", N: d}, "Saved") }})
			}
			a.menu(-1, -1, "Messages in new chats disappear after", items)
		}},
		{Icon: "󰐲", Key: "qr", Title: "Your QR code", Do: func() {
			a.ask(engine.Req{Do: "contact_link"}, func(r engine.Res, err error) {
				if err != nil {
					a.problem(err)
					return
				}
				a.linkBox("Others can scan this to write to you", r.Text, func() { a.do(engine.Req{Do: "contact_link", On: true}, "The old code does not work any more") }, true)
			})
		}},
		section("Look"),
		{Icon: "󰏘", Key: "theme", Title: "Colors", Right: a.th.Name, Do: func() {
			for i, t := range Themes {
				if t == a.th {
					a.th = Themes[(i+1)%len(Themes)]
					break
				}
			}
			a.st.SetFact("theme", a.th.Name)
			a.blocks = map[*Msg]*block{}
		}},
		compact, still,
		section("Notifications"),
		yes("󰂚", "Show new messages", "notify"),
		no("󰈉", "Without their text", "hide_text"),
		no("󰒲", "Keep running to notify", "background"),
		section("Chats"),
		{Icon: "󰀼", Key: "keep_archived", Title: "Archived chats stay archived", Toggle: toggle(a.st.Fact("keep_archived") != "0"), Do: func() { a.do(engine.Req{Do: "keep_archived", On: a.st.Fact("keep_archived") == "0"}, "") }},
		yes("󰌷", "Previews for links you send", "previews"),
		no("󰌐", "Don't show that you are typing", "quiet_typing"),
		{Icon: "󰈉", Key: "invisible", Title: "Don't show that you are online", Toggle: toggle(a.flag("invisible")), Do: func() { a.flip("invisible"); a.do(engine.Req{Do: "presence", On: true}, "") }},
		section("Download by itself"),
		auto("󰋩", "Photos and stickers", "photos", true), auto("󰍬", "Voice messages", "voice", true), auto("󰕧", "Videos", "videos", false), auto("󰈔", "Files", "files", false),
		{Icon: "󰋊", Key: "storage", Title: "Space used", Do: a.storage},
		section("This device"),
		{Icon: "󰌌", Key: "keys", Title: "All keys", Do: a.help},
		{Icon: "󰗼", Key: "logout", Title: "Unlink this device", Danger: true, Do: func() {
			a.show(&Ask{Title: "Unlink this device?", Text: "wa forgets your account here. Your phone keeps everything. The messages that are saved on this computer stay in " + a.st.Dir + " until you delete that folder.", Yes: "Unlink", Danger: true, Do: func() { a.do(engine.Req{Do: "logout"}, "Unlinked") }})
		}},
	}
}

func (a *App) profile() {
	a.menu(-1, -1, "You", []Item{
		{Icon: "󰏫", Name: "Name", Key: "n", Do: func() {
			a.prompt("Your name", "Name", a.st.Fact("name"), "Save", func(s string) string {
				if s == "" || len([]rune(s)) > 25 {
					return "Between 1 and 25 letters"
				}
				a.do(engine.Req{Do: "profile_name", Text: s}, "Saved")
				return ""
			})
		}},
		{Icon: "󰦨", Name: "About", Key: "a", Do: func() {
			a.prompt("About you", "Text", a.st.Fact("about"), "Save", func(s string) string {
				if len([]rune(s)) > 139 {
					return "At most 139 letters"
				}
				a.do(engine.Req{Do: "profile_about", Text: s}, "Saved")
				return ""
			})
		}},
		{Icon: "󰋩", Name: "Picture", Key: "p", Do: func() {
			a.pickFile("Choose a picture", func(p string) { a.do(engine.Req{Do: "profile_photo", Path: p}, "Changed") })
		}},
		{Icon: "󰩹", Name: "Remove the picture", Danger: true, Do: func() { a.do(engine.Req{Do: "profile_photo"}, "Removed") }},
	})
}

var privacyNames = []struct{ key, title string }{{"last", "Last seen"}, {"online", "Online"}, {"profile", "Profile picture"}, {"status", "About"}, {"readreceipts", "Blue ticks"}, {"groupadd", "Who can add you to groups"}, {"calladd", "Who can call you"}, {"messages", "Who can write to you"}, {"defense", "Strict protection"}}
var privacyValues = map[string][]string{"last": {"all", "contacts", "contact_blacklist", "none"}, "online": {"all", "match_last_seen"}, "profile": {"all", "contacts", "contact_blacklist", "none"}, "status": {"all", "contacts", "contact_blacklist", "none"}, "readreceipts": {"all", "none"}, "groupadd": {"all", "contacts", "contact_blacklist", "none"}, "calladd": {"all", "known"}, "messages": {"all", "contacts"}, "defense": {"off", "on_standard"}}
var valueNames = map[string]string{"all": "Everyone", "contacts": "Contacts", "contact_blacklist": "Contacts except some", "contact_allowlist": "Some contacts", "none": "Nobody", "match_last_seen": "Same as last seen", "known": "People you know", "off": "Off", "on_standard": "On"}

func (a *App) privacy() {
	a.ask(engine.Req{Do: "privacy"}, func(r engine.Res, err error) {
		if err != nil {
			a.problem(err)
			return
		}
		now := map[string]string{}
		for _, p := range r.Names {
			k, v, _ := strings.Cut(p, "=")
			now[k] = v
		}
		a.show(&Pick{Title: "Privacy", Done: func([]string) {}, Rows: func(q string) []Row {
			var out []Row
			for _, p := range privacyNames {
				if !strings.Contains(strings.ToLower(p.title), q) {
					continue
				}
				value := valueNames[now[p.key]]
				if p.key == "readreceipts" {
					value = map[string]string{"all": "On", "none": "Off"}[now[p.key]]
				}
				out = append(out, Row{Key: p.key, Icon: "󰒃", Title: p.title, Right: value, Do: func() {
					var items []Item
					for _, v := range privacyValues[p.key] {
						if v == "contact_blacklist" && now[p.key] != v {
							continue // the list of exceptions is kept on the phone
						}
						name := valueNames[v]
						if p.key == "readreceipts" {
							name = map[string]string{"all": "On", "none": "Off"}[v]
						}
						items = append(items, Item{Icon: "󰒃", Name: name, On: now[p.key] == v, Do: func() {
							a.ask(engine.Req{Do: "set_privacy", Text: p.key, Who: v}, func(_ engine.Res, err error) {
								if err != nil {
									a.problem(err)
									return
								}
								now[p.key] = v
							})
						}})
					}
					a.menu(-1, -1, p.title, items)
				}})
			}
			return out
		}})
	})
}

func (a *App) blockedList() {
	a.show(&Pick{Title: "Blocked contacts", Done: func(k []string) { a.blockPerson(k[0]) }, Rows: func(q string) []Row {
		var out []Row
		for j, p := range a.people {
			if p.Blocked && strings.Contains(strings.ToLower(a.name(j)), q) {
				out = append(out, Row{Key: j, Avatar: j, Title: a.name(j), Sub: "enter to unblock"})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
		out = append(out, Row{Key: "+", Icon: "󰐕", Title: "Block somebody", Do: func() {
			a.pickPeople("Block", "", false, nil, func(all []string) { a.blockPerson(all[0]) })
		}})
		return out
	}})
}

func (a *App) storage() {
	use := a.st.Usage()
	a.show(&Pick{Title: "Space used", Done: func(k []string) {
		a.show(&Ask{Title: "Delete the files of " + a.name(k[0]) + "?", Text: "The messages stay. Files can be downloaded again while WhatsApp or your phone still has them.", Yes: "Delete files", Danger: true, Do: func() {
			a.st.DropFiles(k[0])
			a.blocks = map[*Msg]*block{}
			a.reloadMessages(false)
			a.toast("󰩹", "Deleted", "", nil)
		}})
	}, Rows: func(q string) []Row {
		var out []Row
		var total int64
		for j, n := range use {
			total += n
			if strings.Contains(strings.ToLower(a.name(j)), q) {
				name := a.name(j)
				if j == StatusChat {
					name = "Status"
				}
				out = append(out, Row{Key: j, Avatar: j, Title: name, Sub: Size(n)})
			}
		}
		sort.Slice(out, func(i, j int) bool { return use[out[i].Key] > use[out[j].Key] })
		return append([]Row{{Header: true, Title: "Downloads of all chats", Right: Size(total)}}, out...)
	}})
}

// ---- QR codes ----

func (a *App) drawQR(c *Canvas, x, y int, text string) (w, h int) {
	code, err := qr.Encode(text, qr.L)
	if err != nil {
		return 0, 0
	}
	n := code.Size + 4 // with a quiet edge
	dark := func(i, j int) bool { return code.Black(i-2, j-2) }
	for j := 0; j < n; j += 2 {
		for i := 0; i < n; i++ {
			top, low := Color(0xffffff), Color(0xffffff)
			if dark(i, j) {
				top = 0x0b1020
			}
			if j+1 < n && dark(i, j+1) {
				low = 0x0b1020
			}
			if j+1 >= n {
				c.Text(x+i, y+j/2, "▀", Style{Fg: top, Bg: None})
				continue
			}
			c.Text(x+i, y+j/2, "▀", Style{Fg: top, Bg: low})
		}
	}
	return n, (n + 1) / 2
}

type linkBox struct {
	title, link string
	reset       func()
	may         bool
}

func (a *App) linkBox(title, link string, reset func(), may bool) {
	a.show(&linkBox{title, link, reset, may})
}
func (l *linkBox) Draw(a *App, c *Canvas) {
	t := a.th
	code, err := qr.Encode(l.link, qr.L)
	if err != nil {
		return
	}
	n := code.Size + 4
	w := min(c.W-2, max(n, max(Width(l.link), Width(l.title)))+6)
	h := (n+1)/2 + 7
	x, y := (c.W-w)/2, max(0, (c.H-h)/2)
	c.Box(x, y, w, h, t.Violet, t.Over)
	c.Hit(Hit{X: x, Y: y, W: w, H: h, Key: "linkbox", Do: func() {}})
	c.Fit(x+3, y+1, w-6, l.title, fg(t.Text).with(Bold))
	if h <= c.H {
		a.drawQR(c, x+(w-n)/2, y+3, l.link)
	}
	c.Fit(x+3, y+h-3, w-6, l.link, fg(t.Link))
	hint := "c copy  ·  esc close"
	if l.may {
		hint = "c copy  ·  r make a new one  ·  esc close"
	}
	c.Fit(x+3, y+h-2, w-6, hint, fg(t.Faint))
}
func (l *linkBox) Key(a *App, k Key) bool {
	switch k.Text {
	case "c":
		a.Copy(l.link)
		a.toast("󰆏", "Copied", "", nil)
	case "r":
		if l.may {
			a.back()
			l.reset()
		}
	case "q":
		a.back()
	default:
		return k.Name != "esc"
	}
	return true
}

// ---- Linking ----

func (a *App) drawLink(c *Canvas) {
	t := a.th
	steps := []string{"1  Open WhatsApp on your phone", "2  Settings, then Linked devices", "3  Link a device, and point the phone here"}
	w := 0
	h := 0
	if a.qr != "" {
		if code, err := qr.Encode(a.qr, qr.L); err == nil {
			w = code.Size + 4
			h = (w + 1) / 2
		}
	}
	wide := a.w >= w+58
	x, y := (a.w-w)/2, 1
	tx, ty := max(1, a.w/2-26), h+3
	if wide {
		x = (a.w - w - 54) / 2
		y = max(1, (a.h-h)/2)
		tx, ty = x+w+6, y+1
	}
	if a.qr != "" && y+h <= a.h {
		a.drawQR(c, x, y, a.qr)
	} else if a.qr != "" {
		c.Text(2, 1, "Make the window higher to see the QR code, or press p", fg(t.Yellow))
		ty = 3
	} else {
		label := "The code ran out. Press enter for a new one"
		ty = max(3, a.h/2-6)
		tx = max(1, (a.w-54)/2)
		c.Text(tx, ty-2, label, fg(t.Yellow))
	}
	c.Text(tx, ty, "Link your WhatsApp", fg(t.Accent).with(Bold))
	for i, s := range steps {
		c.Fit(tx, ty+2+i, a.w-tx-1, s, fg(t.Text))
	}
	c.Fit(tx, ty+6, a.w-tx-1, "p  use your phone number instead", fg(t.Link))
	c.Hit(Hit{X: tx, Y: ty + 6, W: 34, H: 1, Key: "phone", Do: a.linkWithNumber})
	c.Fit(tx, ty+7, a.w-tx-1, "q  quit", fg(t.Low))
	note := "wa is not made by WhatsApp. Apps like this are against its terms, and accounts have been blocked for using them. It is rare for normal use, but you decide."
	for i, l := range wrap([]Line{{{Text: note, Style: fg(t.Low)}}}, min(50, a.w-tx-1)) {
		c.Line(tx, ty+9+i, l)
	}
}

func (a *App) linkKey(k Key) {
	switch {
	case k.Text == "p":
		a.linkWithNumber()
	case k.Name == "enter" || k.Text == "r":
		if a.qr == "" {
			a.do(engine.Req{Do: "relink"}, "")
		}
	case k.Text == "q" || k.Name == "ctrl+q" || k.Name == "ctrl+c" || k.Name == "esc":
		a.quit = true
	}
}

func (a *App) linkWithNumber() {
	a.prompt("Link with your number", "Number with country code", "+", "Get a code", func(s string) string {
		if len(digits(s)) < 7 {
			return "Write the number with the country code, like +91 98765 43210"
		}
		a.ask(engine.Req{Do: "link_phone", Text: digits(s)}, func(r engine.Res, err error) {
			if err != nil {
				a.problem(err)
				return
			}
			a.show(&Ask{Title: "Your code: " + r.Text, Text: "Your phone shows a message from WhatsApp. Open it and type this code.", Yes: "OK", Do: func() {}})
		})
		return ""
	})
}

// ---- Keys ----

func (a *App) help() {
	a.show(&Page{Title: "Keys", Lines: func(a *App, w int) []Line {
		t := a.th
		var out []Line
		part := func(title string, rows ...string) {
			if len(out) > 0 {
				out = append(out, Line{})
			}
			out = append(out, Line{{Text: title, Style: fg(t.Accent).with(Bold)}})
			for i := 0; i+1 < len(rows); i += 2 {
				out = append(out, Line{{Text: fmt.Sprintf("  %-22s", rows[i]), Style: fg(t.Violet)}, {Text: rows[i+1], Style: fg(t.Text)}})
			}
		}
		part("Everywhere", "ctrl+t", "jump to a chat", "ctrl+n", "new chat, group, contact", "alt+↑ alt+↓", "previous, next chat", "alt+1 … alt+7", "chats, status, channels, communities, calls, starred, settings", "ctrl+f", "search in the chat", "ctrl+d", "info about the chat", "esc", "one step back", "ctrl+q", "quit")
		part("List of chats", "↑ ↓ enter", "move and open", "/", "search chats, people and messages", "p  a  u  m", "pin, archive, read or unread, more", "right click", "everything else")
		part("Writing", "enter", "send", "alt+enter, shift+enter", "new line", "@  :", "mention somebody, find an emoji", "ctrl+e  ctrl+s", "emoji, stickers", "ctrl+o", "attach photos, files, polls, places, contacts", "ctrl+v", "picture from the clipboard; files can also be dropped here", "ctrl+r", "record a voice message", "*bold* _italic_ ~gone~", "also `code`, > quote and - list", "↑", "from an empty line to the messages")
		part("On a message", "r  R", "answer, answer privately", "e", "react", "f  c  s  p", "forward, copy, star, pin", "E  d", "edit, delete", "enter  o  S", "look at it, open outside, save", "v", "select more than one", "i  m", "info, menu with everything")
		return out
	}})
}
