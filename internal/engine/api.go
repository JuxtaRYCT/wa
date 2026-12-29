// Package engine talks to WhatsApp and writes what happens into the store. It runs in one
// background process; windows reach it through a socket. For trying things out there is
// also a demo that never leaves the computer.
package engine

import (
	"context"

	. "github.com/JuxtaRYCT/wa/internal/model"
	"github.com/JuxtaRYCT/wa/internal/store"
)

// Req asks the engine to do something. What the fields mean depends on Do, see actions.go.
type Req struct {
	Do      string
	Chat    string
	ID      string
	Who     string
	Text    string
	Path    string
	IDs     []string
	People  []string
	N       int64
	On      bool
	Quote   string // the message that this one answers
	From    string // the chat of that message, if it is another one
	Options map[string]string
}

// Res is the answer.
type Res struct {
	Text  string
	ID    string
	Names []string
	Group *GroupInfo
	Info  *ChannelInfo
	Data  []byte
}

// News tells windows that something changed. They read the rest from the store.
type News struct {
	Kind string // state, chats, chat, typing, presence, call, progress, toast, notify
	Chat string
	ID   string
	Who  string
	Text string
	N    int64
	On   bool
}

// State of the connection, also sent as event "state".
const (
	Starting   = "starting"
	Unlinked   = "unlinked" // Text is the QR code
	Connecting = "connecting"
	Online     = "online"
	Offline    = "offline"
)

// Engine is what the screen needs. There are three: the real one, its remote control in
// other windows, and the demo.
type Engine interface {
	Do(ctx context.Context, r Req) (Res, error)
	Events() <-chan News
	Store() *store.Store
	Close()
}
