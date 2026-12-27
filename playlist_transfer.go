package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// /transferplaylist OLD_USER_ID NEW_USER_ID — main-owner-only recovery tool.
func (a *App) cmdTransferPlaylist(m *telegram.Message) {
	if m == nil || m.From == nil {
		return
	}
	if !a.isMainOwner(m.From.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⛔ <b>This command is reserved for the main owner.</b>", nil)
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Database is unavailable.</b>", nil)
		return
	}

	args := strings.Fields(m.Text)
	if len(args) != 3 {
		_, _ = a.tg.SendMessage(m.Chat.ID,
			"📝 <b>Usage:</b> <code>/transferplaylist OLD_USER_ID NEW_USER_ID</code>\n\n"+
				"Moves the old account's saved songs to the new account. The old playlist remains otherwise unchanged except its owner ID.",
			nil)
		return
	}
	oldID, err1 := strconv.ParseInt(args[1], 10, 64)
	newID, err2 := strconv.ParseInt(args[2], 10, 64)
	if err1 != nil || err2 != nil || oldID <= 0 || newID <= 0 || oldID == newID {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ <b>Invalid IDs.</b> Use two different positive Telegram user IDs.", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	oldCount, err := a.db.CountPlaylist(ctx, oldID)
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Could not check the old playlist.</b>", nil)
		return
	}
	if oldCount == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("📭 <b>No saved playlist entries found for old ID</b> <code>%d</code>.", oldID), nil)
		return
	}
	newCount, err := a.db.CountPlaylist(ctx, newID)
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Could not check the new account's playlist.</b>", nil)
		return
	}
	if newCount > 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID,
			fmt.Sprintf("⚠️ <b>Transfer stopped.</b> New account <code>%d</code> already has %d saved songs. This avoids mixing playlists accidentally.", newID, newCount),
			nil)
		return
	}

	moved, err := a.db.TransferPlaylist(ctx, oldID, newID)
	if err != nil {
		a.log.Error("playlist transfer failed", "from_user_id", oldID, "to_user_id", newID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ <b>Playlist transfer failed. No success was reported.</b>", nil)
		return
	}
	a.recordAudit(m.From.ID, newID, m.Chat.ID, "PLAYLIST_TRANSFERRED")
	_, _ = a.tg.SendMessage(m.Chat.ID,
		fmt.Sprintf("✅ <b>Playlist transferred successfully.</b>\n\n📤 Old ID: <code>%d</code>\n📥 New ID: <code>%d</code>\n🎵 Songs moved: <b>%d</b>\n\nAsk the new account to send <code>/playlist</code>.", oldID, newID, moved),
		nil)
}
