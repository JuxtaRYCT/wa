// Package model has the types that the store, the engine and the screen share.
package model

import (
	"fmt"
	"strings"
	"time"
)

// Kind of a chat.
type Kind string

const (
	Person    Kind = "person"
	Group     Kind = "group"
	Community Kind = "community"
	Channel   Kind = "channel"
	Broadcast Kind = "list" // a broadcast list
	Status    Kind = "status"
)

// StatusChat is the chat in which WhatsApp keeps the status updates of everyone.
const StatusChat = "status@broadcast"

// KindOf tells what a JID belongs to.
func KindOf(jid string) Kind {
	switch {
	case jid == StatusChat:
		return Status
	case strings.HasSuffix(jid, "@g.us"):
		return Group
	case strings.HasSuffix(jid, "@newsletter"):
		return Channel
	case strings.HasSuffix(jid, "@broadcast"):
		return Broadcast
	}
	return Person
}

// Chat is one line in the list of chats.
type Chat struct {
	JID        string
	Kind       Kind
	Name       string
	At         int64 // unix seconds of the last message
	Preview    string
	PreviewBy  string // name of the sender, in groups
	LastID     string
	LastMine   bool
	LastState  int
	Unread     int
	Marked     bool // marked as unread by hand
	Mentioned  bool // somebody mentioned or answered you
	MutedUntil int64
	Pinned     int64
	Archived   bool
	Locked     bool
	Timer      uint32 // disappearing messages, in seconds
	Draft      string
	Parent     string // the community of a group
	ReadOnly   bool   // you can't write here
	Left       bool
	Labels     []string
}

// Muted tells whether the chat makes no noise now.
func (c *Chat) Muted() bool { return c.MutedUntil < 0 || c.MutedUntil > time.Now().Unix() }

// Empty tells whether this is only an entry for a person, without any message. Phones send one
// for everybody you know, and don't show them as chats either.
func (c *Chat) Empty() bool {
	return c.Kind == Person && c.At == 0 && c.LastID == "" && c.Draft == "" && c.Unread == 0 && !c.Marked && c.Pinned == 0
}

// How far a message has come.
const (
	Failed = iota - 1
	Waiting
	Sent
	Delivered
	Read
	Played
)

// Msg is one message. The store keeps it as JSON beside the original from WhatsApp.
type Msg struct {
	Chat   string
	ID     string
	Sender string // the canonical JID
	Mine   bool
	At     int64
	Kind   string // text, image, video, gif, note, audio, voice, file, sticker, place, live, contact, poll, event, invite, call, system, gone, hidden, unknown
	Text   string `json:",omitempty"`
	State  int    `json:",omitempty"`

	Media    *Media    `json:",omitempty"`
	Quote    *Quote    `json:",omitempty"`
	Link     *Link     `json:",omitempty"`
	Poll     *Poll     `json:",omitempty"`
	Event    *Event    `json:",omitempty"`
	Place    *Place    `json:",omitempty"`
	People   []Card    `json:",omitempty"`
	Invite   *Invite   `json:",omitempty"`
	Mentions []string  `json:",omitempty"`
	Buttons  []string  `json:",omitempty"`
	Edited   bool      `json:",omitempty"`
	Starred  bool      `json:",omitempty"`
	Kept     bool      `json:",omitempty"`
	Forward  int       `json:",omitempty"` // how often it was forwarded
	Once     bool      `json:",omitempty"` // view once
	Expires  int64     `json:",omitempty"`
	ServerID int       `json:",omitempty"` // in channels
	Views    int       `json:",omitempty"`
	Color    uint32    `json:",omitempty"` // background of a text status
	KeyChat  string    `json:",omitempty"` // addresses as WhatsApp used them, for answers
	KeyBy    string    `json:",omitempty"`
	Reacts   []React   `json:"-"`
	Votes    []Vote    `json:"-"`
	Pinned   bool      `json:"-"`
	Labels   []string  `json:"-"`
	Seen     bool      `json:"-"` // status: looked at
	Album    []*Msg    `json:"-"`
	Stamp    time.Time `json:"-"`
}

type Media struct {
	Mime    string `json:",omitempty"`
	Name    string `json:",omitempty"`
	Size    int64  `json:",omitempty"`
	W, H    int    `json:",omitempty"`
	Seconds int    `json:",omitempty"`
	Pages   int    `json:",omitempty"`
	Wave    []byte `json:",omitempty"`
	Thumb   []byte `json:",omitempty"`
	Moves   bool   `json:",omitempty"` // an animated sticker
	Path    string `json:",omitempty"` // where the file is, once it is here
}

type Quote struct {
	ID, Sender, Kind, Text string
	Mine                   bool
	Chat                   string `json:",omitempty"` // when it answers a status or a message in another chat
	Thumb                  []byte `json:",omitempty"`
}

type Link struct {
	URL, Title, Text string
	Thumb            []byte `json:",omitempty"`
}

type Poll struct {
	Question string
	Options  []string
	Many     bool // several answers allowed
}

type Vote struct {
	By      string
	Options []string
	At      int64
}

type Event struct {
	Name, Text, Place, Link string
	From, To                int64
	Cancelled               bool
}

type Place struct {
	Lat, Lon      float64
	Name, Address string
	Live          bool
}

