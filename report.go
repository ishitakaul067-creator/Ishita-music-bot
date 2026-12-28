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

// cmdReport sends a report to the actual creator and administrators of the
// current group. Telegram only allows a bot to DM users who have started it;
// if no admin can receive a DM, the report is posted in the group instead.
func (a *App) cmdReport(m *telegram.Message) {
	if m == nil || m.From == nil {
		return
	}
	if m.Chat.Type != "group" && m.Chat.Type != "supergroup" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Use /report in a group.", nil)
		return
	}

	admins, err := a.tg.GetChatAdministrators(m.Chat.ID)
	if err != nil {
		a.log.Warn("could not get group administrators for report", "chat_id", m.Chat.ID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ I couldn't load this group's admins. Please check that I'm still in the group and try again.", nil)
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

	_, sendErr := a.tg.SendMessage(adminUpdatesChatID, header, nil)
	if sendErr != nil {
		a.log.Warn("could not send group report to admin updates", "chat_id", adminUpdatesChatID, "err", sendErr)
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Report could not be delivered to the Admin Updates group. Please check that the bot is an admin there.", nil)
		return
	}
	if m.MessageID != 0 {
		if _, copyErr := a.tg.CopyMessageWithResult(adminUpdatesChatID, m.Chat.ID, m.MessageID); copyErr != nil {
			a.log.Warn("could not copy reported message to admin updates", "message_id", m.MessageID, "err", copyErr)
		}
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "🚩 Report sent to the Admin Updates group.", nil)
}
