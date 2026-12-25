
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
	{"manage_owners", "Manage other owners"},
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
				Text:         mark + " " + option.Label,
				CallbackData: fmt.Sprintf("owner_perm:%d:%d:%s", userID, mask, option.Key),
			},
		})
	}

	keyboard = append(keyboard,
		[]telegram.InlineButton{
			{
				Text:         "Confirm",
				CallbackData: fmt.Sprintf("owner_confirm:%d:%d", userID, mask),
			},
		},
		[]telegram.InlineButton{
			{
				Text:         "Cancel",
				CallbackData: "owner_cancel",
			},
		},
	)

	return keyboard
}

func ownerPermissionSummary(p store.OwnerPermissions) string {
	var granted []string
	for _, option := range ownerPermissionOptions {
		if ownerPermissionValue(p, option.Key) {
			granted = append(granted, option.Label)
		}
	}
	if len(granted) == 0 {
		return "None"
	}
	return strings.Join(granted, ", ")
}

// /owner
func (a *App) cmdOwner(m *telegram.Message) {
	if m == nil || m.From == nil {
		return
	}
	if !a.requireOwnerPermission(m, "manage_owners") {
		return
	}

	text := "<b>Owner Panel</b>\n\n" +
		"Manage additional owners and their permissions.\n\n" +
		"/addowner USER_ID - Add an owner\n" +
		"/removeowner USER_ID - Remove an owner\n" +
		"/owners - List additional owners\n" +
		"/editowner USER_ID - Edit an owner\n" +
		"/report - Reports are delivered to main owners\n" +
		"/reload - Refresh bot commands, premium cache and webhook"

	_, _ = a.tg.SendMessage(m.Chat.ID, text, nil)
}

// /addowner USER_ID
func (a *App) cmdAddOwner(m *telegram.Message) {
	if m == nil || m.From == nil {
		return
	}
	if !a.requireOwnerPermission(m, "manage_owners") {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Database is not available.", nil)
		return
	}

	args := strings.Fields(m.Text)
	if len(args) < 2 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: <code>/addowner USER_ID</code>", nil)
		return
	}

	userID, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || userID <= 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Invalid user ID.", nil)
		return
	}

	if a.isMainOwner(userID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "The main owner already has full access.", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	existing, err := a.db.GetAdditionalOwner(ctx, userID)
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Could not check this user in the database.", nil)
		return
	}
	if existing != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "This user is already an additional owner.", nil)
		return
	}

	var permissions store.OwnerPermissions

	text := fmt.Sprintf(
		"<b>Configure additional owner</b>\n\nUser ID: <code>%d</code>\n\nSelect the permissions to grant.\nManage other owners is OFF by default.",
		userID,
	)

	_, _ = a.tg.SendMessage(
		m.Chat.ID,
		text,
		ownerPermissionKeyboard(userID, permissions),
	)
}

// /owners
func (a *App) cmdOwners(m *telegram.Message) {
	if m == nil || m.From == nil {
		return
	}
	if !a.requireOwnerPermission(m, "manage_owners") {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Database is not available.", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	owners, err := a.db.ListAdditionalOwners(ctx)
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Could not load additional owners.", nil)
		return
	}

	if len(owners) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "No additional owners found.", nil)
		return
	}

	var out strings.Builder
	out.WriteString("<b>Additional Owners</b>\n\n")

	for i, owner := range owners {
		name := owner.FirstName
		if name == "" {
			name = "Unknown"
		}

		username := "Not available"
		if owner.Username != "" {
			username = "@" + strings.TrimPrefix(owner.Username, "@")
		}

		fmt.Fprintf(
			&out,
			"%d. %s\nID: <code>%d</code>\nUsername: %s\nPermissions: %s\n\n",
			i+1,
			name,
			owner.UserID,
			username,
			ownerPermissionSummary(owner.Permissions),
		)
	}

	_, _ = a.tg.SendMessage(m.Chat.ID, out.String(), nil)
}

// /editowner USER_ID
func (a *App) cmdEditOwner(m *telegram.Message) {
	if m == nil || m.From == nil || !a.requireOwnerPermission(m, "manage_owners") {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Database is not available.", nil)
		return
	}
	args := strings.Fields(m.Text)
	if len(args) < 2 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: <code>/editowner USER_ID</code>", nil)
		return
	}
	userID, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || userID <= 0 || a.isMainOwner(userID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Invalid user ID. Main-owner permissions cannot be edited.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	owner, err := a.db.GetAdditionalOwner(ctx, userID)
	cancel()
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Could not load this owner.", nil)
		return
	}
	if owner == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "This user is not an additional owner. Use /addowner first.", nil)
		return
	}
	text := fmt.Sprintf("<b>Edit owner permissions</b>\n\nUser ID: <code>%d</code>\n\nSelect the permissions to keep or change.", userID)
	_, _ = a.tg.SendMessage(m.Chat.ID, text, ownerPermissionKeyboard(userID, owner.Permissions))
}

