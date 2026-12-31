package ui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
)

// Info is the panel about a person, group or channel.
type Info struct {
	jid   string
	tab   string // "", media, links, files
	list  List
	about engine.About
	group *GroupInfo
	subs  []string
	asks  []string
	both  []*GroupInfo // groups you share with a person
}

func (a *App) newInfo(jid string) *Info {
	i := &Info{jid: jid, group: a.st.Group(jid)}
	switch KindOf(jid) {
	case Person:
		for _, g := range a.st.Groups() {
			for _, m := range g.Members {
				if m.JID == jid && !g.IsParent {
					i.both = append(i.both, g)
				}
			}
		}
		a.ask(engine.Req{Do: "person", Who: jid}, func(r engine.Res, err error) {
			if err == nil {
				json.Unmarshal(r.Data, &i.about)
			}
		})
	case Group:
		a.ask(engine.Req{Do: "group", Chat: jid}, func(r engine.Res, err error) {
			if err == nil && r.Group != nil {
				i.group = r.Group
				if r.Group.Admin(a.me) && r.Group.Approval {
					a.ask(engine.Req{Do: "group_requests", Chat: jid}, func(r engine.Res, err error) { i.asks = r.Names })
				}
				if r.Group.IsParent {
					a.ask(engine.Req{Do: "community_groups", Chat: jid}, func(r engine.Res, err error) { i.subs = r.Names })
				}
			}
		})
	}
	return i
}
func (a *App) freshInfo() {
	if a.info != nil {
		if g := a.st.Group(a.info.jid); g != nil {
			a.info.group = g
		}
	}
}

func (a *App) openInfo(jid string) {
	if jid == "" {
		return
	}
	if jid == a.me {
		a.setPage("settings")
		return
	}
	a.info = a.newInfo(jid)
	a.focus = "info"
}
func (a *App) toggleInfo() {
	if a.info != nil {
		a.info = nil
		if a.focus == "info" {
			a.focus = "text"
		}
	} else if a.open != "" {
		a.openInfo(a.open)
	}
}

func (a *App) infoKey(k Key) {
	i := a.info
	if i == nil {
		a.focus = "text"
		return
	}
	if i.list.Key(k) {
		return
	}
	switch k.Name {
	case "esc":
		if i.tab != "" {
			i.tab, i.list = "", List{}
			return
		}
		a.info, a.focus = nil, "text"
		if a.open == "" {
			a.focus = "list"
		}
	case "tab", "left":
		a.focus = "text"
	}
	if k.Text == "q" {
		a.info, a.focus = nil, "text"
	}
}

func (a *App) drawInfo(c *Canvas, x, w int) {
	t, i := a.th, a.info
	c.Text(x+1, 0, "󰅖", fg(t.Low))
	c.Hit(Hit{X: x, Y: 0, W: 3, H: 1, Key: "closeinfo", Do: func() { a.info = nil; a.focus = "text" }})
	title := map[string]string{"": "Info", "media": "Photos and videos", "links": "Links", "files": "Files", "starred": "Starred"}[i.tab]
	c.Text(x+4, 0, title, fg(t.Text).with(Bold))
	if i.tab != "" {
		c.Right(x+w-2, 0, "back", fg(t.Link))
		c.Hit(Hit{X: x + w - 6, Y: 0, W: 5, H: 1, Key: "infoback", Do: func() { i.tab, i.list = "", List{} }})
	}
	i.list.set(a.infoRows(i, w))
	i.list.Draw(a, c, x, 1, w, a.h-1, a.focus == "info" && len(a.over) == 0)
}

func toggle(on bool) int {
	if on {
		return 2
	}
	return 1
}

