package store

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	. "github.com/JuxtaRYCT/wa/internal/model"
)

// ---- Chats ----

// Touch makes sure that a chat exists and moves it up when something newer arrived.
func Touch(tx Tx, jid, name string, at int64) {
	tx.Exec(`INSERT INTO chats(jid, name, at) VALUES (?,?,?) ON CONFLICT DO UPDATE SET at = max(at, excluded.at), name = CASE WHEN excluded.name != '' THEN excluded.name ELSE name END`, jid, name, at)
}

// Set changes one column of a chat.
func Set(tx Tx, jid, column string, value any) error {
	switch column {
	case "name", "unread", "marked", "mentioned", "muted", "pinned", "archived", "locked", "timer", "timer_set", "draft", "parent", "readonly", "left", "community", "complete", "at":
	default:
		panic("no such column: " + column)
	}
	if b, ok := value.(bool); ok {
		value = b2i(b)
	}
	Touch(tx, jid, "", 0)
	_, err := tx.Exec(`UPDATE chats SET `+column+` = ? WHERE jid = ?`, value, jid)
	return err
}

// ReadUpTo is called when you have seen a chat up to a moment (in seconds), here or on another
// device. News of that can come before the messages themselves, so the moment is kept.
func ReadUpTo(tx Tx, jid string, at int64) error {
	var after int
	if err := tx.QueryRow(`SELECT count(*) FROM messages WHERE chat = ? AND mine = 0 AND kind != 'system' AND at > ?`, jid, at).Scan(&after); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE chats SET read_at = ?1, unread = min(unread, ?2), marked = 0, mentioned = CASE WHEN ?2 = 0 THEN 0 ELSE mentioned END WHERE jid = ?3 AND read_at <= ?1`, at, after, jid)
	return err
}

// Arrived counts a new message from somebody else. It says false if you already saw it on another device.
func Arrived(tx Tx, jid string, at int64, forMe bool) bool {
	r, err := tx.Exec(`UPDATE chats SET unread = unread + 1, mentioned = max(mentioned, ?) WHERE jid = ? AND read_at < ?`, b2i(forMe), jid, at)
	if err != nil {
		return false
	}
	n, _ := r.RowsAffected()
	return n > 0
}

// Get reads one number or text of a chat.
func (s *Store) Get(jid, column string, into any) {
	s.DB.QueryRow(`SELECT `+column+` FROM chats WHERE jid = ?`, jid).Scan(into)
}

// Chats returns all chats, pinned ones first, then the newest.
func (s *Store) Chats() []*Chat {
	rows, err := s.DB.Query(`SELECT c.jid, c.name, c.at, c.unread, c.marked, c.mentioned, c.muted, c.pinned, c.archived, c.locked, c.timer, c.draft, c.parent, c.readonly, c.left, c.community,
		coalesce(m.id, ''), coalesce(m.mine, 0), coalesce(m.state, 0), coalesce(m.sender, ''), coalesce(m.body, ''), coalesce(m.at, 0)
		FROM chats c LEFT JOIN messages m ON m.n = (SELECT n FROM messages WHERE chat = c.jid ORDER BY at DESC, n DESC LIMIT 1) WHERE c.jid != ?`, StatusChat)
	if err != nil {
		return nil
	}
	defer rows.Close()
	people := s.People()
	labels := map[string][]string{}
	if l, err := s.DB.Query(`SELECT label, chat FROM labeled WHERE id = '' ORDER BY label`); err == nil {
		for l.Next() {
			var label, chat string
			l.Scan(&label, &chat)
			labels[chat] = append(labels[chat], label)
		}
		l.Close()
	}
	var out []*Chat
	for rows.Next() {
		c := &Chat{}
		var marked, mentioned, archived, locked, readonly, left, community, mine int
		var sender, body string
		var last int64
		if err := rows.Scan(&c.JID, &c.Name, &c.At, &c.Unread, &marked, &mentioned, &c.MutedUntil, &c.Pinned, &archived, &locked, &c.Timer, &c.Draft, &c.Parent, &readonly, &left, &community, &c.LastID, &mine, &c.LastState, &sender, &body, &last); err != nil {
			continue
		}
		c.Marked, c.Mentioned, c.Archived, c.Locked, c.ReadOnly, c.Left, c.LastMine = marked == 1, mentioned == 1, archived == 1, locked == 1, readonly == 1, left == 1, mine == 1
		c.Kind, c.Labels = KindOf(c.JID), labels[c.JID]
		if community == 1 {
			c.Kind = Community
		}
		if c.Kind == Person {
			p, ok := people[c.JID]
			if ok || c.Name == "" {
				p.JID = c.JID
				if n := p.Name(); c.Name == "" || p.Full != "" || p.First != "" || p.Business != "" {
					c.Name = n
				}
			}
		}
		if c.Name == "" {
			c.Name = map[Kind]string{Group: "Group", Channel: "Channel", Broadcast: "Broadcast list", Community: "Community"}[c.Kind]
		}
		if body != "" {
			var m Msg
			if json.Unmarshal([]byte(body), &m) == nil {
				c.Preview = m.Summary()
				for _, j := range m.Mentions {
					user, _, _ := strings.Cut(j, "@")
					p := people[j]
					p.JID = j
					c.Preview = strings.ReplaceAll(c.Preview, "@"+user, "@"+strings.TrimPrefix(p.Name(), "~"))
				}
				if c.Kind == Group && !c.LastMine && m.Kind != "system" && sender != "" {
					p := people[sender]
					p.JID = sender
					c.PreviewBy, _, _ = strings.Cut(strings.TrimPrefix(p.Name(), "~"), " ")
				}
			}
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Pinned > 0) != (b.Pinned > 0) {
			return a.Pinned > 0
		}
		if a.Pinned != b.Pinned {
			return a.Pinned > b.Pinned
		}
		return a.At > b.At
	})
	return out
}

// Waiting counts the chats with something new that is meant to reach you: not muted, not
// archived, no channels. In a muted chat only mentions count.
func (s *Store) Waiting() (chats, mentions int) {
	s.DB.QueryRow(`SELECT count(*), coalesce(sum(mentioned), 0) FROM chats WHERE (unread > 0 OR marked = 1) AND archived = 0 AND locked = 0 AND left = 0 AND community = 0
		AND (muted = 0 OR muted > 0 AND muted < unixepoch() OR mentioned = 1) AND jid NOT LIKE '%@newsletter' AND jid != ?`, StatusChat).Scan(&chats, &mentions)
	return
}

// Unread lists messages from others that you have not seen, newest first.
func (s *Store) Unread(chat string, n int) []*Msg {
	return s.pick(`WHERE m.chat = ? AND m.mine = 0 AND m.kind != 'system' ORDER BY m.at DESC, m.n DESC LIMIT ?`, chat, n)
}

// Last returns the newest message of a chat, or nil.
func (s *Store) Last(chat string) *Msg {
	if all := s.Before(chat, nil, 1); len(all) == 1 {
		return all[0]
	}
	return nil
}

// Merge moves everything of one address to another. WhatsApp uses two addresses for the
// same person, and sometimes says only later that they belong together.
func (s *Store) Merge(from, to string) bool {
	if from == to || from == "" || to == "" {
		return false
	}
	var had int
	s.DB.QueryRow(`SELECT (SELECT count(*) FROM chats WHERE jid = ?1) + (SELECT count(*) FROM messages WHERE sender = ?1) + (SELECT count(*) FROM people WHERE jid = ?1)`, from).Scan(&had)
	if had == 0 {
		return false
	}
	err := s.Batch(func(tx Tx) error {
		var wrong error
		do := func(q string, args ...any) {
			if _, err := tx.Exec(q, args...); err != nil && wrong == nil {
				wrong = err
			}
		}
		do(`INSERT OR IGNORE INTO chats(jid) SELECT ? WHERE EXISTS (SELECT 1 FROM chats WHERE jid = ?)`, to, from)
		do(`UPDATE chats SET at = max(chats.at, o.at), unread = chats.unread + o.unread, pinned = max(chats.pinned, o.pinned), archived = max(chats.archived, o.archived),
			muted = CASE WHEN chats.muted = 0 THEN o.muted ELSE chats.muted END, timer = max(chats.timer, o.timer), timer_set = max(chats.timer_set, o.timer_set),
			read_at = max(chats.read_at, o.read_at)
			FROM (SELECT * FROM chats WHERE jid = ?) AS o WHERE chats.jid = ?`, from, to)
		do(`DELETE FROM chats WHERE jid = ?`, from)
		for _, t := range []string{"messages", "reactions", "receipts", "votes", "pins", "labeled"} {
			do(`UPDATE OR IGNORE `+t+` SET chat = ? WHERE chat = ?`, to, from)
			do(`DELETE FROM `+t+` WHERE chat = ?`, from)
		}
		do(`UPDATE chats SET unread = min(unread, (SELECT count(*) FROM messages WHERE chat = ?1 AND mine = 0 AND kind != 'system' AND at > chats.read_at)) WHERE jid = ?1`, to)
		do(`UPDATE messages SET sender = ? WHERE sender = ?`, to, from)
		do(`UPDATE messages SET body = json_set(body, '$.Sender', ?1, '$.Chat', chat) WHERE sender = ?1`, to)
		do(`UPDATE OR IGNORE reactions SET sender = ? WHERE sender = ?`, to, from)
		for _, t := range []string{"receipts", "votes"} {
			do(`UPDATE OR IGNORE `+t+` SET who = ? WHERE who = ?`, to, from)
		}
		do(`UPDATE calls SET peer = ? WHERE peer = ?`, to, from)
		do(`INSERT INTO people(jid, full, first, push, business, lid) SELECT ?, full, first, push, business, jid FROM people WHERE jid = ?
			ON CONFLICT DO UPDATE SET push = CASE WHEN people.push = '' THEN excluded.push ELSE people.push END, business = CASE WHEN people.business = '' THEN excluded.business ELSE people.business END, lid = excluded.lid`, to, from)
		do(`DELETE FROM people WHERE jid = ?`, from)
		return wrong
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "wa: joining two addresses:", err)
	}
	return err == nil
}

// ---- People ----

// SetPerson fills in what is known; empty values leave things as they are.
func SetPerson(tx Tx, c Contact) {
	if c.JID == "" {
		return
	}
	keep := func(name string) string {
		return name + ` = CASE WHEN excluded.` + name + ` != '' THEN excluded.` + name + ` ELSE ` + name + ` END`
	}
	tx.Exec(`INSERT INTO people(jid, full, first, push, business, about, lid) VALUES (?,?,?,?,?,?,?) ON CONFLICT DO UPDATE SET `+
		strings.Join([]string{keep("full"), keep("first"), keep("push"), keep("business"), keep("about"), keep("lid")}, ", "), c.JID, c.Full, c.First, c.Push, c.Business, c.About, c.LID)
}

func (s *Store) People() map[string]Contact {
	out := map[string]Contact{}
	rows, err := s.DB.Query(`SELECT jid, full, first, push, business, about, lid, blocked FROM people`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c Contact
		var blocked int
		if rows.Scan(&c.JID, &c.Full, &c.First, &c.Push, &c.Business, &c.About, &c.LID, &blocked) == nil {
			c.Blocked = blocked == 1
			out[c.JID] = c
		}
	}
	return out
}
func (s *Store) SetBlocked(all []string) {
	s.Batch(func(tx Tx) error {
		tx.Exec(`UPDATE people SET blocked = 0`)
		for _, j := range all {
			SetPerson(tx, Contact{JID: j})
			tx.Exec(`UPDATE people SET blocked = 1 WHERE jid = ?`, j)
		}
		return nil
	})
}

// SetSeen notes when somebody was last online.
func (s *Store) SetSeen(jid string, at int64) {
	s.DB.Exec(`UPDATE people SET seen = ? WHERE jid = ?`, at, jid)
}
func (s *Store) LastSeen(jid string) (at int64) {
	s.DB.QueryRow(`SELECT seen FROM people WHERE jid = ?`, jid).Scan(&at)
	return
}

// Quiet people don't show their status at the top.
func (s *Store) SetQuiet(jid string, on bool) {
	s.DB.Exec(`INSERT INTO people(jid, quiet) VALUES (?,?) ON CONFLICT DO UPDATE SET quiet = excluded.quiet`, jid, b2i(on))
}
func (s *Store) Quiet() map[string]bool {
	out := map[string]bool{}
	if rows, err := s.DB.Query(`SELECT jid FROM people WHERE quiet = 1`); err == nil {
		defer rows.Close()
		for rows.Next() {
			var j string
			rows.Scan(&j)
			out[j] = true
		}
	}
	return out
}

// ---- Groups, channels, labels, calls, stickers ----

func SetGroup(tx Tx, g *GroupInfo) {
	body, _ := json.Marshal(g)
	tx.Exec(`INSERT OR REPLACE INTO groups VALUES (?,?)`, g.JID, string(body))
	Touch(tx, g.JID, g.Name, 0)
	tx.Exec(`UPDATE chats SET parent = ?, community = ?, timer = ? WHERE jid = ?`, g.Parent, b2i(g.IsParent), g.Timer, g.JID)
}
func (s *Store) Group(jid string) *GroupInfo {
	var body string
	if s.DB.QueryRow(`SELECT body FROM groups WHERE jid = ?`, jid).Scan(&body) != nil {
		return nil
	}
	g := &GroupInfo{}
	if json.Unmarshal([]byte(body), g) != nil {
		return nil
	}
	return g
}
func (s *Store) Groups() []*GroupInfo {
	rows, err := s.DB.Query(`SELECT body FROM groups`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*GroupInfo
	for rows.Next() {
		var body string
		g := &GroupInfo{}
		if rows.Scan(&body) == nil && json.Unmarshal([]byte(body), g) == nil {
			out = append(out, g)
		}
	}
	return out
}

func SetChannel(tx Tx, c *ChannelInfo) {
	body, _ := json.Marshal(c)
	tx.Exec(`INSERT OR REPLACE INTO channels VALUES (?,?)`, c.JID, string(body))
	Touch(tx, c.JID, c.Name, 0)
	tx.Exec(`UPDATE chats SET readonly = ?, muted = ? WHERE jid = ?`, b2i(c.Role != "owner" && c.Role != "admin"), -b2i(c.Muted), c.JID)
}
func (s *Store) Channel(jid string) *ChannelInfo {
	var body string
	c := &ChannelInfo{}
	if s.DB.QueryRow(`SELECT body FROM channels WHERE jid = ?`, jid).Scan(&body) != nil || json.Unmarshal([]byte(body), c) != nil {
		return nil
	}
	return c
}

func (s *Store) Labels() []Label {
	rows, err := s.DB.Query(`SELECT id, name, color FROM labels ORDER BY CAST(id AS INTEGER)`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Label
	for rows.Next() {
		var l Label
		if rows.Scan(&l.ID, &l.Name, &l.Color) == nil {
			out = append(out, l)
		}
	}
	return out
}
func (s *Store) SetLabel(l Label, gone bool) {
	if gone {
		s.DB.Exec(`DELETE FROM labels WHERE id = ?`, l.ID)
		s.DB.Exec(`DELETE FROM labeled WHERE label = ?`, l.ID)
		return
	}
	s.DB.Exec(`INSERT OR REPLACE INTO labels VALUES (?,?,?)`, l.ID, l.Name, l.Color)
}
func (s *Store) PutLabel(label, chat, id string, on bool) {
	if on {
		s.DB.Exec(`INSERT OR IGNORE INTO labeled VALUES (?,?,?)`, label, chat, id)
	} else {
		s.DB.Exec(`DELETE FROM labeled WHERE label = ? AND chat = ? AND id = ?`, label, chat, id)
	}
}

func SetCall(tx Tx, c Call) {
	tx.Exec(`INSERT INTO calls VALUES (?,?,?,?,?,?,?,?) ON CONFLICT DO UPDATE SET outcome = excluded.outcome, seconds = max(seconds, excluded.seconds)`, c.ID, c.Peer, c.At, b2i(c.Video), b2i(c.Group), b2i(c.Mine), c.Outcome, c.Seconds)
}
func (s *Store) Calls(limit int) []Call {
	rows, err := s.DB.Query(`SELECT id, peer, at, video, team, mine, outcome, seconds FROM calls ORDER BY at DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Call
	for rows.Next() {
		var c Call
		var video, team, mine int
		if rows.Scan(&c.ID, &c.Peer, &c.At, &video, &team, &mine, &c.Outcome, &c.Seconds) == nil {
			c.Video, c.Group, c.Mine = video == 1, team == 1, mine == 1
			out = append(out, c)
		}
	}
	return out
}

func (s *Store) Stickers() []Sticker {
	rows, err := s.DB.Query(`SELECT hash, path, favorite, used FROM stickers WHERE path != '' ORDER BY favorite DESC, used DESC LIMIT 200`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Sticker
	for rows.Next() {
		var k Sticker
		var fav int
		if rows.Scan(&k.Hash, &k.Path, &fav, &k.Used) == nil {
			k.Favorite = fav == 1
			out = append(out, k)
		}
	}
	return out
}
func (s *Store) SetSticker(k Sticker, raw []byte) {
	s.DB.Exec(`INSERT INTO stickers VALUES (?,?,?,?,?) ON CONFLICT DO UPDATE SET path = CASE WHEN excluded.path != '' THEN excluded.path ELSE path END, favorite = max(favorite, excluded.favorite), used = max(used, excluded.used), raw = coalesce(excluded.raw, raw)`, k.Hash, k.Path, b2i(k.Favorite), k.Used, raw)
}
