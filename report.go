package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// messagePermalink returns a Telegram deep link when the group supports one.
func messagePermalink(chat *telegram.Chat, messageID int) string {
	if chat == nil || messageID <= 0 {
		return ""
	}
	if strings.TrimSpace(chat.Username) != "" {
		return fmt.Sprintf("https://t.me/%s/%d", strings.TrimPrefix(chat.Username, "@"), messageID)
	}
	id := strconv.FormatInt(chat.ID, 10)
	if strings.HasPrefix(id, "-100") {
		return fmt.Sprintf("https://t.me/c/%s/%d", strings.TrimPrefix(id, "-100"), messageID)
	}
	return ""
}

// cmdReport sends a replied-to group message to the configured main owners.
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
	targetID := int64(0)
	if m.ReplyToMessage.From != nil {
		targetID = m.ReplyToMessage.From.ID
		target = strings.TrimSpace(m.ReplyToMessage.From.FirstName + " " + m.ReplyToMessage.From.LastName)
		if target == "" {
			target = "Unknown"
		}
	}
	group := m.Chat.Title
	if group == "" {
		group = "Group"
	}
	reportedUser := htmlEscape(target)
	if targetID > 0 {
		reportedUser = fmt.Sprintf("<a href=\"tg://user?id=%d\">%s</a>", targetID, htmlEscape(target))
	}
	seeMessage := ""
	if link := messagePermalink(m.Chat, m.ReplyToMessage.MessageID); link != "" {
		seeMessage = fmt.Sprintf("\n🔎 <a href=\"%s\">See message</a>", htmlEscape(link))
	}
	header := fmt.Sprintf(
		"🚩 <b>Group message report</b>\n\n📍 Group: %s\n🆔 Chat: <code>%d</code>\n👤 Reporter: <a href=\"tg://user?id=%d\">%s</a> (<code>%d</code>)\n🎯 Reported user: %s\n📝 Message ID: <code>%d</code>%s",
		htmlEscape(group), m.Chat.ID, m.From.ID, htmlEscape(reporter), m.From.ID,
		reportedUser, m.ReplyToMessage.MessageID, seeMessage,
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
