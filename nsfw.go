package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

var nsfwSettingsCache sync.Map

var adultTextPattern = regexp.MustCompile(`(?i)(^|[^a-z0-9])(?:porn(?:ography)?|hentai|nudes?|onlyfans|18\\+|adult\\s+(?:content|site|link))($|[^a-z0-9])`)

// Keep this list focused on clear, commonly recognized profanity. Group admins
// are exempt, and the message is never copied or forwarded elsewhere.
var abusiveTextPattern = regexp.MustCompile(`(?i)(^|[^a-z0-9])(?:fuck(?:er|ing|ed|s)?|shit(?:ty|ting|s)?|bitch(?:es)?|asshole(?:s)?|bastard(?:s)?|motherfucker(?:s)?)($|[^a-z0-9])`)

var adultDomains = []string{
	"pornhub.com",
	"xvideos.com",
	"xnxx.com",
	"xhamster.com",
	"redtube.com",
	"youporn.com",
	"onlyfans.com",
}

func (a *App) nsfwEnabled(chatID int64) bool {
	if value, ok := nsfwSettingsCache.Load(chatID); ok {
		return value.(bool)
	}
	enabled := true
	if a.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		stored, err := a.db.GetNSFWEnabled(ctx, chatID)
		cancel()
		if err == nil {
			enabled = stored
		} else {
			a.log.Warn("could not read group safety setting; keeping filter enabled", "chat_id", chatID, "err", err)
		}
	}
	nsfwSettingsCache.Store(chatID, enabled)
	return enabled
}

func containsAdultLink(text string, entities []telegram.MessageEntity) bool {
	candidates := strings.Fields(text)
	for _, entity := range entities {
		if entity.URL != "" {
			candidates = append(candidates, entity.URL)
		}
	}
	for _, candidate := range candidates {
		candidate = strings.ToLower(strings.Trim(candidate, " \\t\\r\\n<>[](){}\\\"'.,!?;:"))
		candidate = strings.TrimPrefix(candidate, "https://")
		candidate = strings.TrimPrefix(candidate, "http://")
		candidate = strings.TrimPrefix(candidate, "www.")
		if cut := strings.IndexAny(candidate, "/?#"); cut >= 0 {
			candidate = candidate[:cut]
		}
		for _, domain := range adultDomains {
			if candidate == domain || strings.HasPrefix(candidate, domain+"/") ||
				strings.HasPrefix(candidate, domain+"?") || strings.HasPrefix(candidate, domain+"#") ||
				strings.HasSuffix(candidate, "."+domain) {
				return true
			}
			if strings.HasPrefix(candidate, "www."+domain) {
				return true
			}
		}
	}
	return false
}

func isAdultContent(text string, entities []telegram.MessageEntity) bool {
	text = strings.TrimSpace(text)
	return adultTextPattern.MatchString(text) || containsAdultLink(text, entities)
}

func isAbusiveContent(text string) bool {
	return abusiveTextPattern.MatchString(strings.TrimSpace(text))
}

