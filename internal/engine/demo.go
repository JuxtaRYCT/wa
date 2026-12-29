package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	. "github.com/JuxtaRYCT/wa/internal/model"
	"github.com/JuxtaRYCT/wa/internal/store"
)

// Demo is WhatsApp with made-up people. Nothing leaves the computer. It is there to look
// around without an account, and for the tests.
type Demo struct {
	st    *store.Store
	out   chan News
	mu    sync.Mutex
	Asked []Req // everything that was requested, for the tests
	n     int
	Quiet bool // nobody answers by themselves
	State string
	art   string
}

const demoMe = "15550100001@s.whatsapp.net"

func num(n int) string { return fmt.Sprintf("1555010%04d@s.whatsapp.net", n) }

// NewDemo fills a new store in a folder.
func NewDemo(dir string) (*Demo, error) {
	st, err := store.Open(dir)
	if err != nil {
		return nil, err
	}
	d := &Demo{st: st, out: make(chan News, 1024), State: Online, art: filepath.Join(dir, "art")}
	os.MkdirAll(d.art, 0o700)
	if st.Fact("demo") == "" {
		d.fill()
		st.SetFact("demo", "1")
	}
	return d, nil
}

func (d *Demo) Events() <-chan News { return d.out }
func (d *Demo) Store() *store.Store { return d.st }
func (d *Demo) Close()              { d.st.Close() }
func (d *Demo) Say(n News)          { d.out <- n }

func (d *Demo) id() string { d.n++; return fmt.Sprintf("DEMO%06d%04d", time.Now().Unix()%1000000, d.n) }

// Get puts a message from somebody else into a chat, as if it had just arrived.
func (d *Demo) Get(m *Msg) *Msg {
	d.mu.Lock()
	defer d.mu.Unlock()
	if m.ID == "" {
		m.ID = d.id()
	}
	if m.At == 0 {
		m.At = now()
	}
	d.st.Batch(func(tx store.Tx) error {
		store.Put(tx, m, []byte("demo"))
		store.Touch(tx, m.Chat, "", m.At)
		tx.Exec(`UPDATE chats SET unread = unread + 1 WHERE jid = ?`, m.Chat)
		return nil
	})
	d.out <- News{Kind: "chat", Chat: m.Chat, ID: m.ID, On: true}
	d.out <- News{Kind: "notify", Chat: m.Chat, ID: m.ID, Who: d.name(m.Sender), Text: m.Summary()}
	return m
}

func (d *Demo) name(jid string) string { return strings.TrimPrefix(d.st.People()[jid].Name(), "~") }

