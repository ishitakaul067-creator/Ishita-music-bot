
package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/store"
	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

var ownerPermissionOptions = []struct {
	Key   string
	Label string
}{
	{"moderation", "Moderation"},
	{"say", "Say commands"},
	{"broadcast", "Broadcast"},
	{"premium", "Premium"},
	{"clones", "Clone management"},
	{"live", "Live controls"},
	{"maintenance", "Maintenance / Offline"},
	{"stats", "Statistics"},
	{"manage_owners", "Manage other admins"},
}

func ownerPermissionValue(p store.OwnerPermissions, key string) bool {
	switch key {
	case "moderation":
		return p.Moderation
	case "say":
		return p.Say
	case "broadcast":
		return p.Broadcast
	case "premium":
		return p.Premium
	case "clones":
		return p.Clones
	case "live":
		return p.Live
	case "maintenance":
		return p.Maintenance
	case "stats":
		return p.Stats
	case "manage_owners":
		return p.ManageOwners
	default:
		return false
	}
}

func setOwnerPermission(p *store.OwnerPermissions, key string, value bool) {
	switch key {
	case "moderation":
		p.Moderation = value
	case "say":
		p.Say = value
	case "broadcast":
		p.Broadcast = value
	case "premium":
		p.Premium = value
	case "clones":
		p.Clones = value
	case "live":
		p.Live = value
	case "maintenance":
		p.Maintenance = value
	case "stats":
		p.Stats = value
	case "manage_owners":
		p.ManageOwners = value
	}
}

// Encode all nine permissions into a small integer for callback data.
func ownerPermissionMask(p store.OwnerPermissions) uint16 {
	var mask uint16
	for i, option := range ownerPermissionOptions {
		if ownerPermissionValue(p, option.Key) {
			mask |= 1 << i
		}
	}
	return mask
}

func ownerPermissionsFromMask(mask uint16) store.OwnerPermissions {
	var p store.OwnerPermissions
	for i, option := range ownerPermissionOptions {
		setOwnerPermission(&p, option.Key, mask&(1<<i) != 0)
	}
	return p
}

func ownerPermissionKeyboard(userID int64, p store.OwnerPermissions) telegram.InlineKeyboard {
	var keyboard telegram.InlineKeyboard
	mask := ownerPermissionMask(p)

	for _, option := range ownerPermissionOptions {
		mark := "☐"
		if ownerPermissionValue(p, option.Key) {
			mark = "☑"
		}

		keyboard = append(keyboard, []telegram.InlineButton{
			{
				Text:         mark + " " + map[string]string{"moderation":"🛡️","say":"💬","broadcast":"📢","premium":"💎","clones":"🤖","live":"🎵","maintenance":"⚙️","stats":"📊","manage_owners":"👑"}[option.Key] + " " + option.Label,
				CallbackData: fmt.Sprintf("admin_perm:%d:%d:%s", userID, mask, option.Key),
			},
		})
	}

	keyboard = append(keyboard,
		[]telegram.InlineButton{
			{
				Text:         "💎 Confirm",
				CallbackData: fmt.Sprintf("admin_confirm:%d:%d", userID, mask),
			},
		},
		[]telegram.InlineButton{
			{
				Text:         "✖️ Cancel",
				CallbackData: "admin_cancel",
			},
		},
	)

	return keyboard
}

func ownerPermissionSummary(p store.OwnerPermissions) string {
	icons := map[string]string{
		"moderation": "🛡️",
		"say": "💬",
		"broadcast": "📢",
		"premium": "💎",
		"clones": "🤖",
		"live": "🎵",
		"maintenance": "⚙️",
		"stats": "📊",
		"manage_owners": "👑",
	}
	var granted []string
	for _, option := range ownerPermissionOptions {
		if ownerPermissionValue(p, option.Key) {
			granted = append(granted, fmt.Sprintf("✦ %s <b><i>%s</i></b>", icons[option.Key], option.Label))
		}
	}
	if len(granted) == 0 {
		return "<b><i>— No permissions —</i></b>"
	}
	return strings.Join(granted, "\n")
}

