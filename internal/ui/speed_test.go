package ui

import (
	"fmt"
	"os"
	"testing"
	"time"

	. "github.com/JuxtaRYCT/wa/internal/model"
	"github.com/JuxtaRYCT/wa/internal/store"
)

// crowd is an account that has been used for years.
func crowd(t *testing.T) *bench {
	b := start(t, 200, 52)
	b.d.Store().Batch(func(tx store.Tx) error {
		var members []Member
		for i := 0; i < 11000; i++ {
			j := fmt.Sprintf("4917%09d@s.whatsapp.net", i)
			store.SetPerson(tx, Contact{JID: j, Full: fmt.Sprintf("Person %d", i)})
			if i < 300 {
				members = append(members, Member{JID: j})
			}
			if i < 3000 {
				store.Touch(tx, j, "", int64(i))
				store.Put(tx, &Msg{Chat: j, ID: "x", Sender: j, At: int64(i), Kind: "text", Text: "hello there"}, nil)
			}
		}
		for i := 0; i < 330; i++ {
			g := &GroupInfo{JID: fmt.Sprintf("12036311111%04d@g.us", i), Name: fmt.Sprintf("Group %d", i), Members: members}
			store.SetGroup(tx, g)
			store.Touch(tx, g.JID, g.Name, int64(i))
		}
		return nil
	})
	b.a.reload()
	b.wait()
	return b
}

func TestPanel(t *testing.T) {
	b := start(t, 60, 15)
	var opened []string
	b.a.launch = func(c string) { opened = append(opened, c) }
	b.wait()
	b.has("WhatsApp", "2 chats with something new", "Island trip", "Ada Moreau")
	b.hasNot("Theo Brandt") // archived
	b.shot("panel")
	b.click("Ada Moreau")
	if len(opened) != 1 || opened[0] != jid("0002") {
		t.Fatal(opened)
	}
	b.a.Focus(true)
	b.d.Get(&Msg{Chat: jid("0003"), Sender: jid("0003"), Kind: "text", Text: "psst"})
	b.wait()
	b.has("3 chats with something new", "psst")
	for _, q := range b.d.Asked {
		if q.Do == "focus" || q.Do == "read" || q.Do == "open" {
			t.Fatalf("the panel must not say that you read or are online: %+v", q)
		}
	}
	b.d.Store().SetFact("hide_text", "1")
	b.hasNot("psst")
}

// Drawing has to stay quick with thousands of chats: it happens for every key.
func TestQuick(t *testing.T) {
	if slowedDown {
		t.Skip("times say nothing with the race detector")
	}
	b := crowd(t)
	quick := func(what string, limit time.Duration, f func()) {
		if os.Getenv("CI") != "" {
			limit *= 8 // shared computers are slow, and not evenly
		}
		t.Helper()
		best := time.Hour
		for i := 0; i < 5; i++ {
			at := time.Now()
			f()
			best = min(best, time.Since(at))
		}
		t.Logf("%-28s %6.1f ms", what, float64(best.Microseconds())/1000)
		if best > limit {
			t.Errorf("%s takes %v", what, best)
		}
	}
	draw := func() { b.a.Draw() }
	quick("list of chats", 8*time.Millisecond, draw)
	b.click("Island trip")
	quick("chat", 8*time.Millisecond, draw)
	quick("typing", 8*time.Millisecond, func() { b.a.Press(Key{Name: "a", Text: "a"}); b.a.Draw() })
	b.a.openInfo("4917000000007@s.whatsapp.net")
	b.wait()
	quick("info about a person", 8*time.Millisecond, draw)
	b.a.openInfo("120363111110001@g.us")
	b.wait()
	quick("info about a large group", 8*time.Millisecond, draw)
	b.a.info = nil
	b.keys("<ctrl+t>pers")
	quick("jump", 30*time.Millisecond, draw)
	b.keys("<esc>")
	b.a.focus, b.a.query.focus = "list", true
	b.keys("person 29")
	quick("search", 60*time.Millisecond, draw)
	quick("something new", 80*time.Millisecond, func() { b.a.reload(); b.a.Draw() })
}
