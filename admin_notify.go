package main

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// cmdAdminNotify sends the standard admin update, optionally followed by an
// owner-written note, to every registered additional admin by private DM.
func (a *App) cmdAdminNotify(m *telegram.Message, args string) {
	if m == nil || m.From == nil {
		return
	}
	if m.Chat.Type != "private" || !a.isMainOwner(m.From.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 <b>Main owner private chat only.</b>", nil)
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Database is unavailable.</b> Admin list could not be loaded.", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	admins, err := a.db.ListAdditionalOwners(ctx)
	cancel()
	if err != nil {
		a.log.Warn("admin notification: could not load admins", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Could not load registered admins.</b>", nil)
		return
	}
	if len(admins) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "ℹ️ <b>No registered admins found.</b>", nil)
		return
	}

	note := strings.TrimSpace(args)
	message := "📢 <b>ᴀᴅᴍɪɴ ɴᴏᴛɪғɪᴄᴀᴛɪᴏɴ</b>\n\n" +
		"<b>ʜᴇʟʟᴏ ᴀᴅᴍɪɴ!</b> 💜\n\n" +
		"You have an important update from <b>Ishita Music Bot</b>."
	if note != "" {
		message += "\n\n📝 <b>Owner's message:</b>\n" + htmlEscape(note)
	}
	message += "\n\nPlease join the admin updates group for announcements and important information."

	keyboard := telegram.InlineKeyboard{{
		{Text: "💜 Join Admin Updates", URL: "https://t.me/+hNu6MVDIeuM5ZDVl"},
	}}

	sent, failed := 0, 0
	for _, admin := range admins {
		if admin.UserID <= 0 {
			failed++
			continue
		}
		if _, sendErr := a.tg.SendMessage(admin.UserID, message, keyboard); sendErr != nil {
			failed++
			a.log.Debug("admin notification DM failed", "admin_id", admin.UserID, "err", sendErr)
		} else {
			sent++
		}
		time.Sleep(120 * time.Millisecond)
	}

	result := "📢 <b>Admin notification finished.</b>\n\n" +
		"✅ Sent: <b>" + strconv.Itoa(sent) + "</b>\n" +
		"⚠️ Failed: <b>" + strconv.Itoa(failed) + "</b>\n" +
		"👥 Registered admins: <b>" + strconv.Itoa(len(admins)) + "</b>\n\n" +
		"<i>Admins who have not started the bot in private may not receive the DM.</i>"
	_, _ = a.tg.SendMessage(m.Chat.ID, result, nil)
}