func (d *Demo) Do(ctx context.Context, q Req) (Res, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Asked = append(d.Asked, q)
	chat := func(column string, value any) (Res, error) {
		err := d.st.Batch(func(tx store.Tx) error { return store.Set(tx, q.Chat, column, value) })
		d.out <- News{Kind: "chats"}
		return Res{}, err
	}
	edit := func(id string, change func(*Msg)) (Res, error) {
		err := d.st.Batch(func(tx store.Tx) error { _, err := store.Update(tx, q.Chat, id, change); return err })
		d.out <- News{Kind: "chat", Chat: q.Chat, ID: id}
		return Res{}, err
	}
	group := func(change func(*GroupInfo)) (Res, error) {
		g := d.st.Group(q.Chat)
		if g == nil {
			return Res{}, errors.New("this is not a group")
		}
		change(g)
		d.st.Batch(func(tx store.Tx) error { store.SetGroup(tx, g); return nil })
		d.out <- News{Kind: "chats", Chat: q.Chat}
		return Res{Group: g}, nil
	}
	switch q.Do {
	case "state":
		text := ""
		if d.State == Unlinked {
			text = "2@demo-code-that-links-nothing,Zm9yIHRoZSBwaWN0dXJl,b25seQ==,MTIzNDU2Nzg5MA=="
		}
		return Res{ID: demoMe, Text: text, Names: []string{d.State}}, nil
	case "link_phone":
		return Res{Text: "WAWA-DEMO"}, nil
	case "relink", "logout", "presence", "typing", "open", "leave_chat", "played", "focus":
		return Res{}, nil
	case "setting":
		return Res{}, d.st.SetFact(q.Text, q.Who)
	case "read":
		d.st.DB.Exec(`UPDATE chats SET unread = 0, marked = 0, mentioned = 0 WHERE jid = ?`, q.Chat)
		d.out <- News{Kind: "chats"}
		return Res{}, nil
	case "unread":
		return chat("marked", true)
	case "older":
		return Res{Text: "0"}, nil
	case "download":
		m := d.st.Message(q.Chat, q.ID)
		if m == nil || m.Media == nil {
			return Res{}, errors.New("there is no file in this message")
		}
		if m.Media.Path != "" {
			return Res{Text: m.Media.Path}, nil
		}
		path := filepath.Join(d.st.Dir, "media", safeName(q.ID)+ending(m.Media))
		os.MkdirAll(filepath.Dir(path), 0o700)
		switch m.Kind {
		case "voice", "audio":
			run(ctx, "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=220:duration=%d", m.Media.Seconds), "-c:a", "libopus", path)
		case "video", "gif", "note":
			run(ctx, "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=3:size=320x240:rate=15", "-pix_fmt", "yuv420p", path)
		default:
			os.WriteFile(path, []byte("A file of the demo.\n"), 0o600)
		}
		_, err := edit(q.ID, func(o *Msg) { o.Media.Path = path })
		return Res{Text: path}, err
	case "avatar":
		path := filepath.Join(d.art, "face-"+short(q.Who)+".jpg")
		if _, err := os.Stat(path); err != nil {
			return Res{}, nil
		}
		return Res{Text: path}, nil
	case "text", "file", "sticker", "place", "contact", "poll", "event", "status_text":
		m := &Msg{Chat: q.Chat, ID: d.id(), Sender: demoMe, Mine: true, At: now(), Kind: "text", Text: q.Text, State: Sent}
		switch q.Do {
		case "file":
			p, err := prepare(ctx, q.Path, q.Options["kind"], q.Options["hd"] == "yes")
			if err != nil {
				return Res{}, err
			}
			path := filepath.Join(d.st.Dir, "media", m.ID+ending(&Media{Mime: p.mime, Name: p.name}))
			if p.kind != "file" {
				path = filepath.Join(d.st.Dir, "media", m.ID+ending(&Media{Mime: p.mime}))
			}
			os.MkdirAll(filepath.Dir(path), 0o700)
			os.WriteFile(path, p.data, 0o600)
			m.Kind, m.Once = p.kind, q.Options["once"] == "yes"
			m.Media = &Media{Mime: p.mime, Size: int64(len(p.data)), W: p.w, H: p.h, Seconds: p.seconds, Wave: p.wave, Thumb: p.thumb, Path: path}
			if p.kind == "file" {
				m.Media.Name = p.name
			}
		case "sticker":
			m.Kind, m.Text = "sticker", ""
			for _, k := range d.st.Stickers() {
				if k.Hash == q.ID {
					m.Media = &Media{Mime: "image/webp", Path: k.Path, W: 512, H: 512}
				}
			}
			if m.Media == nil {
				return Res{}, errors.New("this sticker is gone")
			}
		case "place":
			lat, e1 := strconv.ParseFloat(q.Options["lat"], 64)
			lon, e2 := strconv.ParseFloat(q.Options["lon"], 64)
			if e1 != nil || e2 != nil {
				return Res{}, errors.New("latitude and longitude look like 48.39 and -4.49")
			}
			m.Kind, m.Text, m.Place = "place", "", &Place{Lat: lat, Lon: lon, Name: q.Text, Address: q.Options["address"]}
		case "contact":
			m.Kind, m.Text = "contact", ""
			for _, j := range q.People {
				m.People = append(m.People, Card{Name: d.name(j), JID: j, Phone: Phone(j)})
			}
		case "poll":
			if q.Text == "" || len(q.IDs) < 2 {
				return Res{}, errors.New("a poll needs a question and 2 to 12 answers")
			}
			m.Kind, m.Text, m.Poll = "poll", "", &Poll{Question: q.Text, Options: q.IDs, Many: q.On}
		case "event":
			from, _ := strconv.ParseInt(q.Options["from"], 10, 64)
			if q.Text == "" || from == 0 {
				return Res{}, errors.New("an event needs a name and a time")
			}
			m.Kind, m.Text, m.Event = "event", "", &Event{Name: q.Text, Text: q.Options["about"], Place: q.Options["place"], Link: q.Options["link"], From: from}
		case "status_text":
			m.Chat, m.Color = StatusChat, uint32(q.N)
			q.Chat = StatusChat
		}
		m.Mentions = q.People
		if q.Do == "contact" {
			m.Mentions = nil
		}
		if q.Quote != "" {
			from := q.From
			if from == "" {
				from = q.Chat
			}
			if o := d.st.Message(from, q.Quote); o != nil {
				m.Quote = &Quote{ID: o.ID, Sender: o.Sender, Kind: o.Kind, Text: o.Summary(), Mine: o.Mine}
				if from != q.Chat {
					m.Quote.Chat = from
				}
			}
		}
		if m.Chat == StatusChat {
			m.Expires = m.At + 86400
		}
		d.st.Batch(func(tx store.Tx) error {
			if m.Chat != StatusChat {
				store.Touch(tx, m.Chat, "", m.At)
			}
			_, err := store.Put(tx, m, []byte("demo"))
			return err
		})
		d.out <- News{Kind: "chat", Chat: m.Chat, ID: m.ID, On: true}
		if !d.Quiet && KindOf(m.Chat) == Person {
			go d.answer(m)
		}
		return Res{ID: m.ID}, nil
	case "vote", "answer_event":
		if q.Do == "answer_event" {
			q.IDs = []string{q.Text}
		}
		d.st.Batch(func(tx store.Tx) error { store.SetVote(tx, q.Chat, q.ID, demoMe, q.IDs, now()+int64(d.n)); return nil })
		d.out <- News{Kind: "chat", Chat: q.Chat, ID: q.ID}
		return Res{}, nil
	case "react":
		d.st.Batch(func(tx store.Tx) error { store.SetReaction(tx, q.Chat, q.ID, demoMe, q.Text, now()); return nil })
		d.out <- News{Kind: "chat", Chat: q.Chat, ID: q.ID}
		return Res{}, nil
	case "edit":
		return edit(q.ID, func(o *Msg) { o.Text, o.Edited, o.Mentions = q.Text, true, q.People })
	case "revoke":
		return edit(q.ID, func(o *Msg) { *o = Msg{Chat: o.Chat, ID: o.ID, Sender: o.Sender, Mine: o.Mine, At: o.At, Kind: "gone"} })
	case "delete":
		d.st.Delete(q.Chat, q.IDs...)
		d.out <- News{Kind: "chat", Chat: q.Chat}
		return Res{}, nil
	case "star":
		for _, id := range q.IDs {
			edit(id, func(o *Msg) { o.Starred = q.On })
		}
		return Res{}, nil
	case "keep":
		return edit(q.ID, func(o *Msg) { o.Kept, o.Expires = q.On, 0 })
	case "pin_message":
		until := int64(0)
		if q.On {
			until = now() + q.N
		}
		d.st.Batch(func(tx store.Tx) error { store.SetPin(tx, q.Chat, q.ID, until); return nil })
		d.out <- News{Kind: "chat", Chat: q.Chat, ID: q.ID}
		return Res{}, nil
	case "forward":
		for _, id := range q.IDs {
			if o := d.st.Message(q.Chat, id); o != nil {
				for _, to := range q.People {
					m := *o
					m.Chat, m.ID, m.Sender, m.Mine, m.At, m.Forward, m.Quote, m.Reacts, m.Votes, m.Starred, m.State = to, d.id(), demoMe, true, now(), o.Forward+1, nil, nil, nil, false, Sent
					d.st.Batch(func(tx store.Tx) error {
						store.Touch(tx, to, "", m.At)
						_, err := store.Put(tx, &m, []byte("demo"))
						return err
					})
					d.out <- News{Kind: "chat", Chat: to, ID: m.ID, On: true}
				}
			}
		}
		return Res{}, nil
	case "retry":
		d.st.DB.Exec(`UPDATE messages SET state = 1 WHERE chat = ? AND id = ?`, q.Chat, q.ID)
		d.out <- News{Kind: "chat", Chat: q.Chat, ID: q.ID}
		return Res{}, nil
	case "pin":
		if q.On {
			return chat("pinned", time.Now().UnixMilli())
		}
		return chat("pinned", 0)
	case "mute":
		if q.N > 0 {
			return chat("muted", now()+q.N)
		}
		return chat("muted", q.N)
	case "archive":
		return chat("archived", q.On)
	case "lock":
		return chat("locked", q.On)
	case "timer":
		chat("timer", q.N)
		m := &Msg{Chat: q.Chat, ID: d.id(), At: now(), Kind: "system", Text: "You turned on disappearing messages. New ones go after " + TimerName(uint32(q.N))}
		if q.N == 0 {
			m.Text = "You turned off disappearing messages"
		}
		d.st.Batch(func(tx store.Tx) error { _, err := store.Put(tx, m, nil); return err })
		d.out <- News{Kind: "chat", Chat: q.Chat, ID: m.ID, On: true}
		return Res{}, nil
	case "clear":
		d.st.Clear(q.Chat, q.On, 0)
		d.out <- News{Kind: "chat", Chat: q.Chat}
		return Res{}, nil
	case "delete_chat", "channel_unfollow":
		d.st.DeleteChat(q.Chat)
		d.out <- News{Kind: "chats"}
		return Res{}, nil
	case "label":
		d.st.PutLabel(q.ID, q.Chat, "", q.On)
		d.out <- News{Kind: "chats"}
		return Res{}, nil
	case "label_message":
		d.st.PutLabel(q.ID, q.Chat, q.IDs[0], q.On)
		return Res{}, nil
	case "label_edit":
		if q.ID == "" {
			q.ID = strconv.Itoa(len(d.st.Labels()) + 1)
		}
		d.st.SetLabel(Label{ID: q.ID, Name: q.Text, Color: int(q.N)}, q.On)
		d.out <- News{Kind: "chats"}
		return Res{ID: q.ID}, nil
	case "check":
		digits := onlyDigits(q.Text)
		if len(digits) < 7 || strings.HasSuffix(digits, "0000") {
			return Res{}, errors.New("+" + digits + " is not on WhatsApp")
		}
		return Res{ID: digits + "@s.whatsapp.net"}, nil
	case "add_contact":
		first, _, _ := strings.Cut(q.Text, " ")
		d.st.Batch(func(tx store.Tx) error {
			store.SetPerson(tx, Contact{JID: q.Who, Full: q.Text, First: first})
			return nil
		})
		d.out <- News{Kind: "chats"}
		return Res{}, nil
	case "person":
		a := About{Contact: d.st.People()[q.Who]}
		a.JID = q.Who
		if a.Business != "" {
			a.Shop, a.Address, a.Email, a.Kinds = true, "3 Harbour Street", "hello@example.com", []string{"Bakery"}
		}
		data, _ := json.Marshal(a)
		return Res{Data: data}, nil
	case "block":
		d.st.DB.Exec(`UPDATE people SET blocked = ? WHERE jid = ?`, q.On, q.Who)
		d.out <- News{Kind: "people"}
		return Res{}, nil
	case "quiet":
		d.st.SetQuiet(q.Who, q.On)
		d.out <- News{Kind: "chats"}
		return Res{}, nil
	case "group":
		return group(func(*GroupInfo) {})
	case "group_create", "community_create":
		g := &GroupInfo{JID: fmt.Sprintf("12036300000%04d@g.us", 100+d.n), Name: q.Text, About: q.Options["about"], Owner: demoMe, Created: now(), Parent: q.Chat, IsParent: q.Do == "community_create", Members: []Member{{JID: demoMe, Admin: true, Owner: true}}}
		d.n++
		for _, j := range q.People {
			g.Members = append(g.Members, Member{JID: j})
		}
		d.st.Batch(func(tx store.Tx) error { store.SetGroup(tx, g); store.Touch(tx, g.JID, g.Name, now()); return nil })
		d.out <- News{Kind: "chats"}
		return Res{ID: g.JID, Group: g}, nil
	case "group_add", "group_remove", "group_promote", "group_demote":
		return group(func(g *GroupInfo) {
			for _, j := range q.People {
				if q.Do == "group_add" {
					g.Members = append(g.Members, Member{JID: j})
				}
				for i := range g.Members {
					if g.Members[i].JID != j {
						continue
					}
					if q.Do == "group_remove" {
						g.Members = append(g.Members[:i:i], g.Members[i+1:]...)
						break
					}
					g.Members[i].Admin = q.Do == "group_promote"
				}
			}
		})
	case "group_leave":
		return chat("left", true)
	case "group_name":
		return group(func(g *GroupInfo) { g.Name = q.Text })
	case "group_about":
		return group(func(g *GroupInfo) { g.About = q.Text })
	case "group_locked":
		return group(func(g *GroupInfo) { g.Locked = q.On })
	case "group_announce":
		return group(func(g *GroupInfo) { g.Announce = q.On })
	case "group_approval":
		return group(func(g *GroupInfo) { g.Approval = q.On })
	case "group_admins_add":
		return group(func(g *GroupInfo) { g.AdminsAdd = q.On })
	case "group_link":
		return Res{Text: "https://chat.whatsapp.com/DemoLink" + map[bool]string{true: "New", false: ""}[q.On]}, nil
	case "group_requests":
		return Res{Names: []string{num(77)}}, nil
	case "community_groups":
		var res Res
		for _, g := range d.st.Groups() {
			if g.Parent == q.Chat {
				res.Names = append(res.Names, g.JID+"\t"+g.Name)
			}
		}
		return res, nil
	case "community_link":
		parent := q.Chat
		if !q.On {
			parent = ""
		}
		q.Chat = q.Who
		return group(func(g *GroupInfo) { g.Parent = parent })
	case "peek":
		if strings.Contains(q.Text, "/channel/") {
			return Res{Info: &ChannelInfo{JID: "120363000000000900@newsletter", Name: "Night trains", About: "Where you can still sleep on rails.", Followers: 48210}}, nil
		}
		return Res{Text: "23", Group: &GroupInfo{JID: "120363000000000800@g.us", Name: "Harbour swimmers", About: "Every morning at seven, whatever the weather."}}, nil
	case "join", "channel_follow":
		if strings.Contains(q.Text, "/channel/") || KindOf(q.Chat) == Channel {
			d.st.Batch(func(tx store.Tx) error {
				store.SetChannel(tx, &ChannelInfo{JID: "120363000000000900@newsletter", Name: "Night trains", Role: "subscriber", Followers: 48211})
				store.Touch(tx, "120363000000000900@newsletter", "Night trains", now())
				return nil
			})
			d.out <- News{Kind: "chats"}
			return Res{ID: "120363000000000900@newsletter"}, nil
		}
		g := &GroupInfo{JID: "120363000000000800@g.us", Name: "Harbour swimmers", Members: []Member{{JID: demoMe}, {JID: num(3), Admin: true}}}
		d.st.Batch(func(tx store.Tx) error { store.SetGroup(tx, g); store.Touch(tx, g.JID, g.Name, now()); return nil })
		d.out <- News{Kind: "chats"}
		return Res{ID: g.JID}, nil
	case "channel_create":
		c := &ChannelInfo{JID: "120363000000000901@newsletter", Name: q.Text, About: q.Options["about"], Role: "owner", Link: "https://whatsapp.com/channel/Demo"}
		d.st.Batch(func(tx store.Tx) error { store.SetChannel(tx, c); store.Touch(tx, c.JID, c.Name, now()); return nil })
		d.out <- News{Kind: "chats"}
		return Res{ID: c.JID, Info: c}, nil
	case "status_seen":
		d.st.SeeStatus(q.ID)
		return Res{}, nil
	case "status_privacy":
		return Res{Text: "contacts"}, nil
	case "profile_name":
		return Res{}, d.st.SetFact("name", q.Text)
	case "profile_about":
		return Res{}, d.st.SetFact("about", q.Text)
	case "contact_link":
		return Res{Text: "https://wa.me/qr/DEMODEMO"}, nil
	case "privacy":
		var out []string
		for _, p := range []string{"last=contacts", "online=all", "profile=contacts", "status=contacts", "readreceipts=all", "groupadd=contacts", "calladd=all", "messages=all", "defense=off"} {
			k, v, _ := strings.Cut(p, "=")
			if s := d.st.Fact("privacy_" + k); s != "" {
				v = s
			}
			out = append(out, k+"="+v)
		}
		return Res{Names: out}, nil
	case "set_privacy":
		return Res{}, d.st.SetFact("privacy_"+q.Text, q.Who)
	case "keep_archived":
		return Res{}, d.st.SetFact("keep_archived", map[bool]string{true: "1", false: "0"}[q.On])
	case "sticker_favorite":
		_, err := d.st.DB.Exec(`UPDATE stickers SET favorite = ? WHERE hash = ?`, q.On, q.ID)
		return Res{}, err
	case "sticker_get":
		return Res{}, nil
	case "sticker_pack":
		return Res{Text: "Demo pack", ID: "0"}, nil
	case "reject_call":
		d.st.DB.Exec(`UPDATE calls SET outcome = 'declined' WHERE id = ?`, q.ID)
		d.out <- News{Kind: "call", ID: q.ID, Text: "declined"}
		return Res{}, nil
	case "accept", "group_answer", "group_photo", "profile_photo", "default_timer", "resolve_link":
		return Res{ID: num(3)}, nil
	}
	return Res{}, errors.New("unknown request: " + q.Do)
}