// /owner
// handleTokyoTimeKey accepts only the main owner's current Tokyo-time key in a private chat.
func (a *App) handleTokyoTimeKey(m *telegram.Message, cmd string) bool {
	if len(cmd) != 6 || cmd[0] != '/' || cmd[3] != '.' ||
		cmd[1] < '0' || cmd[1] > '9' || cmd[2] < '0' || cmd[2] > '9' ||
		cmd[4] < '0' || cmd[4] > '9' || cmd[5] < '0' || cmd[5] > '9' {
		return false
	}
	// Consume time-shaped commands so they never act as ordinary group commands.
	if m == nil || m.From == nil || m.Chat.Type != "private" || !a.isMainOwner(m.From.ID) {
		return true
	}
	jst := time.FixedZone("JST", 9*60*60)
	if cmd != "/"+time.Now().In(jst).Format("15.04") {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⏱️ <b>Time key expired.</b> Use the current Tokyo time.", nil)
		return true
	}
	a.cmdOwner(m)
	return true
}

// /owner
func (a *App) cmdOwner(m *telegram.Message) {
	if m == nil || m.From == nil {
		return
	}
	if m.Chat.Type != "private" || !a.isMainOwner(m.From.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 This command is unavailable.", nil)
		return
	}

	jst := time.FixedZone("JST", 9*60*60)
	tokyoNow := time.Now().In(jst).Format("15:04 · 02 Jan 2006")
	text := fmt.Sprintf("<b><i>👑 Admin Panel</i></b>\n🕒 <b>Tokyo Time (JST):</b> <code>%s</code>\n\n"+
		"💜 <b><i>Owner & Admin Management</i></b>\n"+
		"👑 <b>Main Owner:</b> <code>%d</code> <i>[OWNER]</i>\n\n"+
		"➕ <b>/addadmin USER_ID</b> — Add an admin\n"+
		"➖ <b>/removeadmin USER_ID</b> — Remove an admin\n"+
		"👑 <b>/admins</b> — List owner and admins\n"+
		"⚙️ <b>/editadmin USER_ID</b> — Edit admin permissions\n"+
		"🚨 <b>/report</b> — Send a report to the main admin\n"+		"📢 <b>/adminnotify [message]</b> — Send an announcement to all registered admins\n"+

		"🔄 <b>/reload</b> — Refresh commands, premium cache and webhook"+
		"\n🛡️ <b>/audit [1-50]</b> — View recent admin and moderation actions", tokyoNow, a.ownerID)

	_, _ = a.tg.SendMessage(m.Chat.ID, text, nil)
}

// /addowner USER_ID
func (a *App) cmdAddOwner(m *telegram.Message) {
	if m == nil || m.From == nil { return }
	if m.Chat.Type != "private" || !a.isMainOwner(m.From.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 This command is unavailable.", nil)
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Database is not available.</b>", nil)
		return
	}

	args := strings.Fields(m.Text)
	if len(args) < 2 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "📝 <b>Usage:</b> <code>/addadmin USER_ID</code>", nil)
		return
	}

	userID, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || userID <= 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ <b>Invalid user ID.</b>", nil)
		return
	}

	if a.isMainOwner(userID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "👑 <b>The main owner already has full access.</b>", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	existing, err := a.db.GetAdditionalOwner(ctx, userID)
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Could not check this user in the database.</b>", nil)
		return
	}
	if existing != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "ℹ️ <b>This user is already an admin.</b>", nil)
		return
	}

	var permissions store.OwnerPermissions

	text := fmt.Sprintf(
		"<b><i>⚙️ Configure Admin</i></b>\n\n🆔 <b>User ID:</b> <code>%d</code>\n\n💎 Select permissions to grant.\n👑 <i>Manage other admins is OFF by default.</i>",
		userID,
	)

	_, _ = a.tg.SendMessage(
		m.Chat.ID,
		text,
		ownerPermissionKeyboard(userID, permissions),
	)
}