// moderateAdultContent applies the group safety filter to text and captions.
// Telegram's Bot API cannot classify the contents of uncaptioned media.
func (a *App) moderateAdultContent(m *telegram.Message) bool {
	if a.isClone || m == nil || m.From == nil || m.From.IsBot ||
		(m.Chat.Type != "group" && m.Chat.Type != "supergroup") {
		return false
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		text = strings.TrimSpace(m.Caption)
	}
	if fields := strings.Fields(text); len(fields) > 0 {
		command := strings.ToLower(fields[0])
		if at := strings.IndexByte(command, '@'); at >= 0 {
			command = command[:at]
		}
		if command == "/nsfw" {
			return false
		}
	}
	if text == "" || !a.nsfwEnabled(m.Chat.ID) {
		return false
	}

	entities := append(append([]telegram.MessageEntity(nil), m.Entities...), m.CaptionEntities...)
	adult := isAdultContent(text, entities)
	abusive := isAbusiveContent(text)
	if !adult && !abusive {
		return false
	}

	// Resolve the sender's role only when a message actually matches. If
	// Telegram cannot verify the role, fail open rather than penalize an admin.
	member, memberErr := a.tg.GetChatMember(m.Chat.ID, m.From.ID)
	if memberErr != nil || member == nil {
		a.log.Warn("could not verify sender role for safety filter; skipping enforcement",
			"chat_id", m.Chat.ID, "user_id", m.From.ID, "err", memberErr)
		return false
	}
	if member.Status == "creator" || member.Status == "administrator" {
		return false
	}

	if err := a.tg.DeleteMessage(m.Chat.ID, m.MessageID); err != nil {
		a.log.Warn("could not remove safety-filtered message; check delete-message permission",
			"chat_id", m.Chat.ID, "message_id", m.MessageID, "err", err)
		return true
	}

	action := "SAFETY_FILTER_REMOVAL"
	if abusive {
		// Restrict the sender for one hour. This is temporary and does not ban
		// or remove the person from the group.
		perms := telegram.ChatPermissions{}
		until := time.Now().Add(time.Hour).Unix()
		if err := a.tg.RestrictChatMember(m.Chat.ID, m.From.ID, perms, until); err != nil {
			a.log.Warn("could not temporarily restrict abusive sender; check restrict-members permission",
				"chat_id", m.Chat.ID, "user_id", m.From.ID, "err", err)
		} else {
			action = "SAFETY_FILTER_REMOVAL_AND_RESTRICTION"
		}
	}
	a.recordAudit(m.From.ID, m.From.ID, m.Chat.ID, action)

	warning := "🛡️ <b>Group safety filter</b>\\nAdult content and links aren't allowed here."
	if abusive {
		warning = "🛡️ <b>Group safety filter</b>\\nAbusive language was removed. The sender may be restricted for one hour."
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, warning, nil)
	return true
}

func (a *App) cmdNSFW(m *telegram.Message, args string) {
	if m == nil || m.From == nil {
		return
	}
	if m.Chat.Type != "group" && m.Chat.Type != "supergroup" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Use /nsfw inside a group.", nil)
		return
	}
	if !a.requireGroupAdmin(m) {
		return
	}

	switch strings.ToLower(strings.TrimSpace(args)) {
	case "on":
		if a.db == nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "💾 MongoDB is required to save this setting.", nil)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := a.db.SetNSFWEnabled(ctx, m.Chat.ID, true)
		cancel()
		if err != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Couldn't save the safety setting.", nil)
			return
		}
		nsfwSettingsCache.Store(m.Chat.ID, true)
		a.recordAudit(m.From.ID, 0, m.Chat.ID, "SAFETY_FILTER_ENABLED")
		_, _ = a.tg.SendMessage(m.Chat.ID, "🛡️ <b>Group safety filter enabled.</b>\\nAdult content, known adult links, and abusive language will be removed.", nil)
	case "off":
		if a.db == nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "💾 MongoDB is required to save this setting.", nil)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := a.db.SetNSFWEnabled(ctx, m.Chat.ID, false)
		cancel()
		if err != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Couldn't save the safety setting.", nil)
			return
		}
		nsfwSettingsCache.Store(m.Chat.ID, false)
		a.recordAudit(m.From.ID, 0, m.Chat.ID, "SAFETY_FILTER_DISABLED")
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Group safety filter disabled.</b>", nil)
	case "", "status":
		status := "ON 🛡️"
		if !a.nsfwEnabled(m.Chat.ID) {
			status = "OFF ⚠️"
		}
		_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("🛡️ <b>Group safety filter:</b> %s\\n\\nCommands: <code>/nsfw on</code> · <code>/nsfw off</code> · <code>/nsfw status</code>", status), nil)
	default:
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: <code>/nsfw on</code>, <code>/nsfw off</code>, or <code>/nsfw status</code>.", nil)
	}
}