// answer lets the other side get, read and answer a message.
func (d *Demo) answer(m *Msg) {
	step := func(ms int, n News, state int) {
		time.Sleep(time.Duration(ms) * time.Millisecond)
		if state > 0 {
			d.st.Batch(func(tx store.Tx) error {
				store.SetState(tx, m.Chat, m.ID, state)
				store.SetReceipt(tx, m.Chat, m.ID, m.Chat, state, now())
				return nil
			})
		}
		d.out <- n
	}
	step(500, News{Kind: "receipt", Chat: m.Chat, ID: m.ID}, Delivered)
	step(700, News{Kind: "receipt", Chat: m.Chat, ID: m.ID}, Read)
	step(600, News{Kind: "typing", Chat: m.Chat, Who: m.Chat, Text: "typing"}, 0)
	time.Sleep(1800 * time.Millisecond)
	d.out <- News{Kind: "typing", Chat: m.Chat, Who: m.Chat}
	replies := []string{"Sounds good!", "Ha, I was about to write the same.", "Let me check and get back to you.", "Yes 🙌", "Can we talk about it tonight?"}
	d.Get(&Msg{Chat: m.Chat, Sender: m.Chat, Kind: "text", Text: replies[rand.Intn(len(replies))], State: Sent})
}

// ---- The made-up world ----

