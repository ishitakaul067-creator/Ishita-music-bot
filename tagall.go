package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// rememberGroupMember records a human only after Telegram exposes them in a
// group message or a new_chat_members update. The Bot API cannot enumerate
// every existing member, so this is intentionally an observed-members list.
func (a *App) rememberGroupMember(chatID int64, user telegram.User) {
	if user.ID == 0 || user.IsBot {
		return
	}
	a.memberMu.Lock()
	if a.groupMembers == nil {
		a.groupMembers = make(map[int64]map[int64]telegram.User)
	}
	if a.groupMembers[chatID] == nil {
		a.groupMembers[chatID] = make(map[int64]telegram.User)
	}
	a.groupMembers[chatID][user.ID] = user
	a.memberMu.Unlock()
}

// cmdTagAll is restricted to the main owner or a Telegram group admin.
// It mentions only members observed by this running bot instance.
func (a *App) cmdTagAll(m *telegram.Message) {
	if m == nil || m.From == nil || (m.Chat.Type != "group" && m.Chat.Type != "supergroup") {
		if m != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Use /tagall inside a group.", nil)
		}
		return
	}
	allowed := a.isMainOwner(m.From.ID)
	if !allowed {
		ok, err := a.tg.IsAdmin(m.Chat.ID, m.From.ID)
		allowed = err == nil && ok
	}
	if !allowed {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Only group admins can use /tagall.", nil)
		return
	}

	a.memberMu.RLock()
	members := make([]telegram.User, 0, len(a.groupMembers[m.Chat.ID]))
	for _, member := range a.groupMembers[m.Chat.ID] {
		members = append(members, member)
	}
	a.memberMu.RUnlock()

	if len(members) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "No members have been observed yet. Members will be added as they join or send messages.", nil)
		return
	}
	sort.Slice(members, func(i, j int) bool { return members[i].ID < members[j].ID })

	const batchSize = 20
	for start := 0; start < len(members); start += batchSize {
		end := start + batchSize
		if end > len(members) {
			end = len(members)
		}
		var b strings.Builder
		if start == 0 {
			b.WriteString(fmt.Sprintf("📢 <b>Tagging observed members · %d</b>\n\n", len(members)))
		}
		for _, member := range members[start:end] {
			name := strings.TrimSpace(member.FirstName + " " + member.LastName)
			if name == "" {
				name = "Member"
			}
			b.WriteString("• ")
			b.WriteString(mentionUser(member.ID, name))
			b.WriteByte('\n')
		}
		if _, err := a.tg.SendMessage(m.Chat.ID, b.String(), nil); err != nil {
			a.log.Warn("tagall batch failed", "chat_id", m.Chat.ID, "err", err)
			_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ I couldn't send the remaining mentions. Please check that I can send messages in this group.", nil)
			return
		}
	}
}
