package main

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/hex"
	"fmt"
	mathrand "math/rand"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/assets"
	"github.com/ishitakaul07-exe/Ishita-music/internal/store"
	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

const joinRequestSupportURL = "https://t.me/eeshuu"
const joinRequestUpdatesURL = "https://t.me/+kxJesA4s3CViOTll"

func newJoinRequestToken() (string, error) {
	b := make([]byte, 16)
	if _, err := cryptorand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (a *App) handleJoinRequest(request *telegram.ChatJoinRequest) {
	if request == nil || request.From.ID == 0 {
		return
	}
	a.notifyOwnerJoinRequest(request)
	if request.UserChatID == 0 {
		a.log.Warn("join request has no private chat window for welcome DM", "user_id", request.From.ID, "chat_id", request.Chat.ID)
		return
	}

	name := strings.TrimSpace(strings.Join([]string{request.From.FirstName, request.From.LastName}, " "))
	if name == "" {
		name = "there"
	}
	chatTitle := request.Chat.Title
	if chatTitle == "" {
		chatTitle = "the group"
	}

	message := strings.Join([]string{
		fmt.Sprintf("💜 <b>Welcome, %s!</b>", htmlEscape(name)),
		"",
		fmt.Sprintf("📩 Your request to join <b>%s</b> has been received.", htmlEscape(chatTitle)),
		"",
		`While you wait, explore <a href="https://t.me/Ishiivibesbot">Ishita Music Bot</a>.`,
		"",
		"• High Quality Music",
		"• Fast &amp; Smooth Playback",
		"• Stable Experience",
		"",
		"✨ Use /start to begin.",
	}, "\n")

	// VERIFY opens the bot with a one-time /start payload. Approval happens
	// only after Telegram delivers that /start message from the matching user.
	keyboard := telegram.InlineKeyboard{{
		{Text: "🛟 SUPPORT", URL: joinRequestSupportURL},
		{Text: "📢 UPDATES", URL: joinRequestUpdatesURL},
	}}
	if a.db != nil && a.botUsername != "" {
		token, err := newJoinRequestToken()
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err = a.db.SaveJoinRequest(ctx, store.JoinRequestRecord{
				Token: token, ChatID: request.Chat.ID, UserID: request.From.ID,
				UserChatID: request.UserChatID, CreatedAt: time.Now().Unix(),
			})
			cancel()
		}
		if err == nil {
			verifyURL := fmt.Sprintf("https://t.me/%s?start=jr_%s", a.botUsername, token)
			keyboard = append(telegram.InlineKeyboard{{
				{Text: "✅ VERIFY", URL: verifyURL, Style: telegram.StyleSuccess},
			}}, keyboard...)
		} else {
			a.log.Warn("join-request verification setup failed; sending welcome without verify button", "user_id", request.From.ID, "err", err)
		}
	} else if a.db == nil {
		a.log.Warn("MongoDB unavailable; sending join-request welcome without verify button", "chat_id", request.Chat.ID)
	}

	// Preserve rotating banners when configured; otherwise use a plain text DM.
	var sendErr error
	if a.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		banners, listErr := a.db.ListJoinBanners(ctx)
		cancel()
		if listErr != nil {
			a.log.Warn("could not load join-request banners", "err", listErr)
		}
		if len(banners) > 0 {
			_, sendErr = a.tg.SendPhoto(request.UserChatID, banners[mathrand.Intn(len(banners))], message, keyboard)
			if sendErr != nil {
				// Saved Telegram file IDs can become invalid after the bot token
				// is rotated. Do not lose the entire DM: fall back to the bundled
				// default banner, then to a text-only welcome if media also fails.
				a.log.Warn("saved join-request banner failed; falling back to default banner", "user_id", request.From.ID, "err", sendErr)
				_, sendErr = a.tg.SendCachedPhoto(request.UserChatID, "join-request-default", assets.DP, message, keyboard)
			}
		} else {
			_, sendErr = a.tg.SendCachedPhoto(request.UserChatID, "join-request-default", assets.DP, message, keyboard)
		}
	} else {
		_, sendErr = a.tg.SendMessage(request.UserChatID, message, keyboard)
	}
	if sendErr != nil {
		a.log.Warn("join-request media welcome failed; trying text-only DM", "user_chat_id", request.UserChatID, "user_id", request.From.ID, "err", sendErr)
		if _, textErr := a.tg.SendMessage(request.UserChatID, message, keyboard); textErr != nil {
			a.log.Warn("could not send join-request welcome", "user_chat_id", request.UserChatID, "user_id", request.From.ID, "err", textErr)
		}
	}
}

