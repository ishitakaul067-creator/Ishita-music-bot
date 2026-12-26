package main

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/admin"
	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
	"github.com/ishitakaul07-exe/Ishita-music/internal/store"
)
 
// recordAudit stores security-relevant actions without delaying command replies.
func (a *App) recordAudit(actorID, targetID, chatID int64, action string) {
	if a.db == nil { return }
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := a.db.LogAuditEvent(ctx, store.AuditEvent{
			ActorID: actorID, TargetID: targetID, ChatID: chatID, Action: action,
		}); err != nil {
			a.log.Warn("could not save audit event", "action", action, "err", err)
		}
	}()
}

func (a *App) cmdAudit(m *telegram.Message, args string) {
	if m == nil || !a.requireOwnerPermission(m, "stats") { return }
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 <b>Audit log is unavailable without the database.</b>", nil)
		return
	}
	limit := int64(20)
	if raw := strings.TrimSpace(args); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 || n > 50 {
			_, _ = a.tg.SendMessage(m.Chat.ID, "📝 Usage: <code>/audit [1-50]</code>", nil)
			return
		}
		limit = n
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, err := a.db.ListAuditEvents(ctx, limit)
	if err != nil {
		a.log.Warn("audit log read failed", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Couldn't load the audit log.</b>", nil)
		return
	}
	if len(events) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "📭 <b>No audit events recorded yet.</b>", nil)
		return
	}
	var out strings.Builder
	fmt.Fprintf(&out, "<b><i>🛡️ SECURITY AUDIT · %d</i></b>\n\n", len(events))
	for i, event := range events {
		fmt.Fprintf(&out, "<b>%d. %s</b>\n", i+1, htmlEscape(event.Action))
		fmt.Fprintf(&out, "👤 Actor: <code>%d</code>\n", event.ActorID)
		if event.TargetID != 0 { fmt.Fprintf(&out, "🎯 Target: <code>%d</code>\n", event.TargetID) }
		if event.ChatID != 0 { fmt.Fprintf(&out, "💬 Chat: <code>%d</code>\n", event.ChatID) }
		fmt.Fprintf(&out, "🕒 %s UTC\n\n", time.Unix(event.CreatedAt, 0).UTC().Format("02 Jan 2006 15:04"))
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, out.String(), nil)
}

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
	a.recordAudit(m.From.ID, targetID, m.Chat.ID, "BAN")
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
	a.recordAudit(m.From.ID, targetID, m.Chat.ID, "UNBAN")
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
	a.recordAudit(m.From.ID, targetID, m.Chat.ID, "KICK")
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
	a.recordAudit(m.From.ID, targetID, m.Chat.ID, "MUTE")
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
	a.recordAudit(m.From.ID, targetID, m.Chat.ID, "UNMUTE")
	_, _ = a.tg.SendMessage(m.Chat.ID, "🔊 "+mentionHTML(targetID)+" can talk again.", nil)
}

