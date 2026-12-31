package ui

import (
	"sort"

	"github.com/JuxtaRYCT/wa/internal/engine"
)

// drawPanel shows what is new, then the newest other chats.
func (a *App) drawPanel(c *Canvas) {
	t := a.th
	waiting, _ := a.st.Waiting()
	x := c.Text(1, 0, "󰖣", fg(t.Accent))
	x = c.Text(x+2, 0, "WhatsApp", fg(t.Text).with(Bold))
	line, color := "nothing new", t.Low
	switch {
	case a.state == engine.Unlinked:
		line = "run wa to link your account"
	case a.state == engine.Offline:
		line, color = "offline", t.Yellow
	case a.state != engine.Online:
		line = "connecting"
	case waiting == 1:
		line, color = "1 chat with something new", t.Accent
	case waiting > 1:
		line, color = itoa(waiting)+" chats with something new", t.Accent
	}
	c.Fit(x+2, 0, a.w-x-3, line, fg(color))
	if a.state == engine.Unlinked {
		return
	}
	a.Compact = true
	hide := a.flag("hide_text")
	var rows []Row
	for _, ch := range a.chats {
		if ch.Archived || ch.Locked || ch.Left || ch.Empty() || len(rows) > 60 && ch.Unread == 0 {
			continue
		}
		r := a.chatRow(ch)
		r.Now, r.Menu = false, nil
		if hide && r.SubTint == 0 {
			r.Sub = ""
			if ch.Unread > 0 {
				r.Sub = "New message"
			}
		}
		if ch.Muted() && !ch.Mentioned {
			r.Badge, r.Strong = "", false
		}
		r.Do = func() { a.launch(ch.JID) }
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Badge != "" && rows[j].Badge == "" })
	a.list.set(rows)
	a.list.Draw(a, c, 0, 2, a.w, a.h-2, a.focused)
}
