package main

import (
	"fmt"
	"math/rand"
	"strings"
	"sync"

	"github.com/ishitakaul07-exe/Ishita-music/internal/queue"
	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
	"github.com/ishitakaul07-exe/Ishita-music/internal/ytapi"
)

func (a *App) hitMusicOn(chatID int64) bool {
	a.autoplayMu.RLock()
	defer a.autoplayMu.RUnlock()
	return a.hitMusicEnabled[chatID]
}

func (a *App) setHitMusicMode(chatID int64, enabled bool) {
	a.autoplayMu.Lock()
	defer a.autoplayMu.Unlock()
	if a.hitMusicEnabled == nil {
		a.hitMusicEnabled = make(map[int64]bool)
	}
	a.hitMusicEnabled[chatID] = enabled
}

func (a *App) cmdHitMusic(m *telegram.Message, args string) {
	if m == nil || (m.Chat.Type != "group" && m.Chat.Type != "supergroup") {
		if m != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "🎧 /famplay works inside a group's voice chat.", nil)
		}
		return
	}
	if m.From == nil {
		return
	}
	if !a.isMainOwner(m.From.ID) {
		ok, err := a.tg.IsAdmin(m.Chat.ID, m.From.ID)
		if err != nil {
			_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ I couldn't verify your admin status. Please try again.", nil)
			return
		}
		if !ok {
			_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Only group admins can use /famplay.", nil)
			return
		}
	}
	if strings.EqualFold(strings.TrimSpace(args), "off") {
		a.setHitMusicMode(m.Chat.ID, false)
		_, _ = a.tg.SendMessage(m.Chat.ID, "⏹ <b>Hit Music mode OFF.</b> The current song can finish; no new hit will start.", nil)
		return
	}
	if strings.TrimSpace(args) != "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: <code>/famplay</code> or <code>/famplay off</code>", nil)
		return
	}
	if a.hitMusicOn(m.Chat.ID) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🎶 <b>Hit Music is already ON.</b> Use <code>/famplay off</code> to stop the radio mode.", nil)
		return
	}
	a.setHitMusicMode(m.Chat.ID, true)
	_, _ = a.tg.SendMessage(m.Chat.ID, "🔥 <b>Viral + Trending Mix ON</b>\nFinding fresh Hindi and English hits…", nil)
	a.startHitMusicTrack(m.Chat.ID, m.From.ID, m.From.FirstName)
}

// Searches current viral/reels-style and new-release queries concurrently,
// then alternates Hindi and English while avoiding recently played URLs.
func (a *App) startHitMusicTrack(chatID, requesterID int64, requesterName string) {
	if !a.hitMusicOn(chatID) {
		return
	}
	processing, _ := a.tg.SendMessage(chatID, "🔥 Checking viral and trending hits…", nil)
	go func() {
		queries := []struct {
			english bool
			query string
		}{
			{false, "latest viral Instagram reels Hindi songs India trending"},
			{true, "viral Instagram reels English songs trending this week"},
			{false, "new Bollywood songs 2026 latest hits trending"},
			{true, "new English pop songs 2026 viral trending hits"},
			{false, "Hindi viral reels audio popular songs"},
			{true, "global viral short video reels songs popular"},
		}
		type resultSet struct {
			english bool
			songs []ytapi.SearchResult
			err error
		}
		results := make(chan resultSet, len(queries))
		var wg sync.WaitGroup
		for _, item := range queries {
			item := item
			wg.Add(1)
			go func() {
				defer wg.Done()
				found, err := a.yt.ResolveCandidates(item.query, 8)
				results <- resultSet{english: item.english, songs: found, err: err}
			}()
		}
		wg.Wait()
		close(results)

		var hindi, english []queue.Song
		a.autoplayMu.RLock()
		used := make(map[string]bool)
		for _, u := range a.hitMusicRecent[chatID] {
			used[u] = true
		}
		wantEnglish := a.hitMusicNextEnglish[chatID]
		a.autoplayMu.RUnlock()
		for set := range results {
			if set.err != nil {
				a.log.Warn("famplay search failed", "chat_id", chatID, "english", set.english, "err", set.err)
				continue
			}
			for _, found := range set.songs {
				if found.URL == "" || used[found.URL] {
					continue
				}
				song := queue.Song{
					Title: found.Title, URL: found.URL, Duration: found.Duration,
					Thumbnail: found.Thumbnail, Query: "Hindi + English Hit Music",
					RequesterID: requesterID, RequesterName: requesterName,
				}
				if set.english {
					english = append(english, song)
				} else {
					hindi = append(hindi, song)
				}
			}
		}
		pool := hindi
		if wantEnglish {
			pool = english
		}
		if len(pool) == 0 {
			if wantEnglish {
				pool = hindi
			} else {
				pool = english
			}
		}
		if len(pool) == 0 {
			if processing != nil {
				a.replaceMessage(chatID, processing, "⚠️ Couldn't find a playable hit right now. Try <code>/famplay</code> again in a moment.", nil)
			}
			return
		}
		song := pool[rand.Intn(len(pool))]
		if !a.hitMusicOn(chatID) {
			if processing != nil {
				_ = a.tg.DeleteMessage(chatID, processing.MessageID)
			}
			return
		}
		a.autoplayMu.Lock()
		a.hitMusicNextEnglish[chatID] = !wantEnglish
		history := append(a.hitMusicRecent[chatID], song.URL)
		if len(history) > 30 {
			history = history[len(history)-30:]
		}
		a.hitMusicRecent[chatID] = history
		a.autoplayMu.Unlock()

		position := a.queue.Push(chatID, song)
		if position == 1 {
			a.startPlayback(chatID, processing, song)
			return
		}
		if processing != nil {
			a.replaceMessage(chatID, processing, fmt.Sprintf("🎵 <b>Added to queue:</b> %s", htmlEscape(song.Title)), nil)
		}
	}()
}