func (a *App) infoRows(i *Info, w int) []Row {
	jid := i.jid
	if i.tab == "media" {
		return a.gallery(jid, w)
	}
	if i.tab != "" {
		var out []Row
		for _, m := range a.st.Search("", jid, i.tab, 300) {
			title, icon := a.plain(m), "󰌷"
			if i.tab == "files" && m.Media != nil {
				title, icon = clean(m.Media.Name), fileIcon(m.Media.Name)
			} else if i.tab == "links" {
				title = urls.FindString(m.Text)
			} else {
				icon = "󰓎"
			}
			out = append(out, Row{Key: m.ID, Icon: icon, Title: title, Sub: a.short(m.Sender) + "  ·  " + a.when(m.At), Do: func() { a.jump(m.Chat, m.ID) }})
		}
		if len(out) == 0 {
			out = []Row{{Header: true, Title: "Nothing here"}}
		}
		return out
	}
	t := a.th
	ch := a.byJID[jid]
	if ch == nil {
		ch = &Chat{JID: jid, Kind: KindOf(jid), Name: a.name(jid)}
	}
	var out []Row
	add := func(ok bool, r Row) {
		if ok {
			if r.Key == "" {
				r.Key = r.Title
			}
			out = append(out, r)
		}
	}
	// Picture, name and what they say about themselves
	about, sub := "", ""
	switch ch.Kind {
	case Person:
		about, sub = i.about.About, Phone(jid)
		if about == "" {
			about = a.people[jid].About
		}
		if a.online[jid] {
			sub += "  ·  online"
		} else if at := a.st.LastSeen(jid); at > 0 {
			sub += "  ·  last seen " + a.whenLong(at)
		}
	case Channel:
		if n := a.st.Channel(jid); n != nil {
			about, sub = n.About, thousands(n.Followers)+" followers"
			if n.Verified {
				sub += "  󰄴 verified"
			}
		}
	default:
		if g := i.group; g != nil {
			about, sub = g.About, fmt.Sprintf("Group  ·  %d members", len(g.Members))
			if g.IsParent {
				sub = "Community"
			}
			if g.Created > 0 {
				sub += "  ·  since " + time.Unix(g.Created, 0).Format("2 Jan 2006")
			}
		}
	}
	lines := wrap(a.format(about, fg(t.Text), nil), w-6)
	if about == "" {
		lines = nil
	}
	facts := strings.Split(sub, "  ·  ")
	picC, picR := 18, max(4, 18*a.pics.cw/a.pics.ch)
	add(true, Row{Key: "face", Rows: picR + 3 + len(facts) + len(lines), Do: func() {
		a.ask(engine.Req{Do: "avatar", Who: jid, On: true}, func(r engine.Res, err error) {
			if err == nil && r.Text != "" {
				a.show(&portrait{path: r.Text, name: a.name(jid)})
			}
		})
	}, Custom: func(c *Canvas, x, y, w int) {
		a.avatar(c, x+(w-picC)/2, y+1, picC, picR, jid)
		name := cut(clean(ch.Name), w)
		c.Text(x+(w-Width(name))/2, y+picR+1, name, fg(t.Text).with(Bold))
		for n, s := range facts {
			s = cut(s, w)
			c.Text(x+(w-Width(s))/2, y+picR+2+n, s, fg(t.Low))
		}
		for n, l := range lines {
			c.Line(x+max(1, (w-l.width())/2), y+picR+2+len(facts)+n, l)
		}
	}})
	go_ := func(req engine.Req, well string) func() { return func() { a.do(req, well) } }
	add(jid != a.open, Row{Icon: "󰭹", Title: "Write", Do: func() { a.info = nil; a.openChat(jid) }})
	add(true, Row{Icon: "󰋩", Title: "Photos and videos", Do: func() { i.tab, i.list = "media", List{} }})
	add(true, Row{Icon: "󰈔", Title: "Files", Do: func() { i.tab, i.list = "files", List{} }})
	add(true, Row{Icon: "󰌷", Title: "Links", Do: func() { i.tab, i.list = "links", List{} }})
	add(true, Row{Icon: "󰓎", Title: "Starred", Do: func() { i.tab, i.list = "starred", List{} }})
	muted := "off"
	if ch.Muted() {
		muted = "always"
		if ch.MutedUntil > 0 {
			muted = "until " + a.whenLong(ch.MutedUntil)
		}
	}
	add(true, Row{Icon: "󰝟", Title: "Mute", Right: muted, Do: func() { a.muteMenu(ch) }})
	add(ch.Kind != Channel, Row{Icon: "󰔟", Title: "Disappearing messages", Right: TimerName(ch.Timer), Do: func() { a.timerMenu(ch) }})
	add(ch.Kind != Channel, Row{Icon: "󰓹", Title: "Lists", Right: a.labelNames(ch), Do: func() { a.labelChat(ch) }})

	switch ch.Kind {
	case Person:
		p := a.people[jid]
		add(i.about.Shop, Row{Header: true, Title: "Business"})
		add(len(i.about.Kinds) > 0, Row{Icon: "󰃖", Title: strings.Join(i.about.Kinds, ", ")})
		add(i.about.Address != "", Row{Icon: "󰍎", Title: clean(i.about.Address), Do: func() { a.openURL("https://maps.google.com/?q=" + strings.ReplaceAll(i.about.Address, " ", "+")) }})
		add(i.about.Email != "", Row{Icon: "󰇮", Title: clean(i.about.Email), Do: func() { a.Copy(i.about.Email); a.toast("󰆏", "Copied", "", nil) }})
		add(true, Row{Header: true, Title: "Contact"})
		add(p.Full == "", Row{Icon: "󰀔", Title: "Save as contact", Do: func() { a.saveContact(jid, strings.TrimPrefix(p.Push, "~")) }})
		add(p.Full != "", Row{Icon: "󰏫", Title: "Rename", Do: func() { a.saveContact(jid, p.Full) }})
		add(true, Row{Icon: "󰆏", Title: "Copy the number", Do: func() { a.Copy(Phone(jid)); a.toast("󰆏", "Copied", "", nil) }})
		add(true, Row{Icon: "󰒖", Title: "Send this contact", Do: func() {
			a.pickChats("Send to", "Send", true, nil, func(to []string) {
				for _, c := range to {
					a.do(engine.Req{Do: "contact", Chat: c, People: []string{jid}}, "Sent")
				}
			})
		}})
		quiet := a.st.Quiet()[jid]
		add(true, Row{Icon: "󰺕", Title: "Hide their status", Toggle: toggle(quiet), Do: go_(engine.Req{Do: "quiet", Who: jid, On: !quiet}, "")})
		var common []Row
		for _, g := range i.both {
			common = append(common, Row{Key: g.JID, Avatar: g.JID, Title: a.name(g.JID), Sub: fmt.Sprintf("%d members", len(g.Members)), Do: func() { a.openChat(g.JID) }})
		}
		add(len(common) > 0, Row{Header: true, Title: "Groups you share"})
		out = append(out, common...)
		block := "Block"
		if p.Blocked {
			block = "Unblock"
		}
		add(true, Row{Header: true, Title: " "})
		add(true, Row{Icon: "󰂭", Title: block, Danger: true, Do: func() { a.blockPerson(jid) }})
	case Channel:
		if n := a.st.Channel(jid); n != nil {
			add(n.Link != "", Row{Icon: "󰌷", Title: "Copy the link", Do: func() { a.Copy(n.Link); a.toast("󰆏", "Copied", n.Link, nil) }})
		}
		add(true, Row{Icon: "󰗼", Title: "Unfollow", Danger: true, Do: func() { a.leave(jid) }})
	default:
		if g := i.group; g != nil {
			out = append(out, a.groupRows(i, g, ch)...)
		}
	}
	add(ch.Kind != Channel, Row{Icon: "󰈇", Title: "Export the chat", Do: func() { a.export(ch) }})
	return out
}

