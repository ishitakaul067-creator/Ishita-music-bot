package main

import (
	"fmt"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

// cmdReload refreshes runtime-managed Telegram settings without killing the
// process. A full process restart is left to the hosting platform so queue
// persistence and graceful shutdown remain under the existing SIGTERM path.
func (a *App) cmdReload(m *telegram.Message) {
	if m == nil || !a.requireOwnerPermission(m, "maintenance") {
		return
	}

	a.publishCommands()
	refreshed := false
	if a.db != nil && a.premium != nil {
		a.premium.refresh(a.db)
		refreshed = true
	}

	webhookStatus := "not changed (polling mode)"
	if a.webhookURL != "" {
		if err := a.tg.SetWebhook(a.webhookURL); err != nil {
			webhookStatus = "failed: " + err.Error()
		} else {
			webhookStatus = "registered"
		}
	}

	premiumStatus := "unavailable (MongoDB is not connected)"
	if refreshed {
		premiumStatus = "refreshed"
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, fmt.Sprintf(
		"🔄 <b>Ishita Music reloaded</b>\n\n✨ Command menu: refreshed\n💎 Premium cache: %s\n🌐 Webhook: %s\n\n<i>This refreshes runtime settings; it does not restart the Railway process.</i>",
		premiumStatus, htmlEscape(webhookStatus),
	), nil)
}
