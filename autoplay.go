package main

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
