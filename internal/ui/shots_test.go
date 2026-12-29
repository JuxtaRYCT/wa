package ui

import (
	"os"
	"testing"

	"github.com/JuxtaRYCT/wa/internal/engine"
	. "github.com/JuxtaRYCT/wa/internal/model"
)

// TestShots walks through all screens and writes pictures of them when WA_SHOTS is set.
func TestShots(t *testing.T) {
	if os.Getenv("WA_SHOTS") == "" {
		t.Skip("only for pictures")
	}
	one := func(name string, w, h int, f func(b *bench)) {
		t.Run(name, func(t *testing.T) { b := start(t, w, h); f(b); b.shot(name) })
	}
	one("group", 180, 50, func(b *bench) { b.click("Island trip") })
	one("ada", 180, 50, func(b *bench) { b.click("Ada Moreau"); b.click("󰋼") })
	one("menu", 150, 44, func(b *bench) { b.click("Ada Moreau"); b.right("Yes! Anchored") })
	one("emoji", 150, 44, func(b *bench) { b.click("Kai Lindqvist"); b.keys("<ctrl+e>") })
	one("info", 180, 50, func(b *bench) { b.click("Island trip"); b.keys("<ctrl+d>") })
	one("status", 150, 44, func(b *bench) { b.keys("<alt+2>"); b.click("Noor Haddad") })
	one("settings", 150, 44, func(b *bench) { b.keys("<alt+7>") })
	one("poll", 150, 44, func(b *bench) {
		b.click("Island trip")
		b.click("Which ferry?")
		b.click("Friday 17:40")
	})
	one("link", 150, 44, func(b *bench) {
		b.d.State = engine.Unlinked
		b.d.Say(engine.News{Kind: "state", Who: engine.Unlinked, Text: "2@demo-code-that-links-nothing,Zm9yIHRoZSBwaWN0dXJl,b25seQ==,MTIzNDU2Nzg5MA=="})
		b.wait()
	})
	one("narrow", 60, 40, func(b *bench) { b.click("Ada Moreau") })
	one("light", 150, 44, func(b *bench) { b.a.th = Themes[2]; b.a.blocks = map[*Msg]*block{}; b.click("Noor Haddad") })
	one("search", 150, 44, func(b *bench) { b.keys("/ferry") })
}
