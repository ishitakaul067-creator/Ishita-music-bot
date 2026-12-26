package main

import (
	"strings"
	"fmt"

	"github.com/ishitakaul07-exe/Ishita-music/internal/queue"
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
	if a.autoplay == nil {
		a.autoplay = make(map[int64]bool)
	}
	a.autoplay[chatID] = !a.autoplay[chatID]
	return a.autoplay[chatID]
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

// fallbackAutoplaySong keeps autoplay alive if the chart playlist is temporarily unavailable.
func (a *App) fallbackAutoplaySong(chatID int64, finished queue.Song) (queue.Song, error) {
	queries := make([]string, 0, 3)
	if artist := autoplayArtistHint(finished.Title); artist != "" {
		queries = append(queries, artist+" popular songs")
	}
	queries = append(queries, finished.Title+" similar songs", "Japan trending songs J-pop")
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
		result, err := a.yt.Resolve(query)
		if err != nil {
			lastErr = err
			continue
		}
		if result.URL == "" || used[result.URL] {
			continue
		}
		return queue.Song{Title: result.Title, URL: result.URL, Duration: result.Duration, Thumbnail: result.Thumbnail,
			Query: "Autoplay recommendation", RequesterID: finished.RequesterID, RequesterName: finished.RequesterName}, nil
	}
	if lastErr != nil {
		return queue.Song{}, lastErr
	}
	return queue.Song{}, fmt.Errorf("no new autoplay recommendation found")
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
