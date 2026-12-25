package main

import (
	"testing"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

func TestAdultContentTextFilter(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"explicit term", "please stop sharing nudes", true},
		{"adult phrase", "adult content here", true},
		{"age marker", "18+ link", true},
		{"ordinary music chat", "play some music tonight", false},
		{"ordinary word", "the group needs new rules", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isAdultContent(tc.text, nil); got != tc.want {
				t.Fatalf("isAdultContent(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestAdultLinkFilter(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"known adult domain", "https://pornhub.com/example", true},
		{"adult subdomain", "https://m.xvideos.com/path", true},
		{"ordinary domain", "https://youtube.com/watch?v=abc", false},
		{"hidden link entity", "tap here", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entities := []telegram.MessageEntity(nil)
			if tc.name == "hidden link entity" {
				entities = []telegram.MessageEntity{{Type: "text_link", URL: "https://xnxx.com/path"}}
			}
			if got := isAdultContent(tc.text, entities); got != tc.want {
				t.Fatalf("isAdultContent(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}