func (a *App) verifyJoinRequestFromStart(m *telegram.Message, payload string) bool {
	payload = strings.TrimSpace(payload)
	if !strings.HasPrefix(payload, "jr_") {
		return false
	}
	if m == nil || m.From == nil || m.Chat.Type != "private" {
		return true
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Verification is temporarily unavailable. Please contact support.", nil)
		return true
	}
	token := strings.TrimPrefix(payload, "jr_")
	if len(token) != 32 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ This verification link is invalid.", nil)
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	record, err := a.db.GetJoinRequest(ctx, token)
	cancel()
	if err != nil || record == nil || record.UserID != m.From.ID || record.UserChatID != m.Chat.ID {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ This verification link is invalid, expired, or belongs to another user.", nil)
		return true
	}
	// Verification only confirms that the requester opened the bot.
	// It must never approve the pending group join request or add the user
	// to the group. The group admins remain responsible for that decision.

	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	if err := a.db.DeleteJoinRequest(ctx, token); err != nil {
		a.log.Warn("could not remove completed join-request token", "err", err)
	}
	cancel()
	_, _ = a.tg.SendMessage(m.Chat.ID, "✅ <b>BOT VERIFICATION COMPLETE</b>\n\nYou have successfully started Ishita Music Bot. Your group join request is still pending and has <b>not</b> been approved. Group admins decide whether to let you in.", nil)
	return true
}

func (a *App) cbVerifyJoinRequest(cq *telegram.CallbackQuery) {
	if cq == nil {
		return
	}
	_ = a.tg.AnswerCallbackQuery(cq.ID, "Please use the VERIFY link to start verification.")
}

func (a *App) cmdJoinBanner(m *telegram.Message) {
	if m == nil || m.From == nil || !a.isMainOwner(m.From.ID) {
		if m != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Main owner only.", nil)
		}
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ MongoDB is not connected.", nil)
		return
	}
	if m.ReplyToMessage == nil || len(m.ReplyToMessage.Photo) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Reply to a photo with /banner to add it to the global join-request banner collection.", nil)
		return
	}
	photos := m.ReplyToMessage.Photo
	fileID := photos[len(photos)-1].FileID
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err := a.db.AddJoinBanner(ctx, fileID)
	cancel()
	if err != nil {
		a.log.Warn("could not save join-request banner", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't save that banner.", nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, "✅ Banner added. Existing banners were kept.", nil)
}

func (a *App) cmdJoinBannerList(m *telegram.Message) {
	if m == nil || m.From == nil || !a.isMainOwner(m.From.ID) {
		if m != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Main owner only.", nil)
		}
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ MongoDB is not connected.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	banners, err := a.db.ListJoinBanners(ctx)
	cancel()
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't load the banner list.", nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("🖼 Saved join-request banners: <b>%d</b>", len(banners)), nil)
}

func (a *App) cmdRemoveJoinBanners(m *telegram.Message) {
	if m == nil || m.From == nil || !a.isMainOwner(m.From.ID) {
		if m != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Main owner only.", nil)
		}
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ MongoDB is not connected.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	count, err := a.db.ClearJoinBanners(ctx)
	cancel()
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't clear the banners.", nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("🗑 Removed %d saved banner(s). Pending join requests were not changed.", count), nil)
}
