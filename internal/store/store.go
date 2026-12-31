// Package store keeps chats and messages in one SQLite file. The background process writes
// it, and every open window reads it.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/JuxtaRYCT/wa/internal/model"
	_ "modernc.org/sqlite"
)

type Store struct {
	DB  *sql.DB
	Dir string
}

const schema = `
CREATE TABLE IF NOT EXISTS chats(
  jid TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', at INTEGER NOT NULL DEFAULT 0, unread INTEGER NOT NULL DEFAULT 0,
  marked INTEGER NOT NULL DEFAULT 0, mentioned INTEGER NOT NULL DEFAULT 0, muted INTEGER NOT NULL DEFAULT 0, pinned INTEGER NOT NULL DEFAULT 0,
  archived INTEGER NOT NULL DEFAULT 0, locked INTEGER NOT NULL DEFAULT 0, timer INTEGER NOT NULL DEFAULT 0, timer_set INTEGER NOT NULL DEFAULT 0,
  draft TEXT NOT NULL DEFAULT '', parent TEXT NOT NULL DEFAULT '', readonly INTEGER NOT NULL DEFAULT 0, left INTEGER NOT NULL DEFAULT 0, community INTEGER NOT NULL DEFAULT 0,
  complete INTEGER NOT NULL DEFAULT 0, read_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS messages(
  n INTEGER PRIMARY KEY, chat TEXT NOT NULL, id TEXT NOT NULL, sender TEXT NOT NULL, mine INTEGER NOT NULL, at INTEGER NOT NULL, kind TEXT NOT NULL,
  text TEXT NOT NULL DEFAULT '', state INTEGER NOT NULL DEFAULT 0, starred INTEGER NOT NULL DEFAULT 0, expires INTEGER NOT NULL DEFAULT 0, seen INTEGER NOT NULL DEFAULT 0,
  path TEXT NOT NULL DEFAULT '', body TEXT NOT NULL, raw BLOB, UNIQUE(chat, id));
CREATE INDEX IF NOT EXISTS messages_at ON messages(chat, at, n);
CREATE INDEX IF NOT EXISTS messages_id ON messages(id);
CREATE INDEX IF NOT EXISTS messages_starred ON messages(at) WHERE starred = 1;
CREATE INDEX IF NOT EXISTS messages_expires ON messages(expires) WHERE expires > 0;
CREATE VIRTUAL TABLE IF NOT EXISTS words USING fts5(text, content='messages', content_rowid='n', tokenize='unicode61 remove_diacritics 2', prefix='2 3');
CREATE TRIGGER IF NOT EXISTS words_in AFTER INSERT ON messages BEGIN INSERT INTO words(rowid, text) VALUES (new.n, new.text); END;
CREATE TRIGGER IF NOT EXISTS words_out AFTER DELETE ON messages BEGIN INSERT INTO words(words, rowid, text) VALUES ('delete', old.n, old.text); END;
CREATE TRIGGER IF NOT EXISTS words_new AFTER UPDATE OF text ON messages BEGIN
  INSERT INTO words(words, rowid, text) VALUES ('delete', old.n, old.text); INSERT INTO words(rowid, text) VALUES (new.n, new.text); END;
CREATE TABLE IF NOT EXISTS reactions(chat TEXT, id TEXT, sender TEXT, emoji TEXT, at INTEGER, n INTEGER NOT NULL DEFAULT 1, PRIMARY KEY(chat, id, sender, emoji)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS receipts(chat TEXT, id TEXT, who TEXT, delivered INTEGER NOT NULL DEFAULT 0, read INTEGER NOT NULL DEFAULT 0, played INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(chat, id, who)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS votes(chat TEXT, id TEXT, who TEXT, options TEXT, at INTEGER, PRIMARY KEY(chat, id, who)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS pins(chat TEXT, id TEXT, until INTEGER, PRIMARY KEY(chat, id)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS people(jid TEXT PRIMARY KEY, full TEXT NOT NULL DEFAULT '', first TEXT NOT NULL DEFAULT '', push TEXT NOT NULL DEFAULT '', business TEXT NOT NULL DEFAULT '',
  about TEXT NOT NULL DEFAULT '', lid TEXT NOT NULL DEFAULT '', blocked INTEGER NOT NULL DEFAULT 0, quiet INTEGER NOT NULL DEFAULT 0, seen INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS groups(jid TEXT PRIMARY KEY, body TEXT) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS channels(jid TEXT PRIMARY KEY, body TEXT) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS calls(id TEXT PRIMARY KEY, peer TEXT, at INTEGER, video INTEGER, team INTEGER, mine INTEGER, outcome TEXT, seconds INTEGER) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS labels(id TEXT PRIMARY KEY, name TEXT, color INTEGER) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS labeled(label TEXT, chat TEXT, id TEXT NOT NULL DEFAULT '', PRIMARY KEY(label, chat, id)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS stickers(hash TEXT PRIMARY KEY, path TEXT, favorite INTEGER NOT NULL DEFAULT 0, used INTEGER NOT NULL DEFAULT 0, raw BLOB) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS facts(key TEXT PRIMARY KEY, value TEXT) WITHOUT ROWID;
`

