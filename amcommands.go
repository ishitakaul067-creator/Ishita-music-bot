package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

const amCommandsAdminKey = "2511"

func (a *App) isBotAdmin(userID int64) bool {
	if userID == 0 { return false }
	if a.isMainOwner(userID) { return true }
	if a.db == nil { return false }
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	owner, err := a.db.GetAdditionalOwner(ctx, userID)
	return err == nil && owner != nil
}

func (a *App) cmdSetAMCommandCode(m *telegram.Message, args string) {
	if m == nil || m.From == nil || !a.isMainOwner(m.From.ID) {
		if m != nil { _, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Main owner only.", nil) }
		return
	}
	if m.Chat.Type != "private" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔐 Set the owner access code in the bot's private chat.", nil)
		return
	}
	code := strings.TrimSpace(args)
	if len(code) < 6 || len(code) > 64 || strings.ContainsAny(code, " \t\n\r") {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: <code>/setamcmd NEW_CODE</code>\nUse 6–64 characters with no spaces. Avoid birthdays or easy PINs.", nil)
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database is unavailable; the code was not saved.", nil)
		return
	}
	digest := sha256.Sum256([]byte(code))
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := a.db.SetAMCommandCode(ctx, hex.EncodeToString(digest[:])); err != nil {
		a.log.Warn("owner command code save failed", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Could not save the access code.", nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "🔐 <b>Owner-only access code updated.</b>\nThe code is stored as a hash, not plain text. Share it only with trusted admins.", nil)
}

func (a *App) cmdAMCommands(m *telegram.Message, args string) {
	if m == nil || m.From == nil { return }
	if !a.isBotAdmin(m.From.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 This command is unavailable.", nil)
		return
	}
	if strings.TrimSpace(args) == amCommandsAdminKey {
		_, _ = a.tg.SendMessage(m.Chat.ID, amCommandsAdminPanel(), nil)
		return
	}
	if strings.TrimSpace(args) == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: <code>/amcommands 2511</code> — Admin Commands\nFor Owner-Only, enter the current Tokyo time (HH:MM, 12-hour, no AM/PM) in private chat.", nil)
		return
	}
	if m.Chat.Type != "private" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔐 Enter the live Tokyo-time code in the bot's private chat.", nil)
		return
	}
	if strings.TrimSpace(args) != tokyoOwnerAccessCode() {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⛔ Incorrect owner access code. Check the current time in Tokyo and try again.", nil)
		return
	}
	a.amcmdMu.Lock()
	if a.amcmdUnlocked == nil { a.amcmdUnlocked = make(map[int64]time.Time) }
	a.amcmdUnlocked[m.From.ID] = time.Now().Add(30 * time.Minute)
	a.amcmdMu.Unlock()
	_, _ = a.tg.SendMessage(m.Chat.ID, amCommandsOwnerPanel()+"\n\n⏳ <i>Owner-command access is active for 30 minutes.</i>", nil)
}

// tokyoOwnerAccessCode returns Tokyo's current hour and minute in 12-hour
// format without an AM/PM suffix (for example, 01:53).
func tokyoOwnerAccessCode() string {
	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		loc = time.FixedZone("JST", 9*60*60)
	}
	return time.Now().In(loc).Format("03:04")
}

func (a *App) hasAMCommandUnlock(userID int64) bool {
	if userID == 0 { return false }
	a.amcmdMu.Lock()
	defer a.amcmdMu.Unlock()
	expires, ok := a.amcmdUnlocked[userID]
	if !ok { return false }
	if time.Now().After(expires) {
		delete(a.amcmdUnlocked, userID)
		return false
	}
	return true
}

func amCommandsAdminPanel() string {
	return "<b><i>💜 ISHITA · COMMAND DIRECTORY</i></b>\n"+
		"<i>Admin Commands · permission-based</i>\n\n"+
		"🎵 <b>Group / Music</b>\n"+
		"<code>/play</code> · <code>/skip</code> · <code>/next</code> · <code>/stop</code> · <code>/end</code>\n"+
		"<code>/pause</code> · <code>/resume</code> · <code>/queue</code> · <code>/clear</code>\n"+
		"<code>/autoplay</code> · <code>/jautoplay</code> · <code>/playlist</code>\n\n"+
		"🛡️ <b>Moderation</b>\n"+
		"<code>/ban</code> · <code>/unban</code> · <code>/kick</code>\n"+
		"<code>/mute</code> · <code>/unmute</code> · <code>/tmute</code>\n\n"+
		"👋 <b>Group Setup</b>\n"+
		"<code>/setwelcome</code> · <code>/removewelcome</code>\n"+
		"<code>/banner</code> · <code>/bannerlist</code> · <code>/removebanner</code> · <code>/nsfw</code>\n\n"+
		"📢 <b>Broadcast</b>\n"+
		"<code>/broadcast</code> · <code>/abroadcast</code> · <code>/bstatus</code> · <code>/bcancel</code>\n"+
		"<code>/pinbroadcast</code> · <code>/pinall</code> · <code>/unpinall</code>\n"+
		"<code>/pinstatus</code> · <code>/pinbcancel</code>\n\n"+
		"💬 <b>Messaging</b>\n"+
		"<code>/say</code> · <code>/dsay</code> · <code>/dbroadcast</code>\n\n"+
		"📊 <b>Statistics & Audit</b>\n"+
		"<code>/groups</code> · <code>/users</code> · <code>/stats</code> · <code>/audit</code>\n"+
		"<code>/id</code> · <code>/info</code>\n\n"+
		"💎 <b>Premium</b>\n"+
		"<code>/prime</code> · <code>/unprime</code> · <code>/checkprime</code> · <code>/primelist</code>\n\n"+
		"🤖 <b>Clone Management</b>\n"+
		"<code>/clone</code> · <code>/unclone</code> · <code>/clones</code>\n"+
		"<code>/bottoken</code> · <code>/resetclones</code>\n\n"+
		"🎧 <b>Playback Status</b>\n"+
		"<code>/live</code> · <code>/assistant</code>\n\n"+
		"⚙️ <b>Bot Availability</b>\n"+
		"<code>/off</code> · <code>/on</code> · <code>/maintenance</code>\n\n"+
		"ℹ️ <i>Each command still checks its assigned permission and group-admin requirements. Your access depends on the permissions granted by the main owner.</i>\n"
}

func amCommandsOwnerPanel() string {
	return "<b><i>👑 MAIN OWNER · PRIVATE COMMANDS</i></b>\n\n"+
		"👑 <b>Owner & Admin Management</b>\n"+		"📢 <b>Admin Notifications</b>\n"+
		"<code>/adminnotify [message]</code> — DM all registered admins\n\n"+

		"<code>/admin</code> · <code>/addadmin</code> · <code>/editadmin</code>\n"+
		"<code>/removeadmin</code> · <code>/admins</code> · <code>/setamcmd</code>\n\n"+
		"🔐 <b>Owner Access</b>\n"+
		"<code>/amcommands HH:MM</code> — open this private owner panel using the current Tokyo time\n\n"+
		"⚠️ <i>Main-owner management actions are restricted to the configured main owner. Admin permissions do not grant ownership.</i>"
}
