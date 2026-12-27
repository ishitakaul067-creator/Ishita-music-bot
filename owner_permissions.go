
package main

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// Reads OWNER_IDS (comma-separated) and keeps OWNER_ID as fallback.
func loadMainOwnerIDs() (map[int64]bool, int64) {
	ids := make(map[int64]bool)
	var primary int64

	raw := strings.TrimSpace(os.Getenv("OWNER_IDS"))
	if raw != "" {
		for _, part := range strings.Split(raw, ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
			if err != nil || id <= 0 {
				continue
			}
			ids[id] = true
			if primary == 0 {
				primary = id
			}
		}
	}

	legacyID, _ := strconv.ParseInt(strings.TrimSpace(os.Getenv("OWNER_ID")), 10, 64)
	if legacyID > 0 {
		ids[legacyID] = true
		if primary == 0 {
			primary = legacyID
		}
	}

	return ids, primary
}

func (a *App) isMainOwner(userID int64) bool {
	if userID == 0 {
		return false
	}
	if userID == a.ownerID && a.ownerID != 0 {
		return true
	}
	return a.ownerIDs[userID]
}

func (a *App) hasOwnerPermission(userID int64, permission string) bool {
	if a.isMainOwner(userID) {
		return true
	}
	if a.hasAMCommandUnlock(userID) {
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

	// Never post private owner-permission errors into a group. Tell only
	// the person who invoked the command, in their private chat.
	_, _ = a.tg.SendMessage(m.From.ID,
		"🔒 <b>You don't have permission to use this command.</b>\n\nPlease contact the main owner if you need access.",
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
