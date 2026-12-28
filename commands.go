package main

import "github.com/ishitakaul07-exe/Ishita-music/internal/telegram"

// botCommands is the "/" menu Telegram shows when someone types a slash.
//
// It was four entries — play, end, ping, help — set by hand in BotFather
// long before this rewrite, so most of what the bot actually does was
// invisible to anyone discovering it that way. This publishes the real
// list on every start, which keeps the menu honest as commands change
// instead of drifting again.
//
// Admin-only commands are deliberately left out: they'd show for everyone
// while working for almost nobody, which reads as broken. Group members
// who need them already know them, and /help documents them in full.
var botCommands = []telegram.BotCommand{
	{Command: "play", Description: "Play a song — /play <name or link>"},
	{Command: "skip", Description: "Skip to the next song in the queue"},
	{Command: "pause", Description: "Pause the current song"},
	{Command: "resume", Description: "Resume a paused song"},
	{Command: "stop", Description: "Stop playback and clear the queue"},
	{Command: "queue", Description: "Show what's playing and what's next"},
	{Command: "tagall", Description: "Mention members observed in this group — admins only"},
	{Command: "playlist", Description: "Your saved songs"},
	{Command: "autoplay", Description: "Automatically play related songs when the queue ends"},
	{Command: "jautoplay", Description: "Japanese anime, movie and popular songs autoplay"},
	{Command: "famplay", Description: "Play a global viral mix — group admins only"},
	{Command: "ping", Description: "Check the bot is alive and how fast"},
	{Command: "font", Description: "Style replied text — /font 1 to /font 20"},
	{Command: "fonts", Description: "See all 20 font styles with examples"},
	{Command: "id", Description: "Show your Telegram ID"},
	{Command: "info", Description: "Show detailed Telegram user information"},
	{Command: "report", Description: "Report this group message"},
	{Command: "clone", Description: "Make your own copy of this bot"},
	{Command: "help", Description: "All commands, by category"},
	{Command: "setwelcome", Description: "Configure this group’s welcome message"},
	{Command: "removewelcome", Description: "Remove this group’s welcome message"},
	{Command: "start", Description: "Show the home screen"},
}

// publishCommands pushes the menu for both the default scope and group
// chats. Group chats need their own call: a scope set there once (even to
// an empty list, which is what this bot had) shadows the default, so
// updating only the default would leave groups — where the bot is actually
// used — with nothing.
func (a *App) publishCommands() {
	if err := a.tg.SetMyCommands(botCommands, ""); err != nil {
		a.log.Warn("couldn't publish the default command menu", "err", err)
	}
	if err := a.tg.SetMyCommands(botCommands, "all_group_chats"); err != nil {
		a.log.Warn("couldn't publish the group command menu", "err", err)
	}
}