// /removeowner USER_ID
func (a *App) cmdRemoveOwner(m *telegram.Message) {
	if m == nil || m.From == nil {
		return
	}
	if !a.requireOwnerPermission(m, "manage_owners") {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Database is not available.", nil)
		return
	}

	args := strings.Fields(m.Text)
	if len(args) < 2 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: <code>/removeowner USER_ID</code>", nil)
		return
	}

	userID, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || userID <= 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Invalid user ID.", nil)
		return
	}

	if a.isMainOwner(userID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "The main owner cannot be removed.", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := a.db.RemoveAdditionalOwner(ctx, userID); err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Could not remove this owner.", nil)
		return
	}

	_, _ = a.tg.SendMessage(
		m.Chat.ID,
		fmt.Sprintf("Additional owner <code>%d</code> removed.", userID),
		nil,
	)
}

// Handle owner permission selection callbacks.
func (a *App) handleOwnerCallback(cq *telegram.CallbackQuery) bool {
	if cq == nil || cq.From == nil {
		return false
	}

	data := cq.Data

	if data == "owner_cancel" {
		if !a.requireCallbackPermission(cq, "manage_owners") {
			return true
		}
		_ = a.tg.AnswerCallbackQuery(cq.ID, "Cancelled.")
		return true
	}

	if strings.HasPrefix(data, "owner_perm:") {
		if !a.requireCallbackPermission(cq, "manage_owners") {
			return true
		}

		parts := strings.SplitN(data, ":", 4)
		if len(parts) != 4 {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "Invalid action.")
			return true
		}

		userID, err1 := strconv.ParseInt(parts[1], 10, 64)
		maskValue, err2 := strconv.ParseUint(parts[2], 10, 16)
		if err1 != nil || err2 != nil || userID <= 0 || a.isMainOwner(userID) {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "Invalid user or permissions.")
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
			_ = a.tg.AnswerCallbackQuery(cq.ID, "Invalid permission.")
			return true
		}

		permissions := ownerPermissionsFromMask(uint16(maskValue))
		current := ownerPermissionValue(permissions, parts[3])
		setOwnerPermission(&permissions, parts[3], !current)

		_ = a.tg.AnswerCallbackQuery(cq.ID, "Permission updated.")

		if cq.Message != nil {
			_ = a.tg.EditMessageText(
				cq.Message.Chat.ID,
				cq.Message.MessageID,
				fmt.Sprintf(
					"<b>Configure additional owner</b>\n\nUser ID: <code>%d</code>\n\nSelect the permissions to grant.\nManage other owners is OFF by default.",
					userID,
				),
				ownerPermissionKeyboard(userID, permissions),
			)
		}
		return true
	}

	if strings.HasPrefix(data, "owner_confirm:") {
		if !a.requireCallbackPermission(cq, "manage_owners") {
			return true
		}

		parts := strings.SplitN(data, ":", 3)
		if len(parts) != 3 {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "Invalid action.")
			return true
		}

		userID, err1 := strconv.ParseInt(parts[1], 10, 64)
		maskValue, err2 := strconv.ParseUint(parts[2], 10, 16)
		if err1 != nil || err2 != nil || userID <= 0 || a.isMainOwner(userID) {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "Invalid user or permissions.")
			return true
		}

		if a.db == nil {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "Database unavailable.")
			return true
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		permissions := ownerPermissionsFromMask(uint16(maskValue))
		owner, lookupErr := a.db.GetAdditionalOwner(ctx, userID)
		if lookupErr != nil {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "Could not load owner record.")
			return true
		}
		if owner == nil {
			owner = &store.AdditionalOwner{
				UserID:  userID,
				AddedBy: cq.From.ID,
				AddedAt: time.Now(),
			}
		}
		owner.Permissions = permissions

		if err := a.db.SaveAdditionalOwner(ctx, *owner); err != nil {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "Could not save owner.")
			return true
		}

		_ = a.tg.AnswerCallbackQuery(cq.ID, "Owner permissions saved.")

		if cq.Message != nil {
			_ = a.tg.EditMessageText(
				cq.Message.Chat.ID,
				cq.Message.MessageID,
				fmt.Sprintf("Additional owner <code>%d</code> has been saved.", userID),
				nil,
			)
		}
		return true
	}

	return false
}
