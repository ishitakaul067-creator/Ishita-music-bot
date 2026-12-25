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

var adultTextPattern = regexp.MustCompile(`(?i)(^|[^a-z0-9])(?:porn(?:ography)?|hentai|nudes?|onlyfans|18\+|adult\s+(?:content|site|link))($|[^a-z0-9])`)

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
		candidate = strings.ToLower(strings.Trim(candidate, " \t\r\n<>[](){}\"'.,!?;:"))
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

// notifyOwnersAboutAdminViolation alerts configured owners when a group admin posts
// content caught by the safety filter. The original is copied before deletion.
func (a *App) notifyOwnersAboutAdminViolation(m *telegram.Message, memberStatus string) {
	if m == nil || m.From == nil || len(a.ownerIDs) == 0 {
		return
	}
	name := strings.TrimSpace(m.From.FirstName + " " + m.From.LastName)
	if name == "" {
		name = "Unknown"
	}
	link := messagePermalink(m.Chat, m.MessageID)
	for ownerID := range a.ownerIDs {
		header := fmt.Sprintf(
			"⚠️ <b>Admin safety alert</b>\n\n📍 Group: %s\n👤 Admin: <a href=\"tg://user?id=%d\">%s</a>\n🛡️ Role: <b>%s</b>\n📝 Message ID: <code>%d</code>",
			htmlEscape(m.Chat.Title), m.From.ID, htmlEscape(name), htmlEscape(memberStatus), m.MessageID,
		)
		if link != "" {
			header += fmt.Sprintf("\n🔎 <a href=\"%s\">See message</a>", htmlEscape(link))
		}
		if _, err := a.tg.SendMessage(ownerID, header, nil); err != nil {
			a.log.Warn("could not send admin safety alert", "owner_id", ownerID, "err", err)
			continue
		}
		if _, err := a.tg.CopyMessageWithResult(ownerID, m.Chat.ID, m.MessageID); err != nil {
			a.log.Warn("could not copy admin violation to owner", "owner_id", ownerID, "err", err)
		}
	}
}

// moderateAdultContent applies the lightweight text/link filter. Telegram's
// Bot API does not expose image contents for classification, so uncaptioned
// photos/videos are not claimed to be scanned here.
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
	if !isAdultContent(text, append(append([]telegram.MessageEntity(nil), m.Entities...), m.CaptionEntities...)) {
		return false
	}

	// Admins are covered by the same filter. If an admin triggers it, alert
	// the configured owners and forward a copy for review before deletion.
	if member, err := a.tg.GetChatMember(m.Chat.ID, m.From.ID); err == nil && member != nil {
		if member.Status == "creator" || member.Status == "administrator" {
			role := "Admin"
			if member.Status == "creator" {
				role = "Owner"
			}
			a.notifyOwnersAboutAdminViolation(m, role)
		}
	}

	err := a.tg.DeleteMessage(m.Chat.ID, m.MessageID)
	if err != nil {
		a.log.Warn("could not remove adult-content message; check delete-message permission", "chat_id", m.Chat.ID, "message_id", m.MessageID, "err", err)
		return true
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "🛡️ <b>Group safety filter</b>\nAdult content and links aren't allowed here.", nil)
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
		_, _ = a.tg.SendMessage(m.Chat.ID, "🛡️ <b>Group safety filter enabled.</b>\nExplicit text and known adult links will be removed.", nil)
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
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ <b>Group safety filter disabled.</b>", nil)
	case "", "status":
		status := "ON 🛡️"
		if !a.nsfwEnabled(m.Chat.ID) {
			status = "OFF ⚠️"
		}
		_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("🛡️ <b>Group safety filter:</b> %s\n\nCommands: <code>/nsfw on</code> · <code>/nsfw off</code>", status), nil)
	default:
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: <code>/nsfw on</code>, <code>/nsfw off</code>, or <code>/nsfw status</code>.", nil)
	}
}