type Card struct{ Name, Phone, JID, VCard string }

type Invite struct {
	Group, Code, Name string
	Expires           int64
	Channel           bool
}

type React struct {
	By, Emoji string
	At        int64
	N         int // in channels only the number is known
}

// Person as WhatsApp and your address book know them.
type Contact struct {
	JID, Full, First, Push, Business, About, LID string
	Blocked                                      bool
}

// Name is what to call somebody; ~ marks a name they gave themselves, as on the phone.
func (c Contact) Name() string {
	switch {
	case c.Full != "":
		return c.Full
	case c.First != "":
		return c.First
	case c.Business != "":
		return c.Business
	case c.Push != "":
		return "~" + c.Push
	}
	return Phone(c.JID)
}

// Phone makes a number readable.
func Phone(jid string) string {
	user, server, _ := strings.Cut(jid, "@")
	if server == "lid" {
		return "Somebody"
	}
	if server != "s.whatsapp.net" || user == "" {
		return user
	}
	switch {
	case strings.HasPrefix(user, "91") && len(user) == 12:
		return "+91 " + user[2:7] + " " + user[7:]
	case strings.HasPrefix(user, "1") && len(user) == 11:
		return "+1 " + user[1:4] + " " + user[4:7] + " " + user[7:]
	case strings.HasPrefix(user, "44") && len(user) == 12:
		return "+44 " + user[2:6] + " " + user[6:]
	}
	return "+" + user
}

type Member struct {
	JID, Name, Key string
	Admin, Owner   bool
}

type GroupInfo struct {
	JID, Name, About, Owner, Parent string
	Created                         int64
	Members                         []Member
	Locked                          bool // only admins change the info
	Announce                        bool // only admins write
	Approval                        bool // admins let people in
	AdminsAdd                       bool // only admins add people
	IsParent                        bool // a community
	IsDefault                       bool // the announcements of a community
	Timer                           uint32
}

// Admin tells whether somebody is an admin.
func (g *GroupInfo) Admin(jid string) bool {
	for _, m := range g.Members {
		if m.JID == jid {
			return m.Admin || m.Owner
		}
	}
	return false
}

type ChannelInfo struct {
	JID, Name, About, Link, Role string
	Followers                    int
	Verified, Muted              bool
}

type Call struct {
	ID, Peer string
	At       int64
	Video    bool
	Group    bool
	Mine     bool
	Outcome  string // ringing, missed, declined, answered, elsewhere
	Seconds  int
}

type Label struct {
	ID, Name string
	Color    int
}

type Sticker struct {
	Hash, Path string
	Favorite   bool
	Used       int64
}

// Receipt tells how far a message of yours has come for one person.
type Receipt struct {
	By                      string
	Delivered, Read, Played int64
}

// Length makes "1:05" out of seconds.
func Length(s int) string {
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// Size makes "2.4 MB" out of bytes.
func Size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}

// TimerName names a time for disappearing messages.
func TimerName(s uint32) string {
	switch {
	case s == 0:
		return "off"
	case s%86400 == 0 && s > 86400:
		return fmt.Sprintf("%d days", s/86400)
	case s == 86400:
		return "24 hours"
	}
	return fmt.Sprintf("%d hours", s/3600)
}

// Summary is one line about a message, for the list of chats, quotes and notifications.
func (m *Msg) Summary() string {
	text := strings.Join(strings.Fields(m.Text), " ")
	or := func(icon, word string) string {
		if text != "" {
			return icon + " " + text
		}
		return icon + " " + word
	}
	switch m.Kind {
	case "image":
		if m.Once {
			return "󰈈 Photo, view once"
		}
		return or("󰋩", "Photo")
	case "video":
		if m.Once {
			return "󰈈 Video, view once"
		}
		return or("󰕧", "Video")
	case "gif":
		return or("󰵸", "GIF")
	case "note":
		return "󰕧 Video message"
	case "audio", "voice":
		icon, word := "󰍬", "Voice message"
		if m.Kind == "audio" {
			icon, word = "󰎆", "Audio"
		}
		if m.Media != nil && m.Media.Seconds > 0 {
			word += " " + Length(m.Media.Seconds)
		}
		return icon + " " + word
	case "file":
		if m.Media != nil && m.Media.Name != "" {
			return "󰈔 " + m.Media.Name
		}
		return or("󰈔", "File")
	case "sticker":
		return "󰞅 Sticker"
	case "place":
		if m.Place != nil && m.Place.Name != "" {
			return "󰍎 " + m.Place.Name
		}
		return "󰍎 Location"
	case "live":
		return "󰍎 Live location"
	case "contact":
		if len(m.People) == 1 {
			return "󰀄 " + m.People[0].Name
		}
		return fmt.Sprintf("󰀄 %d contacts", len(m.People))
	case "poll":
		if m.Poll != nil {
			return "󰐟 " + m.Poll.Question
		}
	case "event":
		if m.Event != nil {
			return "󰃭 " + m.Event.Name
		}
	case "invite":
		if m.Invite != nil {
			return "󰡉 Invitation to " + m.Invite.Name
		}
	case "gone":
		return "󰜺 Deleted"
	case "hidden":
		return "󰈈 View once, open it on your phone"
	case "unknown":
		return or("󰘥", "Open this message on your phone")
	}
	return text
}