func (d *Demo) fill() {
	people := []Contact{
		{JID: demoMe, Full: "You", Push: "Robin"},
		{JID: num(2), Full: "Ada Moreau", First: "Ada", About: "On the boat. Slow answers."}, {JID: num(3), Full: "Kai Lindqvist", First: "Kai", About: "Available"},
		{JID: num(4), Full: "Noor Haddad", First: "Noor", About: "📷 film only"}, {JID: num(5), Full: "Mina Park", First: "Mina"},
		{JID: num(6), Full: "Theo Brandt", First: "Theo", About: "At the gym"}, {JID: num(7), Full: "Mum", First: "Mum"},
		{JID: num(8), Business: "Brot & Meer Bakery", About: "Fresh bread from 6 am"}, {JID: num(9), Push: "Jun"}, {JID: num(77), Push: "Sol"},
	}
	for i, p := range people {
		pic := d.face(i)
		os.WriteFile(filepath.Join(d.art, "face-"+short(p.JID)+".jpg"), asJPEG(pic, 88), 0o600)
	}
	photo := func(n int) string {
		path := filepath.Join(d.art, fmt.Sprintf("photo-%d.jpg", n))
		os.WriteFile(path, asJPEG(scene(n, 960, 640), 90), 0o600)
		return path
	}
	stickers := []string{}
	for n := 0; n < 4; n++ {
		path := filepath.Join(d.art, fmt.Sprintf("sticker-%d.png", n))
		writePNG(path, blob(n))
		stickers = append(stickers, path)
	}
	at := func(days int, clock string) int64 {
		t, _ := time.Parse("15:04", clock)
		n := time.Now()
		v := time.Date(n.Year(), n.Month(), n.Day()-days, t.Hour(), t.Minute(), 0, 0, time.Local)
		if days == 0 && v.After(n) { // keep the order even early in the morning
			v = n.Add(-time.Duration(24*60-(t.Hour()*60+t.Minute())) * time.Second)
		}
		return v.Unix()
	}
	trip, book, club, news := "120363000000000001@g.us", "120363000000000002@g.us", "120363000000000003@g.us", "120363000000000010@newsletter"
	d.st.Batch(func(tx store.Tx) error {
		for _, p := range people {
			store.SetPerson(tx, p)
		}
		member := func(all ...int) (out []Member) {
			out = append(out, Member{JID: demoMe, Admin: true})
			for i, n := range all {
				out = append(out, Member{JID: num(n), Admin: i == 0, Owner: i == 0})
			}
			return
		}
		store.SetGroup(tx, &GroupInfo{JID: trip, Name: "Island trip 🏝", About: "Ferry on Friday at 8:15. Bring a jacket.", Owner: num(2), Created: at(40, "10:00"), Members: member(2, 3, 4, 5)})
		store.SetGroup(tx, &GroupInfo{JID: club, Name: "Harbour neighbourhood", About: "Everything around the harbour", Owner: num(6), Created: at(300, "10:00"), IsParent: true, Members: member(6, 7, 3)})
		store.SetGroup(tx, &GroupInfo{JID: book, Name: "Book club", About: "This month: The Dispossessed", Owner: num(5), Created: at(200, "10:00"), Members: member(5, 2, 9), Parent: club})
		store.SetChannel(tx, &ChannelInfo{JID: news, Name: "Tide & Weather", About: "Tides twice a day", Followers: 12408, Verified: true, Role: "subscriber", Link: "https://whatsapp.com/channel/Demo"})
		n := 0
		put := func(m *Msg) *Msg {
			n++
			m.ID = fmt.Sprintf("DEMO-%04d", n)
			if m.Sender == "" && m.Kind != "system" {
				m.Sender, m.Mine = demoMe, true
				if m.State == 0 {
					m.State = Read
				}
			}
			store.Put(tx, m, []byte("demo"))
			if m.Chat != StatusChat {
				store.Touch(tx, m.Chat, "", m.At)
			}
			return m
		}
		say := func(chat string, who int, when int64, text string) *Msg {
			m := &Msg{Chat: chat, At: when, Kind: "text", Text: text}
			if who > 0 {
				m.Sender = num(who)
			}
			return put(m)
		}
		img := func(chat string, who int, when int64, pic int, text string) *Msg {
			m := &Msg{Chat: chat, At: when, Kind: "image", Text: text, Media: &Media{Mime: "image/jpeg", W: 960, H: 640, Size: 412_000, Path: photo(pic)}}
			if who > 0 {
				m.Sender = num(who)
			}
			return put(m)
		}
		answer := func(m, o *Msg) *Msg {
			m.Quote = &Quote{ID: o.ID, Sender: o.Sender, Kind: o.Kind, Text: o.Summary(), Mine: o.Mine}
			store.Put(tx, m, []byte("demo"))
			return m
		}
		// The group
		put(&Msg{Chat: trip, At: at(3, "09:00"), Kind: "system", Text: "Ada created this group"})
		say(trip, 2, at(3, "09:02"), "Who is in for the island next weekend?")
		say(trip, 3, at(3, "09:10"), "Me! I can bring the big tent")
		say(trip, 0, at(3, "09:12"), "Count me in 🙋")
		poll := put(&Msg{Chat: trip, Sender: num(2), At: at(2, "18:30"), Kind: "poll", Poll: &Poll{Question: "Which ferry?", Options: []string{"Friday 8:15", "Friday 17:40", "Saturday 7:00"}}})
		for i, v := range map[int]int{2: 0, 3: 0, 4: 1, 1: 0} {
			store.SetVote(tx, trip, poll.ID, num(i), []string{poll.Poll.Options[v]}, at(2, "19:00"))
		}
		sea := img(trip, 4, at(1, "20:14"), 1, "Found this spot last summer. Two minutes from the camp site")
		for i, e := range map[int]string{2: "😍", 3: "😍", 5: "🔥", 1: "😍"} {
			store.SetReaction(tx, trip, sea.ID, num(i), e, at(1, "20:20"))
		}
		q := say(trip, 0, at(1, "20:22"), "That is *exactly* what I need right now")
		answer(q, sea)
		put(&Msg{Chat: trip, Sender: num(3), At: at(1, "20:31"), Kind: "voice", Media: &Media{Mime: "audio/ogg; codecs=opus", Seconds: 24, Size: 61_000, Wave: wave(3)}})
		put(&Msg{Chat: trip, Sender: num(5), At: at(0, "08:58"), Kind: "file", Media: &Media{Mime: "application/pdf", Name: "ferry-tickets.pdf", Size: 284_000, Pages: 4}})
		m := say(trip, 5, at(0, "09:01"), "Tickets for everyone. @"+user(demoMe)+" can you print them?")
		m.Mentions = []string{demoMe}
		store.Put(tx, m, []byte("demo"))
		put(&Msg{Chat: trip, At: at(0, "09:05"), Kind: "event", Event: &Event{Name: "Meet at the pier", Text: "By the ticket office", Place: "Pier 3", From: time.Now().Add(80 * time.Hour).Unix()}, State: Read})
		say(trip, 2, at(0, "09:12"), "Packing list:\n- jacket\n- swimwear\n- `headlamp`\n- good mood")
		// Ada
		a := num(2)
		say(a, 2, at(1, "17:05"), "Did you see the light tonight?")
		img(a, 2, at(1, "17:06"), 2, "")
		say(a, 0, at(1, "17:09"), "Wow. From the boat?")
		say(a, 2, at(1, "17:10"), "Yes! Anchored behind the island")
		put(&Msg{Chat: a, Sender: a, At: at(1, "17:11"), Kind: "place", Place: &Place{Lat: 48.3904, Lon: -4.4861, Name: "Anse du Phare", Address: "Behind the lighthouse"}})
		put(&Msg{Chat: a, At: at(0, "08:20"), Kind: "sticker", Media: &Media{Mime: "image/webp", W: 512, H: 512, Path: stickers[0]}})
		l := say(a, 0, at(0, "08:21"), "Read this: https://example.com/knots")
		l.Link = &Link{URL: "https://example.com/knots", Title: "Seven knots you will really use", Text: "And one that only looks good"}
		store.Put(tx, l, []byte("demo"))
		say(a, 2, at(0, "08:40"), "Haha, number four saved me last week")
		say(a, 2, at(0, "08:41"), "Are you coming down to the harbour later?")
		// Others
		k := num(3)
		say(k, 0, at(1, "12:00"), "Can you send me the budget file?")
		put(&Msg{Chat: k, Sender: k, At: at(1, "12:20"), Kind: "file", Text: "Second sheet has the details", Media: &Media{Mime: "application/vnd.ms-excel", Name: "budget 2027.xlsx", Size: 48_200}})
		put(&Msg{Chat: k, At: at(1, "12:24"), Kind: "text", Text: "Perfect, thanks!", State: Delivered})
		put(&Msg{Chat: num(4), Sender: num(4), At: at(0, "07:55"), Kind: "voice", Media: &Media{Mime: "audio/ogg; codecs=opus", Seconds: 42, Size: 99_000, Wave: wave(9)}})
		put(&Msg{Chat: num(4), At: at(0, "08:02"), Kind: "voice", Media: &Media{Mime: "audio/ogg; codecs=opus", Seconds: 8, Size: 19_000, Wave: wave(4)}, State: Played})
		put(&Msg{Chat: num(4), Sender: num(4), At: at(0, "08:05"), Kind: "hidden", Once: true})
		say(num(7), 7, at(1, "19:30"), "Call me when you are home ❤️")
		put(&Msg{Chat: num(7), At: at(1, "21:02"), Kind: "call", Text: "Voice call, 12:41", State: Read})
		say(num(6), 6, at(4, "11:00"), "Squash on Thursday?")
		say(num(6), 0, at(4, "11:30"), "Thursday works")
		say(num(8), 8, at(5, "06:10"), "Your order is ready: 2 × sourdough, 1 × seeded rye. We are open until 18:00.")
		say(book, 5, at(2, "21:00"), "Chapter 6 for Sunday. No spoilers please")
		say(book, 9, at(2, "21:20"), "Too late 😅")
		say(club, 6, at(6, "10:00"), "The harbour festival starts on 4 July")
		for i, t := range []string{"High tide 06:12 (5.1 m), low tide 12:24 (1.3 m)", "High tide 18:41 (5.3 m). Wind south-west 4, gusts 6."} {
			put(&Msg{Chat: news, Sender: news, At: at(0, []string{"05:30", "09:30"}[i]), Kind: "text", Text: t, ServerID: i + 1, Views: 8123 - i*2000})
		}
		store.SetCounts(tx, news, fmt.Sprintf("DEMO-%04d", n), map[string]int{"👍": 214, "🌊": 98, "🙏": 31})
		// Status
		img(StatusChat, 4, now()-7200, 3, "First roll from the new camera")
		put(&Msg{Chat: StatusChat, Sender: num(4), At: now() - 7100, Kind: "text", Text: "Next stop: darkroom", Color: 0xff7a4fb5})
		put(&Msg{Chat: StatusChat, Sender: num(3), At: now() - 3600, Kind: "text", Text: "Anyone up for a run at the harbour?", Color: 0xff2c4a85})
		img(StatusChat, 0, now()-9000, 0, "")
		store.Set(tx, trip, "unread", 3)
		store.Set(tx, trip, "mentioned", true)
		store.Set(tx, trip, "pinned", 2)
		store.Set(tx, a, "unread", 2)
		store.Set(tx, book, "muted", -1)
		store.Set(tx, num(6), "archived", true)
		store.Set(tx, num(4), "timer", 604800)
		store.SetPin(tx, trip, poll.ID, now()+86400*7)
		store.SetReceipt(tx, k, fmt.Sprintf("DEMO-%04d", 23), k, Delivered, at(1, "12:24"))
		for i, c := range []Call{{Peer: num(7), Mine: true, Outcome: "answered", Seconds: 761}, {Peer: num(3), Outcome: "missed", Video: true}, {Peer: trip, Group: true, Outcome: "answered", Seconds: 1804}, {Peer: num(4), Outcome: "declined"}} {
			c.ID, c.At = fmt.Sprintf("CALL%d", i), at(i+1, "21:02")
			store.SetCall(tx, c)
		}
		return nil
	})
	for i, p := range stickers {
		d.st.SetSticker(Sticker{Hash: fmt.Sprintf("demo%d", i), Path: p, Favorite: i == 0, Used: now() - int64(i)*100}, []byte("demo"))
	}
	d.st.SetLabel(Label{ID: "1", Name: "Family", Color: 1}, false)
	d.st.SetLabel(Label{ID: "2", Name: "Trips", Color: 4}, false)
	d.st.PutLabel("1", num(7), "", true)
	d.st.PutLabel("2", trip, "", true)
	d.st.SetFact("name", "Robin")
	d.st.SetFact("about", "Hello from the terminal")
	d.st.SetFact("me", demoMe)
	d.st.SetSeen(num(2), now()-900)
}

