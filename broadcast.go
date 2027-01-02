
package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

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
	fileID     string
	entities   []telegram.MessageEntity
	total      int
	sent       int
	failed     int
	startedBy  int64
	cancelCh   chan struct{}
	campaignID string
	pinAfter   bool
	pinFailed  int
	blocked int
	unavailable int
	noPermission int
	otherFailed int
}

func newBroadcastState() *broadcastState {
	return &broadcastState{}
}

func (a *App) cmdBroadcast(m *telegram.Message, args string) { a.cmdBroadcastMode(m, args, false) }

func (a *App) cmdPinBroadcast(m *telegram.Message, args string) { a.cmdBroadcastMode(m, args, true) }

func (a *App) cmdBroadcastMode(m *telegram.Message, args string, pinAfter bool) {
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "broadcast") {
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
    var kind, text, fileID string
    var fromChatID int64
    var messageID int
    var entities []telegram.MessageEntity

    args = strings.TrimSpace(args)

    mediaMode := len(m.Photo) > 0 || m.Video != nil

    if mediaMode {
	caption := m.Caption
	entities = m.CaptionEntities

	leading := len(caption) - len(strings.TrimLeft(caption, " \t\r\n"))
	caption = caption[leading:]

	commandEnd := strings.IndexAny(caption, " \t\r\n")
	if commandEnd < 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Caption format: /broadcast your caption", nil)
		return
	}

	command := strings.ToLower(caption[:commandEnd])
	if command != "/broadcast" && !strings.HasPrefix(command, "/broadcast@") {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Media caption must start with /broadcast.", nil)
		return
	}

	rest := caption[commandEnd:]
	spaces := len(rest) - len(strings.TrimLeft(rest, " \t\r\n"))
	text = strings.TrimLeft(rest, " \t\r\n")

	removedBytes := leading + commandEnd + spaces
	entities = shiftSayCaptionEntities(m.Caption, entities, removedBytes)

	if len(m.Photo) > 0 {
		kind = "photo"
		fileID = m.Photo[len(m.Photo)-1].FileID
	} else if m.Video != nil {
		kind = "video"
		fileID = m.Video.FileID
	}

} else if m.ReplyToMessage != nil {
	kind = "copy"
	fromChatID = m.Chat.ID
	messageID = m.ReplyToMessage.MessageID

} else if args != "" {
	kind = "text"
	text = args

} else {
	_, _ = a.tg.SendMessage(m.Chat.ID,
		"⚠️ Reply to a message with /broadcast, use /broadcast text, or attach photo/video with caption /broadcast.",
		nil)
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
    b.fileID = fileID
    b.entities = entities
    b.total = len(chatIDs)
	b.sent = 0
	b.failed = 0
	b.startedBy = m.From.ID
	b.cancelCh = make(chan struct{})
	b.campaignID = campaignID
	b.pinAfter = pinAfter
	b.pinFailed = 0
	b.blocked = 0
	b.unavailable = 0
	b.noPermission = 0
	b.otherFailed = 0
	b.mu.Unlock()

	go a.broadcastWorker()
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("📣 Broadcast started — %d chats queued.", len(chatIDs)), nil)
}