// /admins shows one admin per page.
func (a *App) cmdOwners(m *telegram.Message) {
	if m == nil || m.From == nil { return }
	if m.Chat.Type != "private" || !a.isMainOwner(m.From.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 This command is unavailable.", nil)
		return
	}
	a.sendAdminListPage(m.Chat.ID, 0)
}

func (a *App) adminListContent(ctx context.Context, page int) (string, telegram.InlineKeyboard, error) {
	owners, err := a.db.ListAdditionalOwners(ctx)
	if err != nil {
		return "", nil, err
	}

	// Page 0 is always reserved for the configured main owner.
	// Additional admins follow in their existing database order.
	totalPages := len(owners) + 1
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}

	var body string
	if page == 0 {
		name := "Main Owner"
		username := "Not available"
		if a.ownerID > 0 {
			if known, e := a.db.FindKnownUserByID(ctx, a.ownerID); e == nil && known != nil {
				knownName := strings.TrimSpace(known.FirstName + " " + known.LastName)
				if knownName != "" {
					name = knownName
				}
				if known.Username != "" {
					username = "@" + strings.TrimPrefix(known.Username, "@")
				}
			}
			if chat, e := a.tg.GetChat(a.ownerID); e == nil && chat != nil {
				if chatName := strings.TrimSpace(chat.FirstName + " " + chat.LastName); chatName != "" {
					name = chatName
				}
				if chat.Username != "" {
					username = "@" + strings.TrimPrefix(chat.Username, "@")
				}
			}
		}
		body = fmt.Sprintf("<b><i>👑 Owner · 1/%d</i></b>\n\n<b><i>💜 %s</i></b> <b>👑 [OWNER]</b>\n- <b><i>🆔 ID:</i></b> <code>%d</code>\n- <b><i>🔹 Username:</i></b> <i>%s</i>\n\n<b>⚡ Permissions</b>\n<b>FULL ACCESS</b>",
			totalPages, name, a.ownerID, username)
	} else {
		o := owners[page-1]
		name := strings.TrimSpace(o.FirstName)
		username := strings.TrimPrefix(o.Username, "@")
		if name == "" || username == "" {
			if known, e := a.db.FindKnownUserByID(ctx, o.UserID); e == nil && known != nil {
				if name == "" {
					name = strings.TrimSpace(known.FirstName + " " + known.LastName)
				}
				if username == "" {
					username = strings.TrimPrefix(known.Username, "@")
				}
			}
		}
		if name == "" || username == "" {
			if chat, e := a.tg.GetChat(o.UserID); e == nil && chat != nil {
				if name == "" {
					name = strings.TrimSpace(chat.FirstName + " " + chat.LastName)
				}
				if username == "" {
					username = strings.TrimPrefix(chat.Username, "@")
				}
				if o.FirstName == "" {
					o.FirstName = chat.FirstName
				}
				if o.Username == "" {
					o.Username = chat.Username
				}
				_ = a.db.SaveAdditionalOwner(ctx, o)
			}
		}
		if name == "" {
			name = "Name unavailable"
		}
		if username == "" {
			username = "Not available"
		} else {
			username = "@" + username
		}
		body = fmt.Sprintf("<b><i>👑 Admins · %d/%d</i></b>\n\n<b><i>💜 %s</i></b> <b>[ADMIN]</b>\n- <b><i>🆔 ID:</i></b> <code>%d</code>\n- <b><i>🔹 Username:</i></b> <i>%s</i>\n\n<b><i>⚡ Permissions</i></b>\n%s",
			page+1, totalPages, name, o.UserID, username, ownerPermissionSummary(o.Permissions))
	}

	var kb telegram.InlineKeyboard
	var nav []telegram.InlineButton
	if page > 0 {
		nav = append(nav, telegram.InlineButton{Text: "⬅️ Previous", CallbackData: fmt.Sprintf("admin_list_page:%d", page-1)})
	}
	if page+1 < totalPages {
		nav = append(nav, telegram.InlineButton{Text: "Next ➡️", CallbackData: fmt.Sprintf("admin_list_page:%d", page+1)})
	}
	if len(nav) > 0 {
		kb = append(kb, nav)
	}
	return body, kb, nil
}