func wave(seed int64) []byte {
	r, out := rand.New(rand.NewSource(seed)), make([]byte, 64)
	for i := range out {
		v := 30 + 45*math.Abs(math.Sin(float64(i)/5+float64(seed))) + 25*r.Float64()
		if i%17 > 13 {
			v = 6
		}
		out[i] = byte(min(100, v))
	}
	return out
}

func mixed(a, b color.RGBA, t float64) color.RGBA {
	t = max(0, min(1, t))
	f := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t) }
	return color.RGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 255}
}

// scene paints a landscape: sky, a sun or moon, hills and water.
func scene(n, w, h int) image.Image {
	sets := [][5]color.RGBA{
		{{18, 24, 58, 255}, {196, 92, 140, 255}, {255, 206, 160, 255}, {44, 34, 78, 255}, {20, 18, 48, 255}},
		{{64, 128, 196, 255}, {188, 226, 240, 255}, {255, 250, 224, 255}, {40, 110, 112, 255}, {18, 70, 92, 255}},
		{{36, 20, 70, 255}, {240, 110, 120, 255}, {255, 226, 150, 255}, {88, 38, 92, 255}, {30, 18, 60, 255}},
		{{10, 14, 34, 255}, {52, 76, 132, 255}, {240, 244, 255, 255}, {22, 32, 66, 255}, {8, 12, 28, 255}},
	}
	c, out := sets[n%len(sets)], image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(int64(n + 5)))
	p1, p2, sx, sy := r.Float64()*6, r.Float64()*6, float64(w)*(.3+.4*r.Float64()), float64(h)*.36
	sea := float64(h) * .72
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			X, Y := float64(x), float64(y)
			px := mixed(c[0], c[1], Y/sea)
			if dist := math.Hypot(X-sx, Y-sy); dist < float64(h)*.09 {
				px = c[2]
			} else {
				px = mixed(px, c[2], .6*math.Exp(-(dist-float64(h)*.09)/(float64(h)*.16)))
			}
			u := X / float64(w)
			far := sea - float64(h)*(.10+.07*math.Sin(u*7+p1)+.03*math.Sin(u*19+p2))
			near := sea - float64(h)*(.02+.09*math.Max(0, math.Sin(u*4+p2))+.012*math.Sin(u*41))
			if Y > far {
				px = mixed(c[3], c[1], .35)
			}
			if Y > near {
				px = c[3]
			}
			if Y > sea {
				t := (Y - sea) / (float64(h) - sea)
				px = mixed(mixed(c[1], c[4], .35+.65*t), c[2], .55*math.Exp(-math.Abs(X-sx)/(float64(w)*(.03+.1*t)))*(.5+.5*math.Sin(Y*1.3+2*math.Sin(X/23))))
			}
			out.Set(x, y, px)
		}
	}
	return out
}