func (a *App) labelNames(c *Chat) string {
	var out []string
	for _, l := range a.labels {
		for _, x := range c.Labels {
			if x == l.ID {
				out = append(out, clean(l.Name))
			}
		}
	}
	return strings.Join(out, ", ")
}

func (a *App) groupRows(i *Info, g *GroupInfo, ch *Chat) []Row {
	jid, admin := g.JID, g.Admin(a.me)
	may := admin || !g.Locked
	var out []Row
	add := func(ok bool, r Row) {
		if ok {
			if r.Key == "" {
				r.Key = r.Title
			}
			out = append(out, r)
		}
	}
	req := func(do string, on bool) func() { return func() { a.do(engine.Req{Do: do, Chat: jid, On: on}, "") } }
	if len(i.asks) > 0 {
		add(true, Row{Header: true, Title: "They want to join"})
		for _, j := range i.asks {
			add(true, Row{Key: "ask" + j, Avatar: j, Title: a.name(j), Sub: "enter to decide", Do: func() {
				answer := func(on bool) func() {
					return func() {
						a.do(engine.Req{Do: "group_answer", Chat: jid, People: []string{j}, On: on}, "")
						for n, x := range i.asks {
							if x == j {
								i.asks = append(i.asks[:n:n], i.asks[n+1:]...)
								break
							}
						}
					}
				}
				a.menu(-1, -1, a.name(j), []Item{{Icon: "󰄬", Name: "Let in", Do: answer(true)}, {Icon: "󰅖", Name: "Decline", Danger: true, Do: answer(false)}})
			}})
		}
	}
	add(may, Row{Header: true, Title: "Group"})
	add(may, Row{Icon: "󰏫", Title: "Change the name", Do: func() {
		a.prompt("Name of the group", "Name", g.Name, "Save", func(s string) string {
			if s == "" {
				return "It needs a name"
			}
			a.do(engine.Req{Do: "group_name", Chat: jid, Text: s}, "")
			return ""
		})
	}})
	add(may, Row{Icon: "󰦨", Title: "Change the description", Do: func() {
		a.show(&Form{Title: "Description", Yes: "Save", Fields: []*Field{{Name: "Description", Kind: "long", Value: g.About}}, Do: func(f *Form) string {
			a.do(engine.Req{Do: "group_about", Chat: jid, Text: f.get("Description")}, "")
			return ""
		}})
	}})
	add(may, Row{Icon: "󰋩", Title: "Change the picture", Do: func() {
		a.pickFile("Choose a picture", func(p string) { a.do(engine.Req{Do: "group_photo", Chat: jid, Path: p}, "Changed") })
	}})
	if admin || !g.AdminsAdd {
		add(true, Row{Icon: "󰌷", Title: "Invitation link", Do: func() {
			a.ask(engine.Req{Do: "group_link", Chat: jid}, func(r engine.Res, err error) {
				if err != nil {
					a.problem(err)
					return
				}
				a.linkBox("Invitation to "+a.name(jid), r.Text, func() { a.do(engine.Req{Do: "group_link", Chat: jid, On: true}, "The old link does not work any more") }, admin)
			})
		}})
	}
	if admin {
		add(true, Row{Header: true, Title: "Only admins can"})
		add(true, Row{Icon: "󰍡", Title: "write messages", Toggle: toggle(g.Announce), Do: req("group_announce", !g.Announce)})
		add(true, Row{Icon: "󰏫", Title: "change the group info", Toggle: toggle(g.Locked), Do: req("group_locked", !g.Locked)})
		add(true, Row{Icon: "󰀔", Title: "add members", Toggle: toggle(g.AdminsAdd), Do: req("group_admins_add", !g.AdminsAdd)})
		add(true, Row{Icon: "󰌾", Title: "let new members in", Toggle: toggle(g.Approval), Do: req("group_approval", !g.Approval)})
	}
	if g.IsParent {
		add(true, Row{Header: true, Title: "Groups in this community"})
		for _, s := range i.subs {
			j, name, _ := strings.Cut(s, "\t")
			add(true, Row{Key: j, Avatar: j, Title: clean(name), Do: func() { a.openChat(j) }, Menu: func(x, y int) {
				a.menu(x, y, "", []Item{{Icon: "󰌸", Name: "Take out of the community", Danger: true, Do: func() {
					a.do(engine.Req{Do: "community_link", Chat: jid, Who: j}, "")
					a.info = a.newInfo(jid)
				}}})
			}})
		}
		add(admin, Row{Icon: "󰐕", Title: "New group in it", Do: func() { a.newGroup(false, jid) }})
		add(admin, Row{Icon: "󰌷", Title: "Add a group you have", Do: func() {
			a.pickChats("Add to the community", "", false, func(c *Chat) bool { return c.Kind == Group && c.Parent == "" }, func(all []string) {
				a.do(engine.Req{Do: "community_link", Chat: jid, Who: all[0], On: true}, "Added")
				a.info = a.newInfo(jid)
			})
		}})
	}
	add(true, Row{Header: true, Title: fmt.Sprintf("%d members", len(g.Members))})
	add(admin || !g.AdminsAdd, Row{Icon: "󰀔", Title: "Add members", Do: func() {
		in := map[string]bool{}
		for _, m := range g.Members {
			in[m.JID] = true
		}
		a.pickPeople("Add to "+a.name(jid), "Add", true, in, func(all []string) {
			a.ask(engine.Req{Do: "group_add", Chat: jid, People: all}, func(r engine.Res, err error) {
				if err != nil {
					a.problem(err)
				} else if len(r.Names) > 0 {
					what := "could not be added"
					if r.Text == "invited" {
						what = "got an invitation instead, because of their privacy settings"
					}
					a.toast("󰋼", strings.Join(r.Names, ", ")+" "+what, "", nil)
				}
			})
		})
	}})
	members := append([]Member(nil), g.Members...)
	rank := func(m Member) int {
		switch {
		case m.JID == a.me:
			return 0
		case m.Owner:
			return 1
		case m.Admin:
			return 2
		}
		return 3
	}
	sort.SliceStable(members, func(x, y int) bool {
		if p, q := rank(members[x]), rank(members[y]); p != q {
			return p < q
		}
		return strings.ToLower(a.name(members[x].JID)) < strings.ToLower(a.name(members[y].JID))
	})
	for _, m := range members {
		role := ""
		if m.Owner {
			role = "owner"
		} else if m.Admin {
			role = "admin"
		}
		menu := func(x, y int) { a.memberMenu(x, y, g, m, admin) }
		add(true, Row{Key: m.JID, Avatar: m.JID, Title: a.name(m.JID), Sub: clean(a.people[m.JID].About), Right: role, Menu: menu, Do: func() { menu(-1, -1) }})
	}
	add(!ch.Left, Row{Header: true, Title: " "})
	add(!ch.Left, Row{Icon: "󰗼", Title: "Leave the group", Danger: true, Do: func() { a.leave(jid) }})
	return out
}

