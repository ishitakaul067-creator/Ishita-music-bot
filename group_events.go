package main

import (
	"fmt"
	"strings"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// handleBotGroupMembershipChange privately notifies configured owner inboxes
// when the main bot is added to a group. It never posts admin identities in a group.
func (a *App) handleBotGroupMembershipChange(change *telegram.ChatMemberUpdated) {
	if change == nil || (change.Chat.Type != "group" && change.Chat.Type != "supergroup") {
		return
	}
	if change.NewChatMember.User == nil || change.NewChatMember.User.ID != a.botID {
		return
	}
	if change.OldChatMember.Status != "left" && change.OldChatMember.Status != "kicked" {
		return
	}
	status := change.NewChatMember.Status
	if status != "member" && status != "administrator" {
		return
	}
	title := strings.TrimSpace(change.Chat.Title)
	if title == "" { title = "Telegram group" }
	addedBy := strings.TrimSpace(strings.Join([]string{change.From.FirstName, change.From.LastName}, " "))
	if addedBy == "" { addedBy = "Unknown" }
	message := fmt.Sprintf("💜 <b>Ishita Music Bot was added to a group</b>\n\n👥 <b>Group:</b> %s\n🆔 <b>Group ID:</b> <code>%d</code>\n👤 <b>Added by:</b> %s\n⚙️ <b>Bot status:</b> %s",
		htmlEscape(title), change.Chat.ID, htmlEscape(addedBy), htmlEscape(status))
	recipients := make(map[int64]bool)
	if a.ownerID > 0 { recipients[a.ownerID] = true }
	for id := range a.ownerIDs { if id > 0 { recipients[id] = true } }
	for id := range recipients {
		if _, err := a.tg.SendMessage(id, message, nil); err != nil {
			a.log.Warn("could not send private group-added notice", "owner_id", id, "group_id", change.Chat.ID, "err", err)
		}
	}
}
