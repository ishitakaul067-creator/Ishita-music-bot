package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/session"
	gotd "github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// Ek time par sirf ek MTProto client session file use kare.
var mtprotoMu sync.Mutex

func sessionPath() string {
	if p := os.Getenv("SESSION_PATH"); p != "" {
		return p
	}
	return "mtproto.session"
}

func (a *App) rememberGroupMember(chatID int64, user telegram.User) {
	if user.ID == 0 {
		return
	}
	a.memberMu.Lock()
	defer a.memberMu.Unlock()
	if a.groupMembers == nil {
		a.groupMembers = make(map[int64]map[int64]telegram.User)
	}
	if a.groupMembers[chatID] == nil {
		a.groupMembers[chatID] = make(map[int64]telegram.User)
	}
	a.groupMembers[chatID][user.ID] = user
}

type tagMember struct {
	id   int64
	name string
}

func fetchMembers(chatID int64, chatType string) ([]tagMember, error) {
	mtprotoMu.Lock()
	defer mtprotoMu.Unlock()

	// Timeout lock milne ke baad shuru hota hai.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	apiID, err := strconv.Atoi(os.Getenv("API_ID"))
	if err != nil {
		return nil, fmt.Errorf("invalid API_ID: %w", err)
	}

	client := gotd.NewClient(apiID, os.Getenv("API_HASH"), gotd.Options{
		SessionStorage: &session.FileStorage{Path: sessionPath()},
		NoUpdates:      true,
	})

	var out []tagMember
	seen := map[int64]bool{}

	add := func(u tg.UserClass, allowed map[int64]bool) {
		user, ok := u.(*tg.User)
		if !ok || seen[user.ID] || (allowed != nil && !allowed[user.ID]) {
			return
		}
		seen[user.ID] = true

		name := strings.TrimSpace(user.FirstName + " " + user.LastName)
		if user.Deleted {
			name = "Deleted Account"
		} else if name == "" {
			name = "Member"
		}
		if user.Bot {
			name = "🤖 " + name
		}
		out = append(out, tagMember{user.ID, name})
	}

	err = client.Run(ctx, func(ctx context.Context) error {
		status, err := client.Auth().Status(ctx)
		if err != nil {
			return err
		}
		if !status.Authorized {
			if _, err := client.Auth().Bot(ctx, os.Getenv("BOT_TOKEN")); err != nil {
				return err
			}
		}
		api := client.API()

		// Normal group
		if chatType == "group" {
			full, err := api.MessagesGetFullChat(ctx, -chatID)
			if err != nil {
				return err
			}
			for _, u := range full.Users {
				add(u, nil)
			}
			return nil
		}

		// Supergroup
		channel := &tg.InputChannel{ChannelID: -chatID - 1000000000000}
		for offset := 0; ; {
			res, err := api.ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{
				Channel: channel,
				Filter:  &tg.ChannelParticipantsRecent{},
				Offset:  offset,
				Limit:   200,
			})
			if err != nil {
				return err
			}
			page, ok := res.(*tg.ChannelsChannelParticipants)
			if !ok || len(page.Participants) == 0 {
				return nil
			}

			ids := map[int64]bool{}
			for _, p := range page.Participants {
				if x, ok := p.(interface{ GetUserID() int64 }); ok {
					ids[x.GetUserID()] = true
				}
			}
			for _, u := range page.Users {
				add(u, ids)
			}
			offset += len(page.Participants)
		}
	})

	return out, err
}

func (a *App) cmdTag(m *telegram.Message) {
	if m == nil {
		return
	}
	if m.From == nil || (m.Chat.Type != "group" && m.Chat.Type != "supergroup") {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Use /tag inside a group.", nil)
		return
	}

	if !a.isMainOwner(m.From.ID) {
		ok, err := a.tg.IsAdmin(m.Chat.ID, m.From.ID)
		if err != nil || !ok {
			_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Only group admins can use /tag.", nil)
			return
		}
	}

	chatID, chatType := m.Chat.ID, m.Chat.Type

	go func() {
		members, err := fetchMembers(chatID, chatType)
		if err != nil {
			a.log.Warn("member fetch failed", "chat_id", chatID, "err", err)
			_, _ = a.tg.SendMessage(chatID, "❌ Members load nahi ho paaye.", nil)
			return
		}

		const batchSize = 5
		for start := 0; start < len(members); start += batchSize {
			end := start + batchSize
			if end > len(members) {
				end = len(members)
			}

			var b strings.Builder
			if start == 0 {
				fmt.Fprintf(&b, "📢 <b>Tagging members · %d</b>\n\n", len(members))
			}
			for _, x := range members[start:end] {
				b.WriteString("• " + mentionUser(x.id, x.name) + "\n")
			}

			if _, err := a.tg.SendMessage(chatID, b.String(), nil); err != nil {
				a.log.Warn("tag batch failed", "chat_id", chatID, "err", err)
				return
			}
			time.Sleep(3 * time.Second)
		}
	}()
}
