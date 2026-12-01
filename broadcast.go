
package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/bson"

	"github.com/ishitakaul07-exe/Ishita-music/internal/store"
	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

type broadcastState struct {
	mu         sync.Mutex
	active     bool
	remaining  []int64
	kind       string
	fromChatID int64
	messageID  int
	text       string
	total      int
	sent       int
	failed     int
	startedBy  int64
	cancelCh   chan struct{}
	campaignID string
}

func newBroadcastState() *broadcastState {
	return &broadcastState{}
}

func (a *App) cmdBroadcast(m *telegram.Message, args string) {
	if a.ownerID == 0 || m.From == nil || m.From.ID != a.ownerID {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database connection is unavailable.", nil)
		return
	}

	b := a.broadcast
	b.mu.Lock()
	if b.active {
		remaining := len(b.remaining)
		b.mu.Unlock()
		_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("⚠️ A broadcast is already running (%d remaining). Use /bcancel to stop it.", remaining), nil)
		return
	}
	b.mu.Unlock()

	var kind, text string
	var fromChatID int64
	var messageID int

	args = strings.TrimSpace(args)
	if m.ReplyToMessage != nil {
		kind = "copy"
		fromChatID = m.Chat.ID
		messageID = m.ReplyToMessage.MessageID
	} else if args != "" {
		kind = "text"
		text = args
	} else {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Reply to a message with /broadcast, or use /broadcast <text>.", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	chatIDs, err := a.db.ListBroadcastChats(ctx)
	cancel()
	if err != nil {
		a.log.Error("broadcast chat list failed", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Couldn't load the chat list. Check the logs.", nil)
		return
	}
	if len(chatIDs) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "📭 No chats on file to broadcast to yet.", nil)
		return
	}

	campaignID := fmt.Sprintf("%d", time.Now().UnixNano())
	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	err = a.db.BeginBroadcastCampaign(ctx, campaignID)
	cancel()
	if err != nil {
		a.log.Error("begin broadcast campaign failed", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Couldn't create the broadcast record.", nil)
		return
	}

	b.mu.Lock()
	b.active = true
	b.remaining = chatIDs
	b.kind = kind
	b.fromChatID = fromChatID
	b.messageID = messageID
	b.text = text
	b.total = len(chatIDs)
	b.sent = 0
	b.failed = 0
	b.startedBy = m.From.ID
	b.cancelCh = make(chan struct{})
	b.campaignID = campaignID
	b.mu.Unlock()

	go a.broadcastWorker()
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("📣 Broadcast started — %d chats queued.", len(chatIDs)), nil)
}

func (a *App) broadcastWorker() {
	b := a.broadcast

	for {
		b.mu.Lock()
		if len(b.remaining) == 0 {
			b.mu.Unlock()
			break
		}

		select {
		case <-b.cancelCh:
			b.mu.Unlock()
			goto done
		default:
		}

		chatID := b.remaining[0]
		kind := b.kind
		fromChatID := b.fromChatID
		messageID := b.messageID
		text := b.text
		campaignID := b.campaignID
		b.mu.Unlock()

		var sentMessage *telegram.SentMessage
		var err error

		if kind == "copy" {
        sentMessage, err = a.tg.CopyMessageWithResult(chatID, fromChatID, messageID)
        } else {
        sentMessage, err = a.tg.SendMessage(chatID, text, nil)
     }

		if err == nil && sentMessage != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			saveErr := a.db.SaveBroadcastMessage(ctx, campaignID, store.BroadcastMessageRef{
				ChatID:    chatID,
				MessageID: sentMessage.MessageID,
			})
			cancel()
			if saveErr != nil {
				a.log.Error("saving broadcast message failed", "chat_id", chatID, "err", saveErr)
			}
		}

		b.mu.Lock()
        if err != nil || sentMessage == nil {
	    b.failed++
	    a.log.Warn("broadcast delivery failed", "chat_id", chatID, "err", err)
        } else {
	    b.sent++
        }

		b.remaining = b.remaining[1:]
		checkpoint := (b.sent+b.failed)%25 == 0
		state := bson.M{
			"active": b.active,
			"remaining": b.remaining,
			"kind": b.kind,
			"total": b.total,
			"sent": b.sent,
			"failed": b.failed,
			"started_by": b.startedBy,
		}
		b.mu.Unlock()

		if checkpoint && a.db != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = a.db.PersistBroadcastState(ctx, state)
			cancel()
		}

		time.Sleep(350 * time.Millisecond)
	}

