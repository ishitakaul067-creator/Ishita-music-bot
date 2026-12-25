package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/admin"
	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// requireGroupAdmin checks the sender is an admin of m.Chat (group/supergroup
// only, matching main-music-rx's is_user_admin — private chats always
// fail this check there too). Replies with the same error message on
// failure and returns false.
func (a *App) requireGroupAdmin(m *telegram.Message) bool {
	if m == nil || m.From == nil {
		return false
	}

	if m.Chat.Type != "supergroup" && m.Chat.Type != "group" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 This command only works in groups.", nil)
		return false
	}

	if a.hasOwnerPermission(m.From.ID, "moderation") {
		return true
	}

	ok, err := a.tg.IsAdmin(m.Chat.ID, m.From.ID)
	if err != nil || !ok {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Admins only, sorry.", nil)
		return false
	}

	return true
}

func mentionHTML(userID int64) string {
	return fmt.Sprintf(`<a href="tg://user?id=%d">%d</a>`, userID, userID)
}

func (a *App) cmdBan(m *telegram.Message, args string) {
	if !a.requireGroupAdmin(m) {
		return
	}
	targetID, errMsg := admin.ExtractTargetUser(a.tg, m, args)
	if errMsg != "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, errMsg, nil)
		return
	}
	if err := a.tg.BanChatMember(m.Chat.ID, targetID); err != nil {
		a.log.Warn("ban failed", "chat_id", m.Chat.ID, "target", targetID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ "+htmlEscape(controlError(err.Error())), nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "🔨 "+mentionHTML(targetID)+" is banned. Door's locked.", nil)
}

func (a *App) cmdUnban(m *telegram.Message, args string) {
	if !a.requireGroupAdmin(m) {
		return
	}
	targetID, errMsg := admin.ExtractTargetUser(a.tg, m, args)
	if errMsg != "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, errMsg, nil)
		return
	}
	if err := a.tg.UnbanChatMember(m.Chat.ID, targetID); err != nil {
		a.log.Warn("unban failed", "chat_id", m.Chat.ID, "target", targetID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ "+htmlEscape(controlError(err.Error())), nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "🕊 "+mentionHTML(targetID)+" is unbanned — welcome back.", nil)
}

func (a *App) cmdKick(m *telegram.Message, args string) {
	if !a.requireGroupAdmin(m) {
		return
	}
	targetID, errMsg := admin.ExtractTargetUser(a.tg, m, args)
	if errMsg != "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, errMsg, nil)
		return
	}
	if err := a.tg.BanChatMember(m.Chat.ID, targetID); err != nil {
		a.log.Warn("kick failed", "chat_id", m.Chat.ID, "target", targetID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ "+htmlEscape(controlError(err.Error())), nil)
		return
	}
	_ = a.tg.UnbanChatMember(m.Chat.ID, targetID) // immediately unban so they can rejoin — matches Python's kick_handler
	_, _ = a.tg.SendMessage(m.Chat.ID, "👢 "+mentionHTML(targetID)+" has been shown the door. They can rejoin.", nil)
}

func mutedPermissions() telegram.ChatPermissions {
	return telegram.ChatPermissions{}
}

func fullPermissions() telegram.ChatPermissions {
	return telegram.ChatPermissions{
		CanSendMessages:       true,
		CanSendMediaMessages:  true,
		CanSendOtherMessages:  true,
		CanAddWebPagePreviews: true,
	}
}

func (a *App) cmdMute(m *telegram.Message, args string) {
	if !a.requireGroupAdmin(m) {
		return
	}
	targetID, errMsg := admin.ExtractTargetUser(a.tg, m, args)
	if errMsg != "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, errMsg, nil)
		return
	}
	if err := a.tg.RestrictChatMember(m.Chat.ID, targetID, mutedPermissions(), 0); err != nil {
		a.log.Warn("mute failed", "chat_id", m.Chat.ID, "target", targetID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ "+htmlEscape(controlError(err.Error())), nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "🔇 "+mentionHTML(targetID)+" is muted. Peace and quiet.", nil)
}

func (a *App) cmdUnmute(m *telegram.Message, args string) {
	if !a.requireGroupAdmin(m) {
		return
	}
	targetID, errMsg := admin.ExtractTargetUser(a.tg, m, args)
	if errMsg != "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, errMsg, nil)
		return
	}
	if err := a.tg.RestrictChatMember(m.Chat.ID, targetID, fullPermissions(), 0); err != nil {
		a.log.Warn("unmute failed", "chat_id", m.Chat.ID, "target", targetID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ "+htmlEscape(controlError(err.Error())), nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "🔊 "+mentionHTML(targetID)+" can talk again.", nil)
}

func (a *App) cmdTmute(m *telegram.Message, args string) {
	if !a.requireGroupAdmin(m) {
		return
	}
	parts := strings.Fields(args)
	if len(parts) < 2 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: /tmute <user> <minutes>\nExample: /tmute @john 15", nil)
		return
	}
	minutes, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⏱ That's not a number of minutes. Try <code>/tmute @user 10</code>.", nil)
		return
	}
	targetID, errMsg := admin.ExtractTargetUser(a.tg, m, args)
	if errMsg != "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, errMsg, nil)
		return
	}
	until := time.Now().Add(time.Duration(minutes) * time.Minute).Unix()
	if err := a.tg.RestrictChatMember(m.Chat.ID, targetID, mutedPermissions(), until); err != nil {
		a.log.Warn("mute failed", "chat_id", m.Chat.ID, "target", targetID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ "+htmlEscape(controlError(err.Error())), nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("⏱ %s is muted for %d minutes. See you then.", mentionHTML(targetID), minutes), nil)
}

// cmdGroups lists groups known to the bot.
// Usage: /groups or /groups 2
func (a *App) cmdGroups(m *telegram.Message, args string) {
	if !a.requireOwnerPermission(m, "stats") {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Database is not connected.", nil)
		return
	}

	page := 1
	if strings.TrimSpace(args) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(args))
		if err != nil || n < 1 {
			_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: /groups or /groups 2", nil)
			return
		}
		page = n
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ids, err := a.db.ListBroadcastChats(ctx)
	if err != nil {
		a.log.Warn("groups list failed", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't load the group list.", nil)
		return
	}

	type groupInfo struct {
		chat *telegram.Chat
	}

	groups := make([]groupInfo, 0)
	for _, id := range ids {
		chat, err := a.tg.GetChat(id)
		if err != nil {
			continue
		}
		if chat.Type == "group" || chat.Type == "supergroup" {
			groups = append(groups, groupInfo{chat: chat})
		}
	}

	const perPage = 10
	total := len(groups)
	pages := (total + perPage - 1) / perPage
	if pages == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "📭 No known groups found.", nil)
		return
	}
	if page > pages {
		_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("Only %d pages are available.", pages), nil)
		return
	}

	start := (page - 1) * perPage
	end := start + perPage
	if end > total {
		end = total
	}

	var out strings.Builder
	fmt.Fprintf(&out, "📊 <b>Known Groups: %d</b>\n", total)
	fmt.Fprintf(&out, "📄 Page %d/%d\n\n", page, pages)

	for i := start; i < end; i++ {
		chat := groups[i].chat
		name := chat.Title
		if name == "" {
			name = "Unnamed group"
		}

		fmt.Fprintf(&out, "<b>%d. %s</b>\n", i+1, htmlEscape(name))
		fmt.Fprintf(&out, "🆔 <code>%d</code>\n", chat.ID)

		if chat.Username != "" {
			fmt.Fprintf(&out, "🔗 @%s\n", htmlEscape(chat.Username))
		} else {
			out.WriteString("🔒 Private group\n")
		}

		invite, err := a.tg.CreateChatInviteLink(
			chat.ID,
			time.Now().Add(24*time.Hour).Unix(),
		)
		if err == nil && invite != "" {
			fmt.Fprintf(&out, "🔗 <a href=\"%s\">Invite link</a>\n", htmlEscape(invite))
		} else {
			out.WriteString("🔗 Invite link unavailable\n")
		}
		out.WriteString("\n")
	}

	_, _ = a.tg.SendMessage(m.Chat.ID, out.String(), nil)
}