func (a *App) sendAdminListPage(chatID int64, page int) {
	if a.db == nil { _, _ = a.tg.SendMessage(chatID,"⚠️ <b>Database is not available.</b>",nil); return }
	ctx,cancel:=context.WithTimeout(context.Background(),8*time.Second); defer cancel()
	body,kb,err:=a.adminListContent(ctx,page)
	if err!=nil { _,_=a.tg.SendMessage(chatID,"⚠️ <b>Could not load admins.</b>",nil); return }
	_,_=a.tg.SendMessage(chatID,body,kb)
}

func (a *App) editAdminListPage(chatID int64, messageID int, page int) {
	if a.db == nil { return }
	ctx,cancel:=context.WithTimeout(context.Background(),8*time.Second); defer cancel()
	body,kb,err:=a.adminListContent(ctx,page); if err!=nil { return }
	_ = a.tg.EditMessageText(chatID,messageID,body,kb)
}

// /editowner USER_ID
func (a *App) cmdEditOwner(m *telegram.Message) {
	if m == nil || m.From == nil { return }
	if m.Chat.Type != "private" || !a.isMainOwner(m.From.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Main owner private chat only.", nil)
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Database is not available.</b>", nil)
		return
	}
	args := strings.Fields(m.Text)
	if len(args) < 2 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "📝 <b>Usage:</b> <code>/editadmin USER_ID</code>", nil)
		return
	}
	userID, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || userID <= 0 || a.isMainOwner(userID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ <b>Invalid user ID.</b> Main-admin permissions cannot be edited.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	owner, err := a.db.GetAdditionalOwner(ctx, userID)
	cancel()
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Could not load this admin.</b>", nil)
		return
	}
	if owner == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "ℹ️ <b>This user is not an admin.</b> Use <code>/addadmin USER_ID</code> first.", nil)
		return
	}
	text := fmt.Sprintf("<b><i>⚙️ Edit Admin Permissions</i></b>\n\n🆔 <b>User ID:</b> <code>%d</code>\n\n💎 Select permissions to keep or change.", userID)
	_, _ = a.tg.SendMessage(m.Chat.ID, text, ownerPermissionKeyboard(userID, owner.Permissions))
}

// /removeowner USER_ID
func (a *App) cmdRemoveOwner(m *telegram.Message) {
	if m == nil || m.From == nil { return }
	if m.Chat.Type != "private" || !a.isMainOwner(m.From.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Main owner private chat only.", nil)
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Database is not available.</b>", nil)
		return
	}

	args := strings.Fields(m.Text)
	if len(args) < 2 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "📝 <b>Usage:</b> <code>/removeadmin USER_ID</code>", nil)
		return
	}

	userID, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || userID <= 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ <b>Invalid user ID.</b>", nil)
		return
	}

	if a.isMainOwner(userID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "👑 <b>The main owner cannot be removed.</b>", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := a.db.RemoveAdditionalOwner(ctx, userID); err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Could not remove this admin.</b>", nil)
		return
	}
	a.recordAudit(m.From.ID, userID, m.Chat.ID, "ADMIN_REMOVED")

	_, _ = a.tg.SendMessage(
		m.Chat.ID,
		fmt.Sprintf("✅ <b>Admin removed:</b> <code>%d</code>", userID),
		nil,
	)
}

