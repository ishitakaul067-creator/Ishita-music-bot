package main

import (
    "context"
    "fmt"
    "strings"
    "time"

    "github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// /abroadcast sends a text or a replied-to message only to registered bot admins.
func (a *App) cmdAdminBroadcast(m *telegram.Message, args string) {
    if m == nil || m.From == nil || !a.isBotAdmin(m.From.ID) {
        if m != nil { _, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Bot admins only.", nil) }
        return
    }
    if a.isClone {
        _, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ This command is available on the main bot only.", nil)
        return
    }
    if a.db == nil {
        _, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database connection is unavailable.", nil)
        return
    }

    args = strings.TrimSpace(args)
    text := args
    copyFrom := int64(0)
    copyMessageID := 0
    if m.ReplyToMessage != nil {
        copyFrom = m.Chat.ID
        copyMessageID = m.ReplyToMessage.MessageID
    }
    if text == "" && copyMessageID == 0 {
        _, _ = a.tg.SendMessage(m.Chat.ID,
            "📨 Usage: <code>/abroadcast your message</code> or reply to any message with <code>/abroadcast</code>.\n\nOnly the main owner and registered bot admins receive it.",
            nil)
        return
    }

    ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
    admins, err := a.db.ListAdditionalOwners(ctx)
    cancel()
    if err != nil {
        a.log.Warn("admin broadcast admin list failed", "err", err)
        _, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Could not load the bot-admin list.", nil)
        return
    }

    recipients := make(map[int64]bool)
    for id := range a.ownerIDs {
        if id > 0 { recipients[id] = true }
    }
    if a.ownerID > 0 { recipients[a.ownerID] = true }
    for _, admin := range admins {
        if admin.UserID > 0 { recipients[admin.UserID] = true }
    }
    if len(recipients) == 0 {
        _, _ = a.tg.SendMessage(m.Chat.ID, "📭 No bot admins are registered.", nil)
        return
    }

    sent, failed := 0, 0
    for userID := range recipients {
        var err error
        if copyMessageID != 0 {
            _, err = a.tg.CopyMessageWithResult(userID, copyFrom, copyMessageID)
        } else {
            _, err = a.tg.SendMessage(userID, text, nil)
        }
        if err != nil {
            failed++
            a.log.Debug("admin broadcast delivery failed", "admin_id", userID, "err", err)
        } else {
            sent++
        }
        time.Sleep(80 * time.Millisecond)
    }

    if failed == 0 {
        _, _ = a.tg.SendMessage(m.Chat.ID, "💜 <b>Admin broadcast delivered to the private admin inboxes.</b>", nil)
    } else {
        _, _ = a.tg.SendMessage(m.Chat.ID, "💜 <b>Admin broadcast finished.</b> Some private deliveries were unavailable.", nil)
    }
}
