package store

import (
	"fmt"
	"testing"
	"time"

	. "github.com/JuxtaRYCT/wa/internal/model"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestAllWrites(t *testing.T) {
	s := open(t)
	err := s.Batch(func(tx Tx) error {
		Touch(tx, "a@s.whatsapp.net", "", 5)
		Touch(tx, "a@s.whatsapp.net", "", 3)
		for _, c := range []string{"name", "unread", "marked", "mentioned", "muted", "pinned", "archived", "locked", "timer", "draft", "parent", "readonly", "left", "community", "complete"} {
			var v any = 0
			if c == "name" || c == "draft" || c == "parent" {
				v = "x"
			}
			if err := Set(tx, "a@s.whatsapp.net", c, v); err != nil {
				return fmt.Errorf("%s: %w", c, err)
			}
		}
		m := &Msg{Chat: "a@s.whatsapp.net", ID: "1", Sender: "a@s.whatsapp.net", At: 5, Kind: "text", Text: "Grüße aus Zürich"}
		if isNew, err := Put(tx, m, nil); err != nil || !isNew {
			return fmt.Errorf("%v %v", isNew, err)
		}
		SetReceipt(tx, m.Chat, m.ID, "b", Delivered, 1)
		SetReceipt(tx, m.Chat, m.ID, "b", Read, 2)
		SetReceipt(tx, m.Chat, m.ID, "b", Read, 9)
		SetVote(tx, m.Chat, m.ID, "b", []string{"x"}, 5)
		SetVote(tx, m.Chat, m.ID, "b", []string{"y"}, 4) // older, arrives late
		SetPin(tx, m.Chat, m.ID, time.Now().Unix()+100)
		SetCounts(tx, m.Chat, m.ID, map[string]int{"👍": 3})
		SetPerson(tx, Contact{JID: "a@s.whatsapp.net", Full: "Ada", Push: "a"})
		SetPerson(tx, Contact{JID: "a@s.whatsapp.net", Push: "adaa"})
		SetGroup(tx, &GroupInfo{JID: "g@g.us", Name: "G"})
		SetChannel(tx, &ChannelInfo{JID: "c@newsletter", Name: "C", Role: "subscriber"})
		SetCall(tx, Call{ID: "1", Peer: "a", Outcome: "ringing"})
		SetCall(tx, Call{ID: "1", Peer: "a", Outcome: "missed"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m := s.Message("a@s.whatsapp.net", "1")
	if len(m.Votes) != 1 || m.Votes[0].Options[0] != "x" || !m.Pinned || len(m.Reacts) != 1 || m.Reacts[0].N != 3 {
		t.Fatalf("%+v", m)
	}
	if r := s.Receipts(m.Chat, "1"); len(r) != 1 || r[0].Delivered != 1 || r[0].Read != 2 {
		t.Fatalf("%+v", r)
	}
	if p := s.People()["a@s.whatsapp.net"]; p.Full != "Ada" || p.Push != "adaa" {
		t.Fatalf("%+v", p)
	}
	if c := s.Calls(5); len(c) != 1 || c[0].Outcome != "missed" {
		t.Fatalf("%+v", c)
	}
	for _, q := range []string{"zurich", "GRUSSE", "grü", `"`, "a AND b", "* ( )", "zur gru"} {
		found := len(s.Search(q, "", "", 5))
		if want := map[string]int{"zurich": 1, "grü": 1, "zur gru": 1}[q]; found != want && q != "GRUSSE" {
			t.Errorf("%q: %d", q, found)
		}
	}
	s.SetLabel(Label{ID: "1", Name: "x"}, false)
	s.PutLabel("1", "a@s.whatsapp.net", "", true)
	s.SetSticker(Sticker{Hash: "h", Path: "p"}, nil)
	s.SetQuiet("a@s.whatsapp.net", true)
	s.SetBlocked([]string{"a@s.whatsapp.net"})
	if !s.People()["a@s.whatsapp.net"].Blocked || !s.Quiet()["a@s.whatsapp.net"] || len(s.Stickers()) != 1 {
		t.Fatal("lost something")
	}
	for _, c := range s.Chats() {
		if c.JID == "a@s.whatsapp.net" && (len(c.Labels) != 1 || c.At != 5 || c.Name != "Ada") {
			t.Fatalf("%+v", c)
		}
	}
}

// A store from before read_at gets the column, and what was read stays read.
func TestOldStore(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Batch(func(tx Tx) error {
		Touch(tx, "read@x", "", 100)
		Touch(tx, "new@x", "", 100)
		return Set(tx, "new@x", "unread", 2)
	})
	if _, err := s.DB.Exec(`ALTER TABLE chats DROP COLUMN read_at`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for i := 0; i < 2; i++ { // the second time there is nothing to do
		if s, err = Open(dir); err != nil {
			t.Fatal(err)
		}
		var read, fresh int
		s.Get("read@x", "read_at", &read)
		s.Get("new@x", "read_at", &fresh)
		if read != 100 || fresh != 0 {
			t.Fatal(read, fresh)
		}
		s.Close()
	}
}

// The first window and the background process open a new store at the same moment.
func TestOpenTogether(t *testing.T) {
	for round := 0; round < 10; round++ {
		dir, errs := t.TempDir(), make(chan error, 6)
		for i := 0; i < cap(errs); i++ {
			go func() {
				s, err := Open(dir)
				if err == nil {
					err = s.Close()
				}
				errs <- err
			}()
		}
		for i := 0; i < cap(errs); i++ {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPaging(t *testing.T) {
	s := open(t)
	s.Batch(func(tx Tx) error {
		for i := 0; i < 500; i++ { // many in the same second
			Put(tx, &Msg{Chat: "c", ID: fmt.Sprint(i), At: int64(i / 7), Kind: "text", Text: fmt.Sprint(i)}, nil)
		}
		return nil
	})
	var first *Msg
	seen := 499
	for {
		page := s.Before("c", first, 60)
		if len(page) == 0 {
			break
		}
		for i := len(page) - 1; i >= 0; i-- {
			if page[i].ID != fmt.Sprint(seen) {
				t.Fatalf("%s instead of %d", page[i].ID, seen)
			}
			seen--
		}
		first = page[0]
	}
	if seen != -1 {
		t.Fatalf("%d are missing", seen+1)
	}
}

func BenchmarkOpenChat(b *testing.B) {
	s, _ := Open(b.TempDir())
	defer s.Close()
	s.Batch(func(tx Tx) error {
		for c := 0; c < 300; c++ {
			chat := fmt.Sprintf("%d@s.whatsapp.net", c)
			Touch(tx, chat, "", int64(c))
			for i := 0; i < 200; i++ {
				Put(tx, &Msg{Chat: chat, ID: fmt.Sprint(i), At: int64(i), Kind: "text", Text: "some words to find here"}, nil)
			}
		}
		return nil
	})
	b.Run("chats", func(b *testing.B) {
		for b.Loop() {
			s.Chats()
		}
	})
	b.Run("messages", func(b *testing.B) {
		for b.Loop() {
			s.Before("7@s.whatsapp.net", nil, 80)
		}
	})
	b.Run("search", func(b *testing.B) {
		for b.Loop() {
			s.Search("wor", "", "", 60)
		}
	})
}