// classifyBroadcastFailure groups Telegram Bot API failures for the owner report.
// It does not bypass Telegram privacy or membership restrictions.
func classifyBroadcastFailure(err error) string {
	if err == nil { return "other" }
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "bot was blocked by the user"), strings.Contains(msg, "user is deactivated"), strings.Contains(msg, "bot can't initiate conversation"):
		return "blocked"
	case strings.Contains(msg, "chat not found"), strings.Contains(msg, "bot was kicked"), strings.Contains(msg, "kicked from the group chat"), strings.Contains(msg, "group chat was upgraded"):
		return "unavailable"
	case strings.Contains(msg, "not enough rights"), strings.Contains(msg, "have no rights"), strings.Contains(msg, "chat_write_forbidden"), strings.Contains(msg, "forbidden: bot is not a member"):
		return "no_permission"
	default:
		return "other"
	}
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
        fileID := b.fileID
        entities := append([]telegram.MessageEntity(nil), b.entities...)
        campaignID := b.campaignID
        b.mu.Unlock()

		var sentMessage *telegram.SentMessage
		var err error

		switch kind {
        case "copy":
	       sentMessage, err = a.tg.CopyMessageWithResult(chatID, fromChatID, messageID)

        case "photo":
	       sentMessage, err = a.tg.SendPhotoFile(chatID, fileID, text, entities)

        case "video":
       	   sentMessage, err = a.tg.SendVideoFile(chatID, fileID, text, entities)

        default:
	       sentMessage, err = a.tg.SendMessage(chatID, text, nil)
         }

		if err == nil && sentMessage != nil {
			if b.pinAfter {
				if pinErr := a.tg.PinChatMessage(chatID, sentMessage.MessageID); pinErr != nil {
					b.mu.Lock(); b.pinFailed++; b.mu.Unlock()
					a.log.Warn("pinning broadcast message failed", "chat_id", chatID, "err", pinErr)
				}
			}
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
			reason := classifyBroadcastFailure(err)
			switch reason {
			case "blocked": b.blocked++
			case "unavailable": b.unavailable++
			case "no_permission": b.noPermission++
			default: b.otherFailed++
			}
			a.log.Warn("broadcast delivery failed", "chat_id", chatID, "reason", reason, "err", err)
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
	pinFailed := b.pinFailed
	blocked := b.blocked
	unavailable := b.unavailable
	noPermission := b.noPermission
	otherFailed := b.otherFailed
	startedBy := b.startedBy
	b.mu.Unlock()

	if a.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = a.db.ClearBroadcastState(ctx)
		cancel()
	}

	_, _ = a.tg.SendMessage(startedBy, fmt.Sprintf(
		"✅ Broadcast finished.\nSent: %d/%d\nFailed: %d\n🚫 Bot blocked: %d\n🔎 Chat unavailable: %d\n🔒 No permission: %d\n⚠️ Other errors: %d\n📌 Pin failed: %d",
		sent, total, failed, blocked, unavailable, noPermission, otherFailed, pinFailed,
	), nil)
}

