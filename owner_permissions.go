
package main

import (
	"context"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

func (a *App) isMainOwner(userID int64) bool {
	return userID != 0 && a.ownerID != 0 && userID == a.ownerID
}

func (a *App) hasOwnerPermission(userID int64, permission string) bool {
	// Main owner always has full access.
	if a.isMainOwner(userID) {
		return true
	}

	if userID == 0 || a.db == nil {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	owner, err := a.db.GetAdditionalOwner(ctx, userID)
	if err != nil || owner == nil {
		return false
	}

	p := owner.Permissions

	switch permission {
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

func (a *App) requireOwnerPermission(m *telegram.Message, permission string) bool {
	if m == nil || m.From == nil {
		return false
	}

	if a.hasOwnerPermission(m.From.ID, permission) {
		return true
	}

	_, _ = a.tg.SendMessage(
		m.Chat.ID,
		"🔒 <b>You don't have permission to use this command.</b>",
		nil,
	)
	return false
}

func (a *App) requireCallbackPermission(cq *telegram.CallbackQuery, permission string) bool {
	if cq == nil || cq.From == nil {
		return false
	}

	if a.hasOwnerPermission(cq.From.ID, permission) {
		return true
	}

	_ = a.tg.AnswerCallbackQuery(
		cq.ID,
		"You don't have permission to use this action.",
	)
	return false
}
