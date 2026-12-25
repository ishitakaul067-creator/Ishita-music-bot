package main

import (
	"fmt"
	"strings"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// cmdReport sends a replied-to group message to the configured main owners.
// This provides a manual review path for media the text filter cannot inspect.
func (a *App) cmdReport(m *telegram.Message) {
	if m == nil || m.From == nil {
		return
	}
	if m.Chat.Type != "group" && m.Chat.Type != "supergroup" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Use /report in a group by replying to a message.", nil)
		return
	}
	if m.ReplyToMessage == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Reply to the message you want to report, then send /report.", nil)
		return
	}
	if len(a.ownerIDs) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ No moderators are configured to receive reports.", nil)
		return
	}

	reporter := strings.TrimSpace(m.From.FirstName + " " + m.From.LastName)
	if reporter == "" {
		reporter = "Unknown"
	}
	target := "Unknown"
	if m.ReplyToMessage.From != nil {
		target = strings.TrimSpace(m.ReplyToMessage.From.FirstName + " " + m.ReplyToMessage.From.LastName)
		if target == "" {
			target = "Unknown"
		}
	}
	group := m.Chat.Title
	if group == "" {
		group = "Group"
	}
	header := fmt.Sprintf(
		"🚩 <b>Group message report</b>\n\n📍 Group: %s\n🆔 Chat: <code>%d</code>\n👤 Reporter: <a href=\"tg://user?id=%d\">%s</a> (<code>%d</code>)\n🎯 Reported user: %s\n📝 Message ID: <code>%d</code>",
		htmlEscape(group), m.Chat.ID, m.From.ID, htmlEscape(reporter), m.From.ID,
		htmlEscape(target), m.ReplyToMessage.MessageID,
	)

	delivered := 0
	for ownerID := range a.ownerIDs {
		if _, err := a.tg.SendMessage(ownerID, header, nil); err != nil {
			a.log.Warn("could not deliver report header to owner", "owner_id", ownerID, "err", err)
			continue
		}
		if _, err := a.tg.CopyMessageWithResult(ownerID, m.Chat.ID, m.ReplyToMessage.MessageID); err != nil {
			a.log.Warn("could not copy reported message to owner", "owner_id", ownerID, "err", err)
		}
		delivered++
	}
	if delivered == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ I couldn't deliver the report. Please contact a group admin.", nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "🚩 Report sent to the moderation team for review.", nil)
}
