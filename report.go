package main

import (
	"fmt"
	"strings"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// messagePermalink returns a Telegram deep link to the exact message.
// Public groups use their username; private supergroups use Telegram's
// /c/ link format. Basic groups do not have a stable message permalink.
func messagePermalink(chat telegram.Chat, messageID int) string {
	if messageID <= 0 {
		return ""
	}
	if username := strings.TrimSpace(chat.Username); username != "" {
		return fmt.Sprintf("https://t.me/%s/%d", strings.TrimPrefix(username, "@"), messageID)
	}
	id := chat.ID
	if id <= -1000000000000 {
		internalID := strings.TrimPrefix(fmt.Sprintf("%d", id), "-100")
		if internalID != "" {
			return fmt.Sprintf("https://t.me/c/%s/%d", internalID, messageID)
		}
	}
	return ""
}

// cmdReport reports the /report command message itself. No reply or user tag
// is required: the sender of this command is the reported user and the
// original command message is copied to the configured owners.
func (a *App) cmdReport(m *telegram.Message) {
	if m == nil || m.From == nil {
		return
	}
	if m.Chat.Type != "group" && m.Chat.Type != "supergroup" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Use /report in a group.", nil)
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
	group := m.Chat.Title
	if group == "" {
		group = "Group"
	}
	header := fmt.Sprintf(
		"<b><i>🚩 MESSAGE REPORT</i></b>\n\n<b>📍 Group:</b> %s\n<b>🆔 Chat ID:</b> <code>%d</code>\n<b>👤 Reported user:</b> <a href=\"tg://user?id=%d\">%s</a> (<code>%d</code>)\n<b>📝 Message ID:</b> <code>%d</code>",
		htmlEscape(group), m.Chat.ID, m.From.ID, htmlEscape(reporter), m.From.ID, m.MessageID,
	)
	if link := messagePermalink(m.Chat, m.MessageID); link != "" {
		header += fmt.Sprintf("\n🔎 <a href=\"%s\">See message</a>", htmlEscape(link))
	} else {
		header += "\n🔎 See message: unavailable for this basic group"
	}

	delivered := 0
	for ownerID := range a.ownerIDs {
		if _, err := a.tg.SendMessage(ownerID, header, nil); err != nil {
			a.log.Warn("could not deliver report header to owner", "owner_id", ownerID, "err", err)
			continue
		}
		if _, err := a.tg.CopyMessageWithResult(ownerID, m.Chat.ID, m.MessageID); err != nil {
			a.log.Warn("could not copy reported command message to owner", "owner_id", ownerID, "err", err)
		}
		delivered++
	}
	if delivered == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ I couldn't deliver the report. Please contact a group admin.", nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "🚩 Report sent to the moderation team for review.", nil)
}