done:
	b.mu.Lock()
	b.active = false
	sent := b.sent
	total := b.total
	failed := b.failed
	startedBy := b.startedBy
	b.mu.Unlock()

	if a.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = a.db.ClearBroadcastState(ctx)
		cancel()
	}

	_, _ = a.tg.SendMessage(startedBy, fmt.Sprintf(
		"✅ Broadcast finished.\nSent: %d/%d\nFailed: %d",
		sent, total, failed,
	), nil)
}

func (a *App) cmdBroadcastStatus(m *telegram.Message) {
	if a.ownerID == 0 || m.From == nil || m.From.ID != a.ownerID {
		return
	}

	b := a.broadcast
	b.mu.Lock()
	active := b.active
	sent := b.sent
	failed := b.failed
	remaining := len(b.remaining)
	total := b.total
	b.mu.Unlock()

	if !active {
		_, _ = a.tg.SendMessage(m.Chat.ID, "ℹ️ No broadcast currently running.", nil)
		return
	}

	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf(
		"📣 <b>Broadcast in progress</b>\nSent: %d | Failed: %d | Remaining: %d | Total: %d",
		sent, failed, remaining, total,
	), nil)
}

func (a *App) cmdBroadcastCancel(m *telegram.Message) {
	if a.ownerID == 0 || m.From == nil || m.From.ID != a.ownerID {
		return
	}

	b := a.broadcast
	b.mu.Lock()
	if !b.active {
		b.mu.Unlock()
		_, _ = a.tg.SendMessage(m.Chat.ID, "ℹ️ No broadcast currently running.", nil)
		return
	}

	select {
	case <-b.cancelCh:
	default:
		close(b.cancelCh)
	}
	b.mu.Unlock()

	_, _ = a.tg.SendMessage(m.Chat.ID, "🛑 Broadcast cancellation requested.", nil)
}

func (a *App) cmdDBroadcast(m *telegram.Message) {
	if a.ownerID == 0 || m.From == nil || m.From.ID != a.ownerID {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database connection is unavailable.", nil)
		return
	}

	a.broadcast.mu.Lock()
	active := a.broadcast.active
	a.broadcast.mu.Unlock()
	if active {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Stop the running broadcast first with /bcancel.", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	messages, err := a.db.GetLastBroadcastMessages(ctx)
	cancel()
	if err != nil {
		a.log.Error("loading broadcast messages failed", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Couldn't load the last broadcast records.", nil)
		return
	}
	if len(messages) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "📭 No saved broadcast messages found.", nil)
		return
	}

	deleted := 0
	failed := 0
	for _, ref := range messages {
		if err := a.tg.DeleteMessage(ref.ChatID, ref.MessageID); err != nil {
			failed++
		} else {
			deleted++
		}
		time.Sleep(50 * time.Millisecond)
	}

	if failed == 0 {
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		_ = a.db.ClearLastBroadcastCampaign(ctx)
		cancel()
	}

	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf(
		"🗑️ <b>Broadcast deletion finished</b>\nDeleted: %d\nFailed: %d",
		deleted, failed,
	), nil)
}