func (d *Demo) face(n int) image.Image {
	hues := []color.RGBA{{255, 111, 181, 255}, {110, 168, 255, 255}, {176, 132, 240, 255}, {111, 214, 232, 255}, {127, 214, 160, 255}, {240, 150, 190, 255}, {130, 150, 230, 255}, {240, 220, 130, 255}, {200, 160, 250, 255}, {120, 200, 210, 255}}
	a, b, size := hues[n%len(hues)], hues[(n*3+1)%len(hues)], 192
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			X, Y := float64(x)/float64(size)-.5, float64(y)/float64(size)-.5
			px := mixed(mixed(a, color.RGBA{20, 24, 60, 255}, .35), mixed(b, color.RGBA{20, 24, 60, 255}, .2), Y+.5+.3*math.Sin(X*6+float64(n)))
			if math.Hypot(X, Y+.08) < .17 || math.Hypot(X/1.35, (Y-.46)/1.1) < .27 {
				px = mixed(color.RGBA{250, 244, 255, 255}, a, .15+.2*(Y+.5))
			}
			out.Set(x, y, px)
		}
	}
	return out
}

func blob(n int) image.Image { // a friendly shape as sticker
	size := 256
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	body := []color.RGBA{{255, 111, 181, 255}, {110, 168, 255, 255}, {176, 132, 240, 255}, {127, 214, 160, 255}}[n%4]
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			X, Y := (float64(x)-128)/100, (float64(y)-128)/100
			edge := 1 + .08*math.Sin(math.Atan2(Y, X)*float64(5+n))
			r := math.Hypot(X, Y)
			var px color.RGBA
			switch {
			case r > edge+.08:
				continue
			case r > edge:
				px = color.RGBA{255, 255, 255, 255}
			case math.Hypot(X-.33, Y+.18) < .11, math.Hypot(X+.33, Y+.18) < .11, Y > .15 && Y < .5 && math.Abs(math.Hypot(X, Y-.1)-.36) < .05:
				px = color.RGBA{24, 20, 48, 255}
			default:
				px = mixed(body, color.RGBA{255, 255, 255, 255}, .35-.35*Y)
			}
			out.Set(x, y, px)
		}
	}
	return out
}
