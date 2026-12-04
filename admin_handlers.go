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
	if m.Chat.Type != "supergroup" && m.Chat.Type != "group" {
		return false
	}
	if m.From == nil {
		return false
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

// cmdPrime is owner-only (main-music-rx hardcodes a specific admin ID for
// this — not the same as OWNER_ID — kept as its own check here too).
const primeAdminID = 8986750244

func (a *App) cmdPrime(m *telegram.Message, args string) {
	if m.From == nil || m.From.ID != primeAdminID {
		return
	}
	args = strings.TrimSpace(args)
	if args == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Usage: /prime <user_id or @username>", nil)
		return
	}
	target := strings.TrimPrefix(strings.Fields(args)[0], "@")
	var targetID int64
	if id, err := strconv.ParseInt(target, 10, 64); err == nil {
		targetID = id
	} else {
		chat, err := a.tg.GetChatByUsername(target)
		if err != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "🤔 Can't work out who you mean. Reply to them, or give me their @username.", nil)
			return
		}
		targetID = chat.ID
	}

	a.premium.add(targetID)
	if a.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := a.db.SavePremiumUser(ctx, targetID, m.From.ID); err != nil {
			a.log.Warn("failed to persist premium user", "err", err)
		}
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("✅ Added user <code>%d</code> to premium list.", targetID), nil)
}

// cmdGroups lists groups known to the bot.
// Usage: /groups or /groups 2
func (a *App) cmdGroups(m *telegram.Message, args string) {
	if m.From == nil || a.ownerID == 0 || m.From.ID != a.ownerID {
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

// cmdUser shows information about a Telegram user.
// Usage: /user, reply with /user, or /user @username
func (a *App) cmdUser(m *telegram.Message, args string) {
	if m.From == nil || a.ownerID == 0 || m.From.ID != a.ownerID {
		return
	}

	var (
		id        int64
		firstName string
		lastName  string
		username  string
		isBot     bool
	)

	args = strings.TrimSpace(args)

	if m.ReplyToMessage != nil && m.ReplyToMessage.From != nil {
		u := m.ReplyToMessage.From
		id = u.ID
		firstName = u.FirstName
		lastName = u.LastName
		username = u.Username
		isBot = u.IsBot
	} else if strings.HasPrefix(args, "@") {
		chat, err := a.tg.GetChatByUsername(strings.TrimPrefix(args, "@"))
		if err != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID,
				"❌ I couldn't find that user. Ask them to message the bot, then try replying to their message with /user.", nil)
			return
		}
		id = chat.ID
		firstName = chat.FirstName
		lastName = chat.LastName
		username = chat.Username
		isBot = chat.IsBot
	} else if args != "" {
		parsedID, err := strconv.ParseInt(args, 10, 64)
		if err != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: /user or /user @username", nil)
			return
		}
		chat, err := a.tg.GetChat(parsedID)
		if err != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't fetch that user.", nil)
			return
		}
		id = chat.ID
		firstName = chat.FirstName
		lastName = chat.LastName
		username = chat.Username
		isBot = chat.IsBot
	} else {
		u := m.From
		id = u.ID
		firstName = u.FirstName
		lastName = u.LastName
		username = u.Username
		isBot = u.IsBot
	}

	var out strings.Builder
	out.WriteString("👤 <b>User Information</b>\n\n")
	fmt.Fprintf(&out, "🆔 ID: <code>%d</code>\n", id)
	fmt.Fprintf(&out, "👤 Name: %s\n", htmlEscape(strings.TrimSpace(firstName+" "+lastName)))

	if username != "" {
		fmt.Fprintf(&out, "🔗 Username: @%s\n", htmlEscape(username))
	} else {
		out.WriteString("🔗 Username: None\n")
	}

	fmt.Fprintf(&out, "🤖 Bot account: %t\n", isBot)
	fmt.Fprintf(&out, "🔎 <a href=\"tg://user?id=%d\">Open profile</a>", id)

	_, _ = a.tg.SendMessage(m.Chat.ID, out.String(), nil)
}

