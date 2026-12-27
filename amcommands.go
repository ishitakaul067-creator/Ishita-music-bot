package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

const amCommandsAdminKey = "2510"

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
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 This command is for bot admins only.", nil)
		return
	}
	if strings.TrimSpace(args) == amCommandsAdminKey {
		_, _ = a.tg.SendMessage(m.Chat.ID, amCommandsAdminPanel(), nil)
		return
	}
	if strings.TrimSpace(args) == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: <code>/amcommands 2510</code> — Admin Commands\nFor Owner-Only, enter the private code set by the main owner: <code>/amcommands YOUR_CODE</code>", nil)
		return
	}
	if m.Chat.Type != "private" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔐 Enter the owner access code in the bot's private chat.", nil)
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Owner-only access is unavailable without the database.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stored, err := a.db.GetAMCommandCodeHash(ctx)
	if err != nil {
		a.log.Warn("owner command code read failed", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Could not verify the access code.", nil)
		return
	}
	if stored == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔐 Owner-only code has not been set yet. Ask the main owner to use <code>/setamcmd NEW_CODE</code>.", nil)
		return
	}
	digest := sha256.Sum256([]byte(strings.TrimSpace(args)))
	candidate := hex.EncodeToString(digest[:])
	if len(candidate) != len(stored) || subtle.ConstantTimeCompare([]byte(candidate), []byte(stored)) != 1 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⛔ Incorrect access code.", nil)
		return
	}
	a.amcmdMu.Lock()
	if a.amcmdUnlocked == nil { a.amcmdUnlocked = make(map[int64]time.Time) }
	a.amcmdUnlocked[m.From.ID] = time.Now().Add(30 * time.Minute)
	a.amcmdMu.Unlock()
	_, _ = a.tg.SendMessage(m.Chat.ID, amCommandsOwnerPanel()+"\n\n⏳ <i>Owner-command access is active for 30 minutes.</i>", nil)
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
		"<i>Admin Commands</i>\n\n"+
		"🎵 <b>Group / Music</b>\n"+
		"<code>/play</code> · <code>/skip</code> · <code>/stop</code> · <code>/pause</code> · <code>/resume</code>\n"+
		"<code>/queue</code> · <code>/clear</code> · <code>/autoplay</code> · <code>/jautoplay</code>\n\n"+
		"🛡️ <b>Moderation</b>\n"+
		"<code>/ban</code> · <code>/unban</code> · <code>/kick</code>\n"+
		"<code>/mute</code> · <code>/unmute</code> · <code>/tmute</code>\n\n"+
		"📊 <b>Admin Tools</b>\n"+
		"<code>/live</code> · <code>/groups</code> · <code>/users</code> · <code>/user</code>\n"+
		"<code>/stats</code> · <code>/id</code> · <code>/info</code> · <code>/audit</code>\n"+
		"<code>/broadcast</code> · <code>/bstatus</code> · <code>/bcancel</code>\n"+
		"<code>/pinall</code> · <code>/unpinall</code> · <code>/say</code> · <code>/dsay</code>\n\n"+
		"🤖 <b>Assistant</b>\n<code>/assistant</code>\n\n"+
		"ℹ️ <i>Commands still check their individual permissions and group-admin requirements.</i>\n"+
		"🔐 <i>Owner-only commands are hidden. Use your private owner code to view that section.</i>"
}

func amCommandsOwnerPanel() string {
	return "<b><i>👑 MAIN OWNER · PRIVATE COMMANDS</i></b>\n\n"+
		"⚙️ <b>Owner & Admin Management</b>\n"+
		"<code>/owner</code> · <code>/addadmin</code> · <code>/editadmin</code>\n"+
		"<code>/removeadmin</code> · <code>/admins</code> · <code>/setamcmd</code>\n\n"+
		"🔒 <b>Bot Controls</b>\n"+
		"<code>/off</code> · <code>/on</code> · <code>/maintenance</code>\n"+
		"<code>/restart</code> · <code>/reload</code>\n\n"+
		"💎 <b>Premium & Clone</b>\n"+
		"<code>/prime</code> · <code>/unprime</code> · <code>/checkprime</code> · <code>/primelist</code>\n"+
		"<code>/clone</code> · <code>/unclone</code> · <code>/clones</code> · <code>/resetclones</code>\n\n"+
		"⚠️ <i>Viewing this list does not bypass command permissions. Main-owner-only actions remain protected.</i>"
}

