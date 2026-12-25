package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

func (a *App) cmdInfo(m *telegram.Message, args string) {
	if m == nil || m.From == nil {
		return
	}

	var target telegram.User
	arg := strings.TrimSpace(args)
	switch {
	case arg == "" && m.ReplyToMessage != nil && m.ReplyToMessage.From != nil:
		target = *m.ReplyToMessage.From
	case arg == "":
		target = *m.From
	default:
		value := strings.TrimPrefix(arg, "@")
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil && a.db != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			id, err = a.db.FindKnownUserByUsername(ctx, value)
			cancel()
		}
		if err != nil {
			chat, chatErr := a.tg.GetChatByUsername(value)
			if chatErr != nil || chat == nil || chat.ID == 0 {
				_, _ = a.tg.SendMessage(m.Chat.ID, "❌ User not found. Reply to a user or use /info <ID or @username>.", nil)
				return
			}
			target = telegram.User{ID: chat.ID, FirstName: chat.FirstName, LastName: chat.LastName, Username: chat.Username, IsBot: chat.IsBot}
		} else {
			target.ID = id
		}
		if target.ID != 0 && target.FirstName == "" {
			chat, chatErr := a.tg.GetChat(target.ID)
			if chatErr == nil && chat != nil {
				target.FirstName, target.LastName, target.Username, target.IsBot = chat.FirstName, chat.LastName, chat.Username, chat.IsBot
			}
		}
	}

	if target.ID <= 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't resolve that user.", nil)
		return
	}

	if target.FirstName == "" && a.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		known, err := a.db.FindKnownUserByID(ctx, target.ID)
		cancel()
		if err == nil && known != nil {
			target.FirstName, target.LastName, target.Username = known.FirstName, known.LastName, known.Username
		}
	}

	firstName := strings.TrimSpace(target.FirstName)
	if firstName == "" { firstName = "Unknown" }
	lastName := strings.TrimSpace(target.LastName)
	if lastName == "" { lastName = "Not available" }
	username := "Not available"
	if strings.TrimSpace(target.Username) != "" { username = "@" + strings.TrimPrefix(strings.TrimSpace(target.Username), "@") }

	status := "not in chat"
	if m.Chat.Type == "group" || m.Chat.Type == "supergroup" {
		member, err := a.tg.GetChatMember(m.Chat.ID, target.ID)
		if err == nil && member != nil {
			switch member.Status {
			case "creator":
				status = "Owner"
			case "administrator":
				status = "Admin"
			case "member", "restricted":
				status = "Member"
			case "left", "kicked":
				status = "not in chat"
			default:
				status = "unknown"
			}
		} else {
			errText := strings.ToLower(err.Error())
			if strings.Contains(errText, "user not found") ||
				strings.Contains(errText, "participant_id_invalid") ||
				strings.Contains(errText, "user_id_invalid") {
				status = "not in chat"
			} else {
				status = "unknown (Telegram could not verify)"
			}
		}
	} else if m.Chat.Type == "private" && m.Chat.ID == target.ID {
		status = "private chat"
	}

	out := fmt.Sprintf(
		"<b><i>👤 USER PROFILE</i></b>\n\n<b>🆔 ID:</b> <a href=\"tg://user?id=%d\"><code>%d</code></a>\n<b>✨ First name:</b> %s\n<b>✨ Last name:</b> %s\n<b>🔗 Username:</b> %s\n<b>↗️ Profile:</b> <a href=\"tg://user?id=%d\">Open profile</a>\n<b>📍 Chat status:</b> <code>%s</code>",
		target.ID, target.ID, htmlEscape(firstName), htmlEscape(lastName), htmlEscape(username), target.ID, htmlEscape(status),
	)
	_, _ = a.tg.SendMessage(m.Chat.ID, out, nil)
}


// cmdStats shows a compact, database-backed service overview to authorized staff.
func (a *App) cmdStats(m *telegram.Message) {
	if m == nil || !a.requireOwnerPermission(m, "stats") { return }
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 <b>Statistics require the database.</b>", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	users, err := a.db.CountKnownUsers(ctx)
	if err != nil { _, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Couldn't load user statistics.", nil); return }
	groups, err := a.db.ListBroadcastChats(ctx)
	if err != nil { _, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Couldn't load group statistics.", nil); return }
	premium, err := a.db.ListPremiumUsers(ctx)
	if err != nil { _, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Couldn't load premium statistics.", nil); return }
	clones, err := a.db.ListCloneBots(ctx)
	if err != nil { _, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Couldn't load clone statistics.", nil); return }
	activeQueues := 0
	queuedSongs := 0
	for _, songs := range a.queue.Snapshot() {
		if len(songs) == 0 { continue }
		activeQueues++
		queuedSongs += len(songs)
	}
	out := fmt.Sprintf("<b><i>📊 ISHITA MUSIC · STATISTICS</i></b>\n\n"+
		"👥 <b>Known users:</b> <code>%d</code>\n"+
		"💬 <b>Registered groups:</b> <code>%d</code>\n"+
		"💎 <b>Premium accounts:</b> <code>%d</code>\n"+
		"🤖 <b>Clone bots:</b> <code>%d</code>\n"+
		"🎧 <b>Active queues:</b> <code>%d</code>\n"+
		"🎶 <b>Songs in queues:</b> <code>%d</code>\n\n"+
		"🕒 <i>Live snapshot · not lifetime totals</i>",
		users, len(groups), len(premium), len(clones), activeQueues, queuedSongs)
	_, _ = a.tg.SendMessage(m.Chat.ID, out, nil)
}