// cmdUsers lists registered private-chat users.
// Usage: /users or /users 2
func (a *App) cmdUsers(m *telegram.Message, args string) {
	if m.From == nil || a.ownerID == 0 || m.From.ID != a.ownerID {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Database is not connected.", nil)
		return
	}

	page := int64(1)
	if strings.TrimSpace(args) != "" {
		n, err := strconv.ParseInt(strings.TrimSpace(args), 10, 64)
		if err != nil || n < 1 {
			_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: /users or /users 2", nil)
			return
		}
		page = n
	}

	a.renderUsersPage(m.Chat.ID, 0, page)
}

func (a *App) renderUsersPage(chatID int64, messageID int, page int64) {
	const perPage int64 = 10

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	total, err := a.db.CountKnownUsers(ctx)
	if err != nil {
		a.log.Warn("users count failed", "err", err)
		_, _ = a.tg.SendMessage(chatID, "❌ Couldn't load registered users.", nil)
		return
	}

	if total == 0 {
		_, _ = a.tg.SendMessage(chatID, "📭 No registered users found yet.", nil)
		return
	}

	pages := (total + perPage - 1) / perPage
	if page < 1 {
		page = 1
	}
	if page > pages {
		page = pages
	}

	users, err := a.db.ListKnownUsers(ctx, (page-1)*perPage, perPage)
	if err != nil {
		a.log.Warn("users list failed", "err", err)
		_, _ = a.tg.SendMessage(chatID, "❌ Couldn't load the user list.", nil)
		return
	}

	var out strings.Builder
	fmt.Fprintf(&out, "👥 <b>Registered Users: %d</b>\n", total)
	fmt.Fprintf(&out, "📄 Page %d/%d\n\n", page, pages)

	for i, user := range users {
		name := strings.TrimSpace(user.FirstName + " " + user.LastName)
		if name == "" {
			name = "Unknown"
		}

		fmt.Fprintf(&out, "<b>%d. %s</b>\n", (page-1)*perPage+int64(i)+1, htmlEscape(name))
		fmt.Fprintf(&out, "🆔 ID: <code>%d</code>\n", user.UserID)

		if user.Username != "" {
			fmt.Fprintf(&out, "🔗 Username: @%s\n", htmlEscape(user.Username))
		} else {
			out.WriteString("🔗 Username: None\n")
		}

		fmt.Fprintf(&out, "👤 <a href=\"tg://user?id=%d\">Open profile</a>\n\n", user.UserID)
	}

	var kb telegram.InlineKeyboard
	var row []telegram.InlineButton

	if page > 1 {
		row = append(row, telegram.InlineButton{
			Text:         "⬅️ Previous",
			CallbackData: fmt.Sprintf("users_page|%d", page-1),
		})
	}
	if page < pages {
		row = append(row, telegram.InlineButton{
			Text:         "Next ➡️",
			CallbackData: fmt.Sprintf("users_page|%d", page+1),
		})
	}
	if len(row) > 0 {
		kb = append(kb, row)
	}

	if messageID == 0 {
		_, _ = a.tg.SendMessage(chatID, out.String(), kb)
	} else {
		_ = a.tg.EditMessageText(chatID, messageID, out.String(), kb)
	}
}

func (a *App) cbUsersPage(cq *telegram.CallbackQuery) {
	if cq == nil || cq.From == nil || cq.Message == nil {
		return
	}
	if a.ownerID == 0 || cq.From.ID != a.ownerID {
		return
	}

	parts := strings.SplitN(cq.Data, "|", 2)
	if len(parts) != 2 {
		return
	}

	page, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || page < 1 {
		return
	}

	a.renderUsersPage(cq.Message.Chat.ID, cq.Message.MessageID, page)
}
