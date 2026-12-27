package main

import (
	"fmt"
	"strings"

	"github.com/ishitakaul07-exe/Ishita-music/internal/queue"
	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// autoplayEnabled reports whether a chat has opted into related-track autoplay.
func (a *App) autoplayEnabled(chatID int64) bool {
	a.autoplayMu.RLock()
	defer a.autoplayMu.RUnlock()
	return a.autoplay[chatID]
}

// toggleAutoplay flips the chat-level autoplay preference.
func (a *App) toggleAutoplay(chatID int64) bool {
	a.autoplayMu.Lock()
	defer a.autoplayMu.Unlock()
	if a.autoplay == nil { a.autoplay = make(map[int64]bool) }
	if a.autoplayJapanese == nil { a.autoplayJapanese = make(map[int64]bool) }
	a.autoplay[chatID] = !a.autoplay[chatID]
	if a.autoplay[chatID] { a.autoplayJapanese[chatID] = false }
	return a.autoplay[chatID]
}

func (a *App) setAutoplayMode(chatID int64, enabled, japanese bool) {
	a.autoplayMu.Lock()
	defer a.autoplayMu.Unlock()
	if a.autoplay == nil { a.autoplay = make(map[int64]bool) }
	if a.autoplayJapanese == nil { a.autoplayJapanese = make(map[int64]bool) }
	a.autoplay[chatID] = enabled
	a.autoplayJapanese[chatID] = enabled && japanese
}

func (a *App) japaneseAutoplayEnabled(chatID int64) bool {
	a.autoplayMu.RLock()
	defer a.autoplayMu.RUnlock()
	return a.autoplay[chatID] && a.autoplayJapanese[chatID]
}

func (a *App) cmdAutoplay(m *telegram.Message) {
	chatID := m.Chat.ID
	enabled := !a.autoplayEnabled(chatID)
	a.setAutoplayMode(chatID, enabled, false)
	if enabled {
		_, _ = a.tg.SendMessage(chatID, "🔁 <b>Autoplay ON</b>\\nI’ll automatically find related songs when the current queue ends. Use /autoplay again to turn it off.", nil)
		return
	}
	_, _ = a.tg.SendMessage(chatID, "🔁 <b>Autoplay OFF</b>", nil)
}

func (a *App) cmdJAutoplay(m *telegram.Message) {
	chatID := m.Chat.ID
	enabled := !a.japaneseAutoplayEnabled(chatID)
	a.setAutoplayMode(chatID, enabled, true)
	if enabled {
		_, _ = a.tg.SendMessage(chatID, "🇯🇵 <b>Japanese autoplay ON</b>\nPopular J-pop, anime openings/endings and Japanese movie songs will play after your queue. Use /jautoplay again to turn it off.", nil)
		return
	}
	_, _ = a.tg.SendMessage(chatID, "🎵 <b>Japanese autoplay OFF</b>\nUse the player button for regular related-song autoplay.", nil)
}

func normalizeAutoplayTitle(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.NewReplacer("’", "'", "“", "", "”", "", "(", "", ")", "", "[", "", "]", "").Replace(value)
	return strings.Join(strings.Fields(value), " ")
}

func autoplayArtistHint(title string) string {
	parts := strings.Split(title, " - ")
	if len(parts) < 2 {
		return ""
	}
	artist := strings.TrimSpace(parts[len(parts)-1])
	if len(artist) < 2 {
		return ""
	}
	return strings.ToLower(artist)
}

// nextJapanChartSong selects an unplayed entry from the Japan Top Songs
// chart. It prefers another entry by the same artist when the title exposes
// one, then follows the chart ranking. It never falls back to random search.
func (a *App) nextJapanChartSong(chatID int64, finished queue.Song) (queue.Song, error) {
	chart, err := a.yt.JapanChartSongs()
	if err != nil {
		return queue.Song{}, err
	}
	a.autoplayMu.RLock()
	recent := append([]string(nil), a.autoplayRecent[chatID]...)
	a.autoplayMu.RUnlock()

	used := make(map[string]bool, len(recent)+8)
	used[finished.URL] = true
	for _, url := range recent {
		used[url] = true
	}
	for _, song := range a.queue.List(chatID) {
		used[song.URL] = true
	}

	start := 0
	currentTitle := normalizeAutoplayTitle(finished.Title)
	for i, entry := range chart {
		candidateTitle := normalizeAutoplayTitle(entry.Title)
		if candidateTitle == currentTitle || (len(currentTitle) > 8 && strings.Contains(candidateTitle, currentTitle)) {
			start = (i + 1) % len(chart)
			break
		}
	}
	ordered := make([]int, 0, len(chart))
	for offset := 0; offset < len(chart); offset++ {
		ordered = append(ordered, (start+offset)%len(chart))
	}
	artist := autoplayArtistHint(finished.Title)
	if artist != "" {
		for _, index := range ordered {
			entry := chart[index]
			if entry.URL != "" && !used[entry.URL] && strings.Contains(strings.ToLower(entry.Title), artist) {
				return queue.Song{Title: entry.Title, URL: entry.URL, Duration: entry.Duration, Thumbnail: entry.Thumbnail,
					Query: "Japan Top Songs autoplay", RequesterID: finished.RequesterID, RequesterName: finished.RequesterName}, nil
			}
		}
	}
	for _, index := range ordered {
		entry := chart[index]
		if entry.URL == "" || used[entry.URL] || normalizeAutoplayTitle(entry.Title) == currentTitle {
			continue
		}
		return queue.Song{Title: entry.Title, URL: entry.URL, Duration: entry.Duration, Thumbnail: entry.Thumbnail,
			Query: "Japan Top Songs autoplay", RequesterID: finished.RequesterID, RequesterName: finished.RequesterName}, nil
	}
	return queue.Song{}, fmt.Errorf("no unused Japan chart tracks remain")
}

// fallbackAutoplaySong recommends tracks related to what the group just heard.
// Normal autoplay deliberately avoids Japanese chart queries; Japan content is
// reserved for the explicit /jautoplay mode.
func (a *App) fallbackAutoplaySong(chatID int64, finished queue.Song) (queue.Song, error) {
	queries := make([]string, 0, 3)
	if artist := autoplayArtistHint(finished.Title); artist != "" {
		queries = append(queries, artist+" popular songs")
	}
	queries = append(queries, finished.Title+" similar songs", finished.Title+" related tracks mix")

	used := map[string]bool{finished.URL: true}
	a.autoplayMu.RLock()
	recentURLs := append([]string(nil), a.autoplayRecent[chatID]...)
	a.autoplayMu.RUnlock()
	for _, recent := range recentURLs {
		used[recent] = true
	}
	for _, queued := range a.queue.List(chatID) {
		used[queued.URL] = true
	}

	var lastErr error
	for _, query := range queries {
		// Fetch several candidates per query. A one-result search often returns
		// the current song again, which previously left autoplay with nothing
		// to enqueue even though related tracks were available.
		results, err := a.yt.ResolveCandidates(query, 7)
		if err != nil {
			lastErr = err
			continue
		}
		for _, result := range results {
			if result.URL == "" || used[result.URL] {
				continue
			}
			return queue.Song{
				Title: result.Title, URL: result.URL, Duration: result.Duration,
				Thumbnail: result.Thumbnail, Query: "Autoplay recommendation",
				RequesterID: finished.RequesterID, RequesterName: finished.RequesterName,
			}, nil
		}
	}
	if lastErr != nil {
		return queue.Song{}, lastErr
	}
	return queue.Song{}, fmt.Errorf("no unused autoplay recommendation found after checking multiple results")
}

func (a *App) nextAutoplaySong(chatID int64, finished queue.Song) (queue.Song, error) {
	if a.japaneseAutoplayEnabled(chatID) {
		return a.nextJapanChartSong(chatID, finished)
	}
	return a.fallbackAutoplaySong(chatID, finished)
}

func (a *App) startAutoplayRecommendation(chatID int64, finished queue.Song, processing *telegram.SentMessage, actor string) {
	song, err := a.nextAutoplaySong(chatID, finished)
	if err != nil {
		a.log.Warn("autoplay recommendation failed", "chat_id", chatID, "err", err)
		if processing != nil { _ = a.tg.DeleteMessage(chatID, processing.MessageID) }
		return
	}
	if position := a.queue.Push(chatID, song); position == 1 {
		a.rememberAutoplaySong(chatID, song)
		a.startPlayback(chatID, processing, song)
		return
	}
	if processing != nil { _ = a.tg.DeleteMessage(chatID, processing.MessageID) }
}

func (a *App) rememberAutoplaySong(chatID int64, song queue.Song) {
	a.autoplayMu.Lock()
	defer a.autoplayMu.Unlock()
	if a.autoplayRecent == nil {
		a.autoplayRecent = make(map[int64][]string)
	}
	history := append(a.autoplayRecent[chatID], song.URL)
	if len(history) > 20 {
		history = history[len(history)-20:]
	}
	a.autoplayRecent[chatID] = history
}
