
// Package ytapi resolves a /play query (a song name or a link) to a watch
// URL and its metadata, using yt-dlp.
package ytapi

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/core/ytdlp"
)

type Client struct {
	dl *ytdlp.Client
	chartMu sync.Mutex
	chartAt time.Time
	chart []SearchResult
}

func New(dl *ytdlp.Client) *Client { return &Client{dl: dl} }

const japanTopSongsPlaylist = "https://www.youtube.com/playlist?list=PL4fGSI1pDJn4-UIb6RKHdxam-oAUULIGB"

// JapanChartSongs returns the Japan Top Songs playlist, cached briefly so
// autoplay doesn't make a slow playlist request after every finished track.
func (c *Client) JapanChartSongs() ([]SearchResult, error) {
	c.chartMu.Lock()
	defer c.chartMu.Unlock()
	if len(c.chart) > 0 && time.Since(c.chartAt) < 30*time.Minute {
		return append([]SearchResult(nil), c.chart...), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	entries, err := c.dl.SearchPlaylist(ctx, japanTopSongsPlaylist, 100)
	if err != nil {
		if len(c.chart) > 0 {
			return append([]SearchResult(nil), c.chart...), nil
		}
		return nil, fmt.Errorf("ytapi: Japan chart: %s", ytdlp.Strip(err))
	}
	out := make([]SearchResult, 0, len(entries))
	for _, entry := range entries {
		out = append(out, SearchResult{
			Title: entry.Title, URL: entry.URL,
			Duration: isoDuration(entry.Seconds), Thumbnail: entry.Thumbnail,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("ytapi: Japan chart is empty")
	}
	c.chart, c.chartAt = out, time.Now()
	return append([]SearchResult(nil), out...), nil
}

type SearchResult struct {
	Title     string
	URL       string
	Duration  string // ISO-8601, for example PT3M33S ("" when unknown)
	Thumbnail string
}

// ResolveCandidates returns several search results for autoplay to choose
// from, avoiding repeated selection of the currently playing track.
func (c *Client) ResolveCandidates(query string, limit int) ([]SearchResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	infos, err := c.dl.SearchMany(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("ytapi: %s", ytdlp.Strip(err))
	}
	out := make([]SearchResult, 0, len(infos))
	for _, info := range infos {
		out = append(out, SearchResult{
			Title: info.Title, URL: info.URL,
			Duration: isoDuration(info.Seconds), Thumbnail: info.Thumbnail,
		})
	}
	return out, nil
}

// Resolve looks query up and returns its metadata. A link goes through the
// same call as a name, so the player card gets a real title and length
// instead of showing the raw link with no progress bar.
func (c *Client) Resolve(query string) (*SearchResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	info, err := c.dl.Search(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("ytapi: %s", ytdlp.Strip(err))
	}
	return &SearchResult{
		Title:     info.Title,
		URL:       info.URL,
		Duration:  isoDuration(info.Seconds),
		Thumbnail: info.Thumbnail,
	}, nil
}

func isoDuration(seconds float64) string {
	s := int(seconds)
	if s <= 0 {
		return ""
	}
	h, m, sec := s/3600, (s%3600)/60, s%60
	out := "PT"
	if h > 0 {
		out += fmt.Sprintf("%dH", h)
	}
	if m > 0 || h > 0 {
		out += fmt.Sprintf("%dM", m)
	}
	return out + fmt.Sprintf("%dS", sec)
}