// Handle owner permission selection callbacks.
func (a *App) handleOwnerCallback(cq *telegram.CallbackQuery) bool {
	if cq == nil || cq.From == nil {
		return false
	}

	data := cq.Data
	if strings.HasPrefix(data, "admin_") && !a.isMainOwner(cq.From.ID) {
		_ = a.tg.AnswerCallbackQuery(cq.ID, "🔒 Main owner only.")
		return true
	}

	if data == "admin_cancel" {
		if !a.requireCallbackPermission(cq, "manage_owners") {
			return true
		}
		_ = a.tg.AnswerCallbackQuery(cq.ID, "✖️ Cancelled.")
		return true
	}

	if strings.HasPrefix(data, "admin_perm:") {
		if !a.requireCallbackPermission(cq, "manage_owners") {
			return true
		}

		parts := strings.SplitN(data, ":", 4)
		if len(parts) != 4 {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "❌ Invalid action.")
			return true
		}

		userID, err1 := strconv.ParseInt(parts[1], 10, 64)
		maskValue, err2 := strconv.ParseUint(parts[2], 10, 16)
		if err1 != nil || err2 != nil || userID <= 0 || a.isMainOwner(userID) {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "❌ Invalid user or permissions.")
			return true
		}

		validKey := false
		for _, option := range ownerPermissionOptions {
			if option.Key == parts[3] {
				validKey = true
				break
			}
		}
		if !validKey {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "❌ Invalid permission.")
			return true
		}

		permissions := ownerPermissionsFromMask(uint16(maskValue))
		current := ownerPermissionValue(permissions, parts[3])
		setOwnerPermission(&permissions, parts[3], !current)

		_ = a.tg.AnswerCallbackQuery(cq.ID, "✅ Permission updated.")

		if cq.Message != nil {
			_ = a.tg.EditMessageText(
				cq.Message.Chat.ID,
				cq.Message.MessageID,
				fmt.Sprintf(
					"<b><i>⚙️ Configure Admin</i></b>\n\n🆔 <b>User ID:</b> <code>%d</code>\n\n💎 Select permissions to grant.\n👑 <i>Manage other admins is OFF by default.</i>",
					userID,
				),
				ownerPermissionKeyboard(userID, permissions),
			)
		}
		return true
	}

	if strings.HasPrefix(data, "admin_confirm:") {
		if !a.requireCallbackPermission(cq, "manage_owners") {
			return true
		}

		parts := strings.SplitN(data, ":", 3)
		if len(parts) != 3 {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "❌ Invalid action.")
			return true
		}

		userID, err1 := strconv.ParseInt(parts[1], 10, 64)
		maskValue, err2 := strconv.ParseUint(parts[2], 10, 16)
		if err1 != nil || err2 != nil || userID <= 0 || a.isMainOwner(userID) {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "❌ Invalid user or permissions.")
			return true
		}

		if a.db == nil {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "⚠️ Database unavailable.")
			return true
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		permissions := ownerPermissionsFromMask(uint16(maskValue))
		owner, lookupErr := a.db.GetAdditionalOwner(ctx, userID)
		if lookupErr != nil {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "⚠️ Could not load admin record.")
			return true
		}
		auditAction := "ADMIN_PERMISSIONS_UPDATED"
		if owner == nil {
			auditAction = "ADMIN_ADDED"
			owner = &store.AdditionalOwner{
				UserID:  userID,
				AddedBy: cq.From.ID,
				AddedAt: time.Now(),
			}
		}
		owner.Permissions = permissions

		if err := a.db.SaveAdditionalOwner(ctx, *owner); err != nil {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "❌ Could not save admin.")
			return true
		}
		chatID := int64(0)
		if cq.Message != nil { chatID = cq.Message.Chat.ID }
		a.recordAudit(cq.From.ID, userID, chatID, auditAction)

		_ = a.tg.AnswerCallbackQuery(cq.ID, "✅ Admin permissions saved.")

		if cq.Message != nil {
			_ = a.tg.EditMessageText(
				cq.Message.Chat.ID,
				cq.Message.MessageID,
				fmt.Sprintf("💎 <b>Admin permissions saved for:</b> <code>%d</code>", userID),
				nil,
			)
		}
		return true
	}

	if strings.HasPrefix(data, "admin_list_page:") {
		if !a.requireCallbackPermission(cq, "manage_owners") { return true }
		if cq.Message == nil { _ = a.tg.AnswerCallbackQuery(cq.ID, "⚠️ Message unavailable."); return true }
		page, err := strconv.Atoi(strings.TrimPrefix(data, "admin_list_page:"))
		if err != nil || page < 0 { _ = a.tg.AnswerCallbackQuery(cq.ID, "❌ Invalid page."); return true }
		_ = a.tg.AnswerCallbackQuery(cq.ID, "")
		a.editAdminListPage(cq.Message.Chat.ID, cq.Message.MessageID, page)
		return true
	}

	return false
}