func (a *App) cmdSay(m *telegram.Message, args string) {
	if a.ownerID == 0 || m.From == nil || m.From.ID != a.ownerID {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database connection is unavailable.", nil)
		return
	}

	args = strings.TrimSpace(args)
	parts := strings.Fields(args)

	if len(parts) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID,
			"⚠️ Usage:\n/say UserID message\n/say @username message\n\nFor photo/video: reply to the media with /say @username",
			nil)
		return
	}

	targetsRaw := parts[0]
	message := strings.TrimSpace(strings.TrimPrefix(args, targetsRaw))

	// Reply mode copies the replied message, including photo/video captions
	// and their hidden links, without showing a forwarded-from header.
	copyMode := m.ReplyToMessage != nil
	if !copyMode && message == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID,
			"⚠️ Message cannot be empty. For media, reply to the photo/video with /say @username.",
			nil)
		return
	}

	targets := strings.Split(targetsRaw, ",")
	var targetIDs []int64

	for _, target := range targets {
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}

		id, err := strconv.ParseInt(target, 10, 64)
		if err == nil && id != 0 {
			targetIDs = append(targetIDs, id)
			continue
		}

		if len(targets) != 1 {
			_, _ = a.tg.SendMessage(m.Chat.ID,
				"❌ Multiple targets must be numeric IDs separated by commas.", nil)
			return
		}

		username := strings.ToLower(strings.TrimPrefix(target, "@"))

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		userID, err := a.db.FindKnownUserByUsername(ctx, username)
		cancel()

		if err != nil || userID == 0 {
			_, _ = a.tg.SendMessage(m.Chat.ID,
				"❌ User not found. Ask them to open the bot and send /start first.", nil)
			return
		}

		targetIDs = append(targetIDs, userID)
	}

	if len(targetIDs) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ No valid target IDs.", nil)
		return
	}

	campaignID := fmt.Sprintf("%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err := a.db.BeginSayCampaign(ctx, campaignID)
	cancel()
	if err != nil {
		a.log.Error("begin say campaign failed", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Couldn't create the /say tracking record.", nil)
		return
	}

	sent := 0
	failed := 0
	untracked := 0

	for _, targetID := range targetIDs {
		var sentMessage *telegram.SentMessage

		if copyMode {
			sentMessage, err = a.tg.CopyMessageWithResult(
				targetID,
				m.Chat.ID,
				m.ReplyToMessage.MessageID,
			)
		} else {
			sentMessage, err = a.tg.SendMessage(targetID, message, nil)
		}

		if err != nil || sentMessage == nil {
			failed++
			a.log.Warn("say message failed", "target_id", targetID, "err", err)
		} else {
			sent++

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			saveErr := a.db.SaveSayMessage(ctx, campaignID, store.SayMessageRef{
				ChatID:    targetID,
				MessageID: sentMessage.MessageID,
			})
			cancel()

			if saveErr != nil {
				untracked++
				a.log.Error("saving say message failed", "target_id", targetID, "err", saveErr)
			}
		}

		if len(targetIDs) > 1 {
			time.Sleep(700 * time.Millisecond)
		}
	}

	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf(
		"📨 <b>Say finished</b>\nSent: %d\nFailed: %d\nTracking errors: %d\nTotal: %d",
		sent, failed, untracked, len(targetIDs),
	), nil)
}

func (a *App) cmdDSay(m *telegram.Message) {
	if a.ownerID == 0 || m.From == nil || m.From.ID != a.ownerID {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database connection is unavailable.", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	messages, err := a.db.GetLastSayMessages(ctx)
	cancel()
	if err != nil {
		a.log.Error("loading say messages failed", "err", err)
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Couldn't load the last /say records.", nil)
		return
	}
	if len(messages) == 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "📭 No saved /say messages found.", nil)
		return
	}

	deleted := 0
	failed := 0

	for _, ref := range messages {
		if err := a.tg.DeleteMessage(ref.ChatID, ref.MessageID); err != nil {
			failed++
			a.log.Warn("say message deletion failed",
				"chat_id", ref.ChatID,
				"message_id", ref.MessageID,
				"err", err,
			)
		} else {
			deleted++
		}
		time.Sleep(50 * time.Millisecond)
	}

	if failed == 0 {
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		if err := a.db.ClearLastSayCampaign(ctx); err != nil {
			a.log.Error("clearing say campaign failed", "err", err)
		}
		cancel()
	}

	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf(
		"🗑️ <b>/say deletion finished</b>\nDeleted: %d\nFailed: %d",
		deleted, failed,
	), nil)
}