// cmdID shows the sender or a replied-to Telegram user ID and available profile details.
// Usage: /id, reply with /id, /id 123456789, or /id @username
func (a *App) cmdID(m *telegram.Message, args string) {
	if m == nil || m.From == nil {
		return
	}

	var (
		id        int64
		firstName string
		lastName  string
		username  string
		isBot     bool
		detailsAvailable bool
	)

	args = strings.TrimSpace(args)

	if m.ReplyToMessage != nil && m.ReplyToMessage.From != nil {
		u := m.ReplyToMessage.From
		id = u.ID
		firstName = u.FirstName
		lastName = u.LastName
		username = u.Username
		isBot = u.IsBot
		detailsAvailable = true

	} else if args == "" {
		u := m.From
		id = u.ID
		firstName = u.FirstName
		lastName = u.LastName
		username = u.Username
		isBot = u.IsBot
		detailsAvailable = true

	} else if strings.HasPrefix(args, "@") {
		chat, err := a.tg.GetChatByUsername(strings.TrimPrefix(args, "@"))
		if err != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID,
				"❌ Couldn't find that user. Try replying to their message with /id.", nil)
			return
		}

		id = chat.ID
		firstName = chat.FirstName
		lastName = chat.LastName
		username = chat.Username
		isBot = chat.IsBot
		detailsAvailable = true

	} else if parsedID, err := strconv.ParseInt(args, 10, 64); err == nil && parsedID > 0 {
		id = parsedID

	} else {
		_, _ = a.tg.SendMessage(m.Chat.ID,
			"Usage:\n/id 123456789\n/id @username\nReply to a user's message with /id", nil)
		return
	}

	var out strings.Builder

	out.WriteString("<b>User Information</b>\n\n")
	if m.Chat.Type == "group" || m.Chat.Type == "supergroup" {
		groupName := strings.TrimSpace(m.Chat.Title)
		if groupName == "" {
			groupName = "Group"
		}
		fmt.Fprintf(&out, "<b>Group</b>: %s\\n<b>Group ID</b>: <code>%d</code>\\n\\n", htmlEscape(groupName), m.Chat.ID)
	}
	if detailsAvailable {
		fullName := strings.TrimSpace(firstName + " " + lastName)
		if fullName == "" {
			fullName = "User"
		}
		fmt.Fprintf(&out, "👤 <a href=\"tg://user?id=%d\">%s</a>\n", id, htmlEscape(fullName))
	} else {
		fmt.Fprintf(&out, "👤 <a href=\"tg://user?id=%d\">User %d</a>\n", id, id)
	}
	fmt.Fprintf(&out, "User ID: <code>%d</code>\n", id)

	if detailsAvailable {
		fullName := strings.TrimSpace(firstName + " " + lastName)
		if fullName == "" {
			fullName = "Unavailable"
		}
		fmt.Fprintf(&out, "Name: %s\n", htmlEscape(fullName))

		if username != "" {
			fmt.Fprintf(&out, "Username: @%s\n", htmlEscape(username))
		} else {
			out.WriteString("Username: None\n")
		}

		fmt.Fprintf(&out, "Bot account: %t", isBot)
	} else {
		out.WriteString(
			"Name: Unavailable\n" +
				"Username: Unavailable\n" +
				"Bot account: Unknown\n\n" +
				"<i>Only the Telegram user ID was provided. " +
				"Reply to their message to get available profile details.</i>",
		)
	}

	_, _ = a.tg.SendMessage(m.Chat.ID, out.String(), nil)
}
