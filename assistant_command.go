package main

import (
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// cmdAssistant gives the owner a fresh view of the assistant session on every
// playback server. Snapshot deliberately bypasses the cached assistant
// identity, so a newly connected or disconnected session is visible here.
func (a *App) cmdAssistant(m *telegram.Message) {
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "live") {
		return
	}

	msg, err := a.tg.SendMessage(m.Chat.ID, "💜 Checking assistant connections…", nil)
	if err != nil {
		return
	}

	stats := a.router.Snapshot(8 * time.Second)
	if len(stats) == 0 {
		_ = a.tg.EditMessageText(m.Chat.ID, msg.MessageID,
			"💜 <b>Assistant status</b>\n\n⚠️ No playback servers are configured.", nil)
		return
	}

	var b strings.Builder
	b.WriteString("💜 <b>ISHITA MUSIC — ASSISTANT STATUS</b>\n")
	connected, unavailable := 0, 0
	seen := make(map[string]bool)

	for _, s := range stats {
		if s.Video {
			continue
		}
		fmt.Fprintf(&b, "\n<b>Server #%d</b>\n", s.Index)
		if !s.Online {
			unavailable++
			fmt.Fprintf(&b, "❌ Server offline — %s\n", html.EscapeString(s.Note))
			continue
		}
		if s.Assistant == "" {
			unavailable++
			reason := s.Note
			if reason == "" {
				reason = "Assistant session is not connected."
			}
			fmt.Fprintf(&b, "⚠️ <b>Assistant unavailable</b>\n<code>%s</code>\n", html.EscapeString(reason))
			continue
		}
		connected++
		name := strings.TrimPrefix(s.Assistant, "@")
		fmt.Fprintf(&b, "✅ <b>Connected:</b> @%s\n", html.EscapeString(name))
		seen[name] = true
	}

	fmt.Fprintf(&b, "\n━━━━━━━━━━━━━━\n✅ <b>Connected servers:</b> %d\n⚠️ <b>Unavailable:</b> %d", connected, unavailable)
	if len(seen) > 0 {
		var names []string
		for name := range seen {
			names = append(names, "@"+name)
		}
		fmt.Fprintf(&b, "\n👤 <b>Assistant accounts:</b> %s", html.EscapeString(strings.Join(names, ", ")))
	}
	b.WriteString("\n\n<i>This checks the live session connection. Group membership is checked automatically when playback starts.</i>")

	_ = a.tg.EditMessageText(m.Chat.ID, msg.MessageID, b.String(), nil)
}