func (a *App) memberMenu(x, y int, g *GroupInfo, m Member, admin bool) {
	if m.JID == a.me {
		a.setPage("settings")
		return
	}
	people := []string{m.JID}
	items := []Item{{Icon: "󰭹", Name: "Write", Do: func() { a.openChat(m.JID) }}, {Icon: "󰋼", Name: "Info", Do: func() { a.openInfo(m.JID) }}}
	if admin && !m.Owner {
		if m.Admin {
			items = append(items, Item{Icon: "󰀦", Name: "Take admin rights", Do: func() { a.do(engine.Req{Do: "group_demote", Chat: g.JID, People: people}, "") }})
		} else {
			items = append(items, Item{Icon: "󰀄", Name: "Make admin", Do: func() { a.do(engine.Req{Do: "group_promote", Chat: g.JID, People: people}, "") }})
		}
		items = append(items, Item{Icon: "󰩹", Name: "Remove from the group", Danger: true, Do: func() {
			a.show(&Ask{Title: "Remove " + a.name(m.JID) + "?", Yes: "Remove", Danger: true, Text: "They can't read new messages.", Do: func() { a.do(engine.Req{Do: "group_remove", Chat: g.JID, People: people}, "") }})
		}})
	}
	a.menu(x, y, a.name(m.JID), items)
}