func (a *App) cmdBroadcastStatus(m *telegram.Message) {
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "broadcast") {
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
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "broadcast") {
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
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "broadcast") {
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


func shiftSayCaptionEntities(caption string, entities []telegram.MessageEntity, removedBytes int) []telegram.MessageEntity {
	if len(entities) == 0 {
		return nil
	}

	if removedBytes < 0 || removedBytes > len(caption) {
		return nil
	}

	shift := len(utf16.Encode([]rune(caption[:removedBytes])))
	result := make([]telegram.MessageEntity, 0, len(entities))

	for _, entity := range entities {
		end := entity.Offset + entity.Length

		// Ignore entities overlapping the removed command and target.
		if entity.Offset < shift || end <= shift {
			continue
		}

		entity.Offset -= shift
		result = append(result, entity)
	}

	return result
}


func (a *App) cmdSay(m *telegram.Message, args string) {
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "say") {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database connection is unavailable.", nil)
		return
	}

	args = strings.TrimSpace(args)

	mediaMode := len(m.Photo) > 0 || m.Video != nil
	copyMode := m.ReplyToMessage != nil && !mediaMode

	var targetsRaw string
	var message string
	var entities []telegram.MessageEntity

	if mediaMode {
		// Attached media command must be present in the caption.
		caption := m.Caption
		entities = m.CaptionEntities

		// Remove leading whitespace.
		leading := len(caption) - len(strings.TrimLeft(caption, " \t\r\n"))
		caption = caption[leading:]

		// Read /say command.
		commandEnd := strings.IndexAny(caption, " \t\r\n")
		if commandEnd < 0 {
			_, _ = a.tg.SendMessage(m.Chat.ID,
				"⚠️ Caption format: /say UserID your message", nil)
			return
		}

		command := strings.ToLower(caption[:commandEnd])
		if command != "/say" && !strings.HasPrefix(command, "/say@") {
			_, _ = a.tg.SendMessage(m.Chat.ID,
				"⚠️ Media caption must start with /say.", nil)
			return
		}

		rest := caption[commandEnd:]
		spaces := len(rest) - len(strings.TrimLeft(rest, " \t\r\n"))
		rest = rest[spaces:]

		// Read target.
		targetEnd := strings.IndexAny(rest, " \t\r\n")
		if targetEnd < 0 {
			targetsRaw = rest
			message = ""
			entities = shiftSayCaptionEntities(
				m.Caption, entities, leading+commandEnd+spaces+len(rest),
			)
		} else {
			targetsRaw = rest[:targetEnd]

			afterTarget := rest[targetEnd:]
			targetSpaces := len(afterTarget) - len(strings.TrimLeft(afterTarget, " \t\r\n"))
			message = strings.TrimLeft(afterTarget, " \t\r\n")

			removedBytes := leading + commandEnd + spaces + targetEnd + targetSpaces
			entities = shiftSayCaptionEntities(m.Caption, entities, removedBytes)
		}
	} else {
		parts := strings.Fields(args)
		if len(parts) == 0 {
			_, _ = a.tg.SendMessage(m.Chat.ID,
				"⚠️ Usage:\n/say UserID message\n/say @username message\n\nFor photo/video, attach media with caption:\n/say UserID caption",
				nil)
			return
		}

		targetsRaw = parts[0]
		message = strings.TrimSpace(strings.TrimPrefix(args, targetsRaw))
	}

	if targetsRaw == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Target is missing.", nil)
		return
	}

	if !mediaMode && !copyMode && message == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Message cannot be empty.", nil)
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

		switch {
		case mediaMode && len(m.Photo) > 0:
			photo := m.Photo[len(m.Photo)-1]
			sentMessage, err = a.tg.SendPhotoFile(
				targetID, photo.FileID, message, entities,
			)

		case mediaMode && m.Video != nil:
			sentMessage, err = a.tg.SendVideoFile(
				targetID, m.Video.FileID, message, entities,
			)

		case copyMode:
			sentMessage, err = a.tg.CopyMessageWithResult(
				targetID, m.Chat.ID, m.ReplyToMessage.MessageID,
			)

		default:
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
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "say") {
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


// /pinall and /unpinall affect only the latest broadcast campaign, never
// unrelated pinned messages in a group.
func (a *App) cmdPinAll(m *telegram.Message) {
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "broadcast") { return }
	if a.db == nil { _, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database connection is unavailable.", nil); return }
	a.broadcast.mu.Lock(); active := a.broadcast.active; a.broadcast.mu.Unlock()
	if active { _, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Wait for the running broadcast to finish first.", nil); return }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	refs, err := a.db.GetLastBroadcastMessages(ctx); cancel()
	if err != nil { _, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't load the last broadcast.", nil); return }
	if len(refs) == 0 { _, _ = a.tg.SendMessage(m.Chat.ID, "📭 No saved broadcast messages to pin.", nil); return }
	pinned, failed := 0, 0
	for _, ref := range refs { if err := a.tg.PinChatMessage(ref.ChatID, ref.MessageID); err != nil { failed++ } else { pinned++ }; time.Sleep(50*time.Millisecond) }
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("📌 <b>Pin all finished</b>\nPinned: %d\nFailed: %d", pinned, failed), nil)
}

func (a *App) cmdUnpinAll(m *telegram.Message) {
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "broadcast") { return }
	if a.db == nil { _, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database connection is unavailable.", nil); return }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	refs, err := a.db.GetLastBroadcastMessages(ctx); cancel()
	if err != nil { _, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't load the last broadcast.", nil); return }
	if len(refs) == 0 { _, _ = a.tg.SendMessage(m.Chat.ID, "📭 No saved broadcast messages to unpin.", nil); return }
	unpinned, failed := 0, 0
	for _, ref := range refs { if err := a.tg.UnpinChatMessage(ref.ChatID, ref.MessageID); err != nil { failed++ } else { unpinned++ }; time.Sleep(50*time.Millisecond) }
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("📍 <b>Unpin all finished</b>\nUnpinned: %d\nFailed: %d", unpinned, failed), nil)
}

func (a *App) cmdPinStatus(m *telegram.Message) {
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "broadcast") { return }
	if a.db == nil { _, _ = a.tg.SendMessage(m.Chat.ID, "💾 Database connection is unavailable.", nil); return }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	refs, err := a.db.GetLastBroadcastMessages(ctx); cancel()
	if err != nil { _, _ = a.tg.SendMessage(m.Chat.ID, "❌ Couldn't load pin status.", nil); return }
	a.broadcast.mu.Lock(); active, autoPin, pinFailed := a.broadcast.active, a.broadcast.pinAfter, a.broadcast.pinFailed; a.broadcast.mu.Unlock()
	mode := "Manual pin"
	if active && autoPin { mode = "Auto-pin broadcast running" }
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf("📌 <b>Pin status</b>\nMode: %s\nLatest broadcast messages tracked: %d\nPin failures in current/last run: %d\n\nUse /pinall to pin the latest broadcast or /unpinall to unpin it.", mode, len(refs), pinFailed), nil)
}

func (a *App) cmdPinBroadcastCancel(m *telegram.Message) {
	if m == nil || m.From == nil || !a.hasOwnerPermission(m.From.ID, "broadcast") { return }
	a.broadcast.mu.Lock(); active, pinning := a.broadcast.active, a.broadcast.pinAfter; a.broadcast.mu.Unlock()
	if !active || !pinning { _, _ = a.tg.SendMessage(m.Chat.ID, "ℹ️ No pin-broadcast is running.", nil); return }
	a.cmdBroadcastCancel(m)
}
