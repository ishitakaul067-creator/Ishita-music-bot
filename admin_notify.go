package main

import (
	"strings"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// cmdAdminNotify posts owner announcements only in the Admin Updates group.
// It never sends private messages to additional admins or owners.
func (a *App) cmdAdminNotify(m *telegram.Message, args string) {
	if m == nil || m.From == nil {
		return
	}
	if m.Chat.Type != "private" || !a.isMainOwner(m.From.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 <b>Main owner private chat only.</b>", nil)
		return
	}

	note := strings.TrimSpace(args)
	message := "📢 <b>ᴀᴅᴍɪɴ ɴᴏᴛɪғɪᴄᴀᴛɪᴏɴ</b>\n\n" +
		"<b>ʜᴇʟʟᴏ ᴀᴅᴍɪɴ!</b> 💜\n\n" +
		"You have an important update from <b>Ishita Music Bot</b>."
	if note != "" {
		message += "\n\n📝 <b>Owner's message:</b>\n" + htmlEscape(note)
	}
	message += "\n\nPlease check this group for announcements and important information."

	if _, err := a.tg.SendMessage(adminUpdatesChatID, message, nil); err != nil {
		a.log.Warn("admin notification group delivery failed", "chat_id", adminUpdatesChatID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Could not post in Admin Updates. Check that the bot is an admin in that group.", nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "✅ Admin notification posted in the Admin Updates group. No admin DMs were sent.", nil)
}