// gallery shows pictures in rows of three.
func (a *App) gallery(jid string, w int) []Row {
	var all []*Msg
	for _, m := range a.st.Search("", jid, "media", 120) {
		if !m.Once {
			all = append(all, m)
		}
	}
	if len(all) == 0 {
		return []Row{{Header: true, Title: "Nothing here"}}
	}
	per := max(2, (w-2)/13)
	cw := (w - 3) / per
	rows := max(3, (cw-1)*a.pics.cw/a.pics.ch)
	var out []Row
	for n := 0; n < len(all); n += per {
		part := all[n:min(len(all), n+per)]
		out = append(out, Row{Key: "g" + part[0].ID, Rows: rows + 1, Do: func() { a.openMedia(part[0]) }, Custom: func(c *Canvas, x, y, _ int) {
			for i, m := range part {
				px := x + i*cw
				path := m.Media.Path
				cells := a.pics.get(path, nil, cw-1, rows, Rounded, 0)
				if cells == nil {
					cells = a.pics.get("", m.Media.Thumb, cw-1, rows, Rounded, 0)
				}
				if cells == nil {
					c.Fill(px, y, cw-1, rows, a.th.Raised)
				}
				for j := range cells {
					for k, cell := range cells[j] {
						if at := c.at(px+k, y+j); at != nil {
							*at = cell
						}
					}
				}
				if m.Kind != "image" {
					c.Text(px+cw/2-1, y+rows/2, "󰐊", fg(0xffffff))
				}
				c.Hit(Hit{X: px, Y: y, W: cw - 1, H: rows, Key: "gal" + m.ID, Do: func() { a.openMedia(m) }, Menu: func(int, int) { a.jump(m.Chat, m.ID) }})
			}
		}})
	}
	return out
}

type portrait struct{ path, name string }

func (p *portrait) Draw(a *App, c *Canvas) {
	c.Fill(0, 0, c.W, c.H, a.th.Shade)
	c.Hit(Hit{W: c.W, H: c.H, Key: "portrait", Do: a.back})
	cols, rows := a.fitCells(1, 1, c.W-4, c.H-4)
	if cells := a.pics.get(p.path, nil, cols, rows, Rounded, 0); cells != nil {
		for j := range cells {
			for i, cell := range cells[j] {
				if at := c.at((c.W-cols)/2+i, 1+j); at != nil {
					if cell.Style.Bg == None {
						cell.Style.Bg = a.th.Shade
					}
					*at = cell
				}
			}
		}
	}
	name := cut(p.name, c.W-4)
	c.Text((c.W-Width(name))/2, c.H-2, name, fg(a.th.Text).with(Bold))
}
func (p *portrait) Key(a *App, k Key) bool { a.back(); return true }