// Open opens or creates the store in a folder that only you can read.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "messages.db")
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		f.Close()
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(8000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	// A window and the background process may both be making or changing it right now
	for i := 0; ; i++ {
		if err = prepare(db); err == nil {
			break
		} else if i > 60 {
			db.Close()
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return &Store{DB: db, Dir: dir}, nil
}

func prepare(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	// Stores from before read_at: chats without news were read up to their end
	var known int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('chats') WHERE name = 'read_at'`).Scan(&known); err != nil || known == 1 {
		return err
	}
	return (&Store{DB: db}).Batch(func(tx Tx) error {
		if _, err := tx.Exec(`ALTER TABLE chats ADD COLUMN read_at INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE chats SET read_at = at WHERE unread = 0`)
		return err
	})
}

func (s *Store) Close() error { return s.DB.Close() }

// Everything that writes takes one of these, so that many messages can share a transaction.
type Tx interface {
	Exec(string, ...any) (sql.Result, error)
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

// Batch runs many writes as one.
func (s *Store) Batch(run func(Tx) error) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	if err = run(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- Facts: small settings and memories ----

func (s *Store) Fact(key string) string {
	var v string
	s.DB.QueryRow(`SELECT value FROM facts WHERE key = ?`, key).Scan(&v)
	return v
}
func (s *Store) SetFact(key, value string) error {
	_, err := s.DB.Exec(`INSERT INTO facts VALUES (?, ?) ON CONFLICT DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// ---- Messages ----

// Put adds a message or replaces it. Known things that the new version doesn't know stay.
func Put(tx Tx, m *Msg, raw []byte) (isNew bool, err error) {
	var had int
	var state, starred int
	var path string
	tx.QueryRow(`SELECT 1, state, starred, path FROM messages WHERE chat = ? AND id = ?`, m.Chat, m.ID).Scan(&had, &state, &starred, &path)
	if had == 1 {
		m.State = max(m.State, state)
		m.Starred = m.Starred || starred == 1
	}
	if m.Media != nil && m.Media.Path == "" {
		m.Media.Path = path
	}
	if m.Media != nil {
		path = m.Media.Path
	}
	body, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	search := m.Text
	switch {
	case m.Poll != nil:
		search = m.Poll.Question + " " + strings.Join(m.Poll.Options, " ")
	case m.Event != nil:
		search = m.Event.Name + " " + m.Event.Text
	case m.Media != nil && m.Media.Name != "":
		search = strings.TrimSpace(m.Media.Name + " " + m.Text)
	case m.Place != nil:
		search = m.Place.Name + " " + m.Place.Address + " " + m.Text
	}
	_, err = tx.Exec(`INSERT INTO messages(chat, id, sender, mine, at, kind, text, state, starred, expires, path, body, raw) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(chat, id) DO UPDATE SET kind = excluded.kind, text = excluded.text, state = excluded.state, starred = excluded.starred, expires = excluded.expires, path = excluded.path, body = excluded.body, raw = coalesce(excluded.raw, raw)`,
		m.Chat, m.ID, m.Sender, b2i(m.Mine), m.At, m.Kind, search, m.State, b2i(m.Starred), m.Expires, path, string(body), raw)
	return had == 0, err
}

const columns = `m.chat, m.id, m.state, m.starred, m.seen, m.path, m.body`

func scan(rows *sql.Rows) ([]*Msg, error) {
	defer rows.Close()
	var out []*Msg
	for rows.Next() {
		m, err := scanOne(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func scanOne(r interface{ Scan(...any) error }) (*Msg, error) {
	var chat, id, path, body string
	var state, starred, seen int
	if err := r.Scan(&chat, &id, &state, &starred, &seen, &path, &body); err != nil {
		return nil, err
	}
	m := &Msg{}
	if err := json.Unmarshal([]byte(body), m); err != nil {
		return nil, err
	}
	m.Chat, m.ID, m.State, m.Starred, m.Seen = chat, id, state, starred == 1, seen == 1
	if m.Media != nil {
		m.Media.Path = path
	}
	return m, nil
}

// Message returns one message with its reactions and votes, or nil.
func (s *Store) Message(chat, id string) *Msg {
	m, err := scanOne(s.DB.QueryRow(`SELECT `+columns+` FROM messages m WHERE m.chat = ? AND m.id = ?`, chat, id))
	if err != nil {
		return nil
	}
	s.dress(chat, []*Msg{m})
	return m
}

// Raw returns the message as WhatsApp sent it.
func (s *Store) Raw(chat, id string) []byte {
	var raw []byte
	s.DB.QueryRow(`SELECT raw FROM messages WHERE chat = ? AND id = ?`, chat, id).Scan(&raw)
	return raw
}

// Before returns up to n messages that are older than a time and place, oldest first.
// Zero means the newest ones.
func (s *Store) Before(chat string, m *Msg, n int) []*Msg {
	at, row := int64(1)<<60, int64(1)<<60
	if m != nil {
		s.DB.QueryRow(`SELECT at, n FROM messages WHERE chat = ? AND id = ?`, m.Chat, m.ID).Scan(&at, &row)
	}
	rows, err := s.DB.Query(`SELECT `+columns+` FROM messages m WHERE m.chat = ? AND (m.at, m.n) < (?, ?) ORDER BY m.at DESC, m.n DESC LIMIT ?`, chat, at, row, n)
	if err != nil {
		return nil
	}
	out, _ := scan(rows)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	s.dress(chat, out)
	return out
}

// After returns up to n messages that are newer than one.
func (s *Store) After(chat string, m *Msg, n int) []*Msg {
	var at, row int64
	s.DB.QueryRow(`SELECT at, n FROM messages WHERE chat = ? AND id = ?`, chat, m.ID).Scan(&at, &row)
	rows, err := s.DB.Query(`SELECT `+columns+` FROM messages m WHERE m.chat = ? AND (m.at, m.n) > (?, ?) ORDER BY m.at, m.n LIMIT ?`, chat, at, row, n)
	if err != nil {
		return nil
	}
	out, _ := scan(rows)
	s.dress(chat, out)
	return out
}

// dress adds reactions, votes and pins.
func (s *Store) dress(chat string, all []*Msg) {
	if len(all) == 0 {
		return
	}
	at := map[string]*Msg{}
	marks := make([]string, 0, len(all))
	args := []any{chat}
	for _, m := range all {
		at[m.ID] = m
		marks = append(marks, "?")
		args = append(args, m.ID)
	}
	in := " chat = ? AND id IN (" + strings.Join(marks, ",") + ")"
	if rows, err := s.DB.Query(`SELECT id, sender, emoji, at, n FROM reactions WHERE`+in+` ORDER BY at`, args...); err == nil {
		for rows.Next() {
			var id string
			var r React
			if rows.Scan(&id, &r.By, &r.Emoji, &r.At, &r.N) == nil {
				at[id].Reacts = append(at[id].Reacts, r)
			}
		}
		rows.Close()
	}
	if rows, err := s.DB.Query(`SELECT id, who, options, at FROM votes WHERE`+in, args...); err == nil {
		for rows.Next() {
			var id, options string
			var v Vote
			if rows.Scan(&id, &v.By, &options, &v.At) == nil {
				json.Unmarshal([]byte(options), &v.Options)
				at[id].Votes = append(at[id].Votes, v)
			}
		}
		rows.Close()
	}
	if rows, err := s.DB.Query(`SELECT id FROM pins WHERE`+in+` AND until > unixepoch()`, args...); err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				at[id].Pinned = true
			}
		}
		rows.Close()
	}
}

// Update changes a message that is there.
func Update(tx Tx, chat, id string, change func(*Msg)) (*Msg, error) {
	m, err := scanOne(tx.QueryRow(`SELECT `+columns+` FROM messages m WHERE m.chat = ? AND m.id = ?`, chat, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	change(m)
	path := ""
	if m.Media != nil {
		path = m.Media.Path
	}
	body, _ := json.Marshal(m)
	text := m.Text
	if m.Media != nil && m.Media.Name != "" {
		text = strings.TrimSpace(m.Media.Name + " " + m.Text)
	}
	_, err = tx.Exec(`UPDATE messages SET kind = ?, text = ?, state = ?, starred = ?, expires = ?, path = ?, body = ? WHERE chat = ? AND id = ?`, m.Kind, text, m.State, b2i(m.Starred), m.Expires, path, string(body), chat, id)
	return m, err
}

// SetState moves a message forward, never back.
func SetState(tx Tx, chat, id string, state int) {
	tx.Exec(`UPDATE messages SET state = ? WHERE chat = ? AND id = ? AND state < ?`, state, chat, id, state)
}

// SetReceipt notes who got or read a message.
func SetReceipt(tx Tx, chat, id, who string, state int, at int64) {
	column := map[int]string{Delivered: "delivered", Read: "read", Played: "played"}[state]
	if column != "" {
		tx.Exec(`INSERT INTO receipts(chat, id, who, `+column+`) VALUES (?,?,?,?) ON CONFLICT DO UPDATE SET `+column+` = excluded.`+column+` WHERE `+column+` = 0`, chat, id, who, at)
	}
}

func (s *Store) Receipts(chat, id string) []Receipt {
	rows, err := s.DB.Query(`SELECT who, delivered, read, played FROM receipts WHERE chat = ? AND id = ? ORDER BY max(read, played, delivered) DESC`, chat, id)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Receipt
	for rows.Next() {
		var r Receipt
		if rows.Scan(&r.By, &r.Delivered, &r.Read, &r.Played) == nil {
			out = append(out, r)
		}
	}
	return out
}

// SetReaction sets what one person reacted with; nothing takes it away.
func SetReaction(tx Tx, chat, id, by, emoji string, at int64) {
	tx.Exec(`DELETE FROM reactions WHERE chat = ? AND id = ? AND sender = ?`, chat, id, by)
	if emoji != "" {
		tx.Exec(`INSERT OR REPLACE INTO reactions(chat, id, sender, emoji, at) VALUES (?,?,?,?,?)`, chat, id, by, emoji, at)
	}
}

// SetCounts is for channels, where only the numbers are known.
func SetCounts(tx Tx, chat, id string, counts map[string]int) {
	tx.Exec(`DELETE FROM reactions WHERE chat = ? AND id = ? AND sender = ''`, chat, id)
	for emoji, n := range counts {
		tx.Exec(`INSERT OR REPLACE INTO reactions(chat, id, sender, emoji, at, n) VALUES (?,?,'',?,0,?)`, chat, id, emoji, n)
	}
}

func SetVote(tx Tx, chat, id, by string, options []string, at int64) {
	body, _ := json.Marshal(options)
	tx.Exec(`INSERT INTO votes VALUES (?,?,?,?,?) ON CONFLICT DO UPDATE SET options = excluded.options, at = excluded.at WHERE excluded.at >= at`, chat, id, by, string(body), at)
}

func SetPin(tx Tx, chat, id string, until int64) {
	if until == 0 {
		tx.Exec(`DELETE FROM pins WHERE chat = ? AND id = ?`, chat, id)
	} else {
		tx.Exec(`INSERT OR REPLACE INTO pins VALUES (?,?,?)`, chat, id, until)
	}
}

func (s *Store) Pins(chat string) []*Msg {
	return s.pick(`JOIN pins p ON p.chat = m.chat AND p.id = m.id WHERE m.chat = ? AND p.until > unixepoch() ORDER BY m.at DESC`, chat)
}

func (s *Store) pick(where string, args ...any) []*Msg {
	rows, err := s.DB.Query(`SELECT `+columns+` FROM messages m `+where, args...)
	if err != nil {
		return nil
	}
	out, _ := scan(rows)
	return out
}

// Delete removes messages here, with the files that were downloaded for them.
func (s *Store) Delete(chat string, ids ...string) {
	for _, id := range ids {
		var path string
		s.DB.QueryRow(`SELECT path FROM messages WHERE chat = ? AND id = ?`, chat, id).Scan(&path)
		s.forget(path)
		s.DB.Exec(`DELETE FROM messages WHERE chat = ? AND id = ?`, chat, id)
		for _, t := range []string{"reactions", "receipts", "votes", "pins"} {
			s.DB.Exec(`DELETE FROM `+t+` WHERE chat = ? AND id = ?`, chat, id)
		}
	}
}

// forget deletes a file, but only from the folder for downloads.
func (s *Store) forget(path string) {
	if path != "" && strings.HasPrefix(path, filepath.Join(s.Dir, "media")+string(filepath.Separator)) {
		os.Remove(path)
	}
}

// Clear empties a chat. Starred messages can stay.
func (s *Store) Clear(chat string, keepStarred bool, until int64) {
	where, args := `chat = ?`, []any{chat}
	if keepStarred {
		where += ` AND starred = 0`
	}
	if until > 0 {
		where += ` AND at <= ?`
		args = append(args, until)
	}
	rows, err := s.DB.Query(`SELECT id FROM messages WHERE `+where, args...)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	s.Delete(chat, ids...)
}

// DeleteChat removes a chat and all that is in it.
func (s *Store) DeleteChat(chat string) {
	s.Clear(chat, false, 0)
	s.DB.Exec(`DELETE FROM chats WHERE jid = ?`, chat)
}

// Expire removes messages whose time is over; it returns the chats that changed.
func (s *Store) Expire(now time.Time) []string {
	rows, err := s.DB.Query(`SELECT chat, id FROM messages WHERE expires > 0 AND expires <= ? UNION ALL SELECT chat, id FROM messages WHERE chat = ? AND at < ?`, now.Unix(), StatusChat, now.Add(-24*time.Hour).Unix())
	if err != nil {
		return nil
	}
	old := map[string][]string{}
	for rows.Next() {
		var chat, id string
		rows.Scan(&chat, &id)
		old[chat] = append(old[chat], id)
	}
	rows.Close()
	var out []string
	for chat, ids := range old {
		s.Delete(chat, ids...)
		out = append(out, chat)
	}
	return out
}

// Search finds messages by the beginnings of words, newest first. Filters: a chat, a kind.
func (s *Store) Search(text, chat, kind string, limit int) []*Msg {
	where, args := []string{}, []any{}
	from := ""
	if words := strings.Fields(text); len(words) > 0 {
		for i, w := range words {
			words[i] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"*`
		}
		from = `JOIN words ON words.rowid = m.n `
		where, args = append(where, `words MATCH ?`), append(args, strings.Join(words, " "))
	}
	if chat != "" {
		where, args = append(where, `m.chat = ?`), append(args, chat)
	} else {
		where = append(where, `m.chat != '`+StatusChat+`'`)
	}
	switch kind {
	case "":
	case "media":
		where = append(where, `m.kind IN ('image', 'video', 'gif', 'note')`)
	case "links":
		where = append(where, `(m.text LIKE '%http://%' OR m.text LIKE '%https://%')`)
	case "files":
		where = append(where, `m.kind IN ('file', 'audio')`)
	case "starred":
		where = append(where, `m.starred = 1`)
	default:
		where, args = append(where, `m.kind = ?`), append(args, kind)
	}
	where = append(where, `m.kind NOT IN ('system', 'gone')`)
	return s.pick(from+`WHERE `+strings.Join(where, " AND ")+` ORDER BY m.at DESC, m.n DESC LIMIT ?`, append(args, limit)...)
}

// Statuses returns the updates of the last day, oldest first.
func (s *Store) Statuses() []*Msg {
	all := s.pick(`WHERE m.chat = ? AND m.at > ? AND m.kind NOT IN ('gone', 'system') ORDER BY m.at, m.n`, StatusChat, time.Now().Add(-24*time.Hour).Unix())
	s.dress(StatusChat, all)
	return all
}
func (s *Store) SeeStatus(id string) {
	s.DB.Exec(`UPDATE messages SET seen = 1 WHERE chat = ? AND id = ?`, StatusChat, id)
}

// Usage tells how much space the downloads of each chat take.
func (s *Store) Usage() map[string]int64 {
	out := map[string]int64{}
	rows, err := s.DB.Query(`SELECT chat, path FROM messages WHERE path != ''`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var chat, path string
		rows.Scan(&chat, &path)
		if f, err := os.Stat(path); err == nil && strings.HasPrefix(path, s.Dir) {
			out[chat] += f.Size()
		}
	}
	return out
}

// DropFiles deletes the downloads of a chat, not the messages.
func (s *Store) DropFiles(chat string) {
	rows, err := s.DB.Query(`SELECT path FROM messages WHERE chat = ? AND path != ''`, chat)
	if err != nil {
		return
	}
	var all []string
	for rows.Next() {
		var p string
		rows.Scan(&p)
		all = append(all, p)
	}
	rows.Close()
	for _, p := range all {
		s.forget(p)
	}
	s.DB.Exec(`UPDATE messages SET path = '' WHERE chat = ?`, chat)
}