var muteDurationToken = regexp.MustCompile(\`([0-9]+)([A-Za-z]+)\`)

func parseMuteDuration(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" { return 10 * time.Minute, nil }
	matches := muteDurationToken.FindAllStringSubmatchIndex(raw, -1)
	if len(matches) == 0 { return 0, fmt.Errorf("invalid duration") }
	var total time.Duration
	last := 0
	const maxDuration = 200 * 365 * 24 * time.Hour
	for _, match := range matches {
		if strings.TrimSpace(raw[last:match[0]]) != "" { return 0, fmt.Errorf("invalid duration") }
		n, err := strconv.ParseInt(raw[match[2]:match[3]], 10, 64)
		if err != nil || n <= 0 { return 0, fmt.Errorf("invalid duration") }
		unit := raw[match[4]:match[5]]
		var multiplier time.Duration
		switch {
		case unit == "y" || strings.EqualFold(unit, "yr") || strings.EqualFold(unit, "year") || strings.EqualFold(unit, "years"):
			multiplier = 365 * 24 * time.Hour
		case unit == "M" || strings.EqualFold(unit, "mo") || strings.EqualFold(unit, "month") || strings.EqualFold(unit, "months"):
			multiplier = 30 * 24 * time.Hour
		case strings.EqualFold(unit, "w") || strings.EqualFold(unit, "wk") || strings.EqualFold(unit, "week") || strings.EqualFold(unit, "weeks"):
			multiplier = 7 * 24 * time.Hour
		case strings.EqualFold(unit, "d") || strings.EqualFold(unit, "day") || strings.EqualFold(unit, "days"):
			multiplier = 24 * time.Hour
		case strings.EqualFold(unit, "h") || strings.EqualFold(unit, "hr") || strings.EqualFold(unit, "hour") || strings.EqualFold(unit, "hours"):
			multiplier = time.Hour
		case unit == "m" || strings.EqualFold(unit, "min") || strings.EqualFold(unit, "minute") || strings.EqualFold(unit, "minutes"):
			multiplier = time.Minute
		case strings.EqualFold(unit, "s") || strings.EqualFold(unit, "sec") || strings.EqualFold(unit, "second") || strings.EqualFold(unit, "seconds"):
			multiplier = time.Second
		default: return 0, fmt.Errorf("unknown duration unit")
		}
		if n > int64(maxDuration/multiplier) { return 0, fmt.Errorf("duration too long") }
		add := time.Duration(n) * multiplier
		if total > maxDuration-add { return 0, fmt.Errorf("duration too long") }
		total += add
		last = match[1]
	}
	if strings.TrimSpace(raw[last:]) != "" || total <= 0 { return 0, fmt.Errorf("invalid duration") }
	return total, nil
}

func formatMuteDuration(d time.Duration) string {
	seconds := int64(d / time.Second)
	units := []struct { size int64; name string }{{365*86400,"year"},{30*86400,"month"},{7*86400,"week"},{86400,"day"},{3600,"hour"},{60,"minute"},{1,"second"}}
	parts := make([]string, 0, 3)
	for _, unit := range units {
		if seconds >= unit.size {
			n := seconds / unit.size
			seconds %= unit.size
			name := unit.name
			if n != 1 { name += "s" }
			parts = append(parts, fmt.Sprintf("%d %s", n, name))
		}
	}
	return strings.Join(parts, " ")
}

func (a *App) cmdTmute(m *telegram.Message, args string) {
	if !a.requireGroupAdmin(m) { return }
	parts := strings.Fields(strings.TrimSpace(args))
	targetArgs := strings.TrimSpace(args)
	durationText := ""
	if m.ReplyToMessage != nil {
		durationText = strings.TrimSpace(args)
	} else if len(parts) >= 2 {
		last := parts[len(parts)-1]
		if muteDurationToken.MatchString(last) {
			durationText = last
			targetArgs = strings.TrimSpace(strings.Join(parts[:len(parts)-1], " "))
		}
	}
	duration, err := parseMuteDuration(durationText)
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⏱ Usage: /tmute @username 10m, /tmute 123456789 2h, or reply with /tmute 10y. Units: y=year, M=month, w=week, d=day, h=hour, m=minute, s=second. Durations up to 200 years can be requested; Telegram applies mutes over 366 days as indefinite until /unmute.", nil)
		return
	}
	targetID, errMsg := admin.ExtractTargetUser(a.tg, m, targetArgs)
	if errMsg != "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, errMsg+"\nUsage: /tmute @username 10m, /tmute user_id 2h, or reply with /tmute 10y. Default: 10 minutes.", nil)
		return
	}
	if targetID <= 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ That user ID doesn't look valid.", nil)
		return
	}
	until := int64(0)
	if duration <= 366*24*time.Hour { until = time.Now().Add(duration).Unix() }
	if err := a.tg.RestrictChatMember(m.Chat.ID, targetID, mutedPermissions(), until); err != nil {
		a.log.Warn("temporary mute failed", "chat_id", m.Chat.ID, "target", targetID, "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ "+htmlEscape(controlError(err.Error())), nil)
		return
	}
	a.recordAudit(m.From.ID, targetID, m.Chat.ID, "TMUTE")
	if duration > 366*24*time.Hour {
		_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("⏱ %s is muted indefinitely (requested duration: %s). Use /unmute to restore access.", mentionHTML(targetID), formatMuteDuration(duration)), nil)
	} else {
		_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("⏱ %s is muted for %s.", mentionHTML(targetID), formatMuteDuration(duration)), nil)
	}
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

	var userID int64
	args = strings.TrimSpace(args)
	if m.ReplyToMessage != nil && m.ReplyToMessage.From != nil {
		userID = m.ReplyToMessage.From.ID
	} else if args == "" {
		userID = m.From.ID
	} else if strings.HasPrefix(args, "@") {
		chat, err := a.tg.GetChatByUsername(strings.TrimPrefix(args, "@"))
		if err != nil || chat == nil || chat.ID <= 0 {
			_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't find that user.", nil)
			return
		}
		userID = chat.ID
	} else if parsedID, err := strconv.ParseInt(args, 10, 64); err == nil && parsedID > 0 {
		userID = parsedID
	} else {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: /id [user_id or @username] (or reply to a user's message with /id)", nil)
		return
	}

	var out strings.Builder
	fmt.Fprintf(&out, "<b>User ID:</b> <code>%d</code>", userID)
	if m.Chat.Type == "group" || m.Chat.Type == "supergroup" {
		fmt.Fprintf(&out, "\n<b>Group ID:</b> <code>%d</code>", m.Chat.ID)
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, out.String(), nil)
}
