package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

const railwayGraphQLEndpoint = "https://backboard.railway.com/graphql/v2"

const (
	defaultRailwayProjectID     = "953c2503-2696-48d9-9b5f-21d97e11a1e5"
	defaultRailwayEnvironmentID = "3282b094-2f11-456a-a529-20acac1660dc"
	defaultRailwayServiceID     = "467eea03-04de-4a1b-b05c-73c5242de0d1"
)

type railwayGraphQLResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

type railwayLatestDeployment struct {
	ServiceInstance *struct {
		LatestDeployment *struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"latestDeployment"`
	} `json:"serviceInstance"`
}

// cmdReset restarts the currently deployed Ishita Music service on Railway.
// The Railway token is read only from the service's private environment.
func (a *App) cmdReset(m *telegram.Message) {
	if m == nil || !a.requireOwnerPermission(m, "maintenance") {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID,
			"⚠️ <b>Restart confirmation is unavailable.</b>\n\nThe persistent database is not connected, so I can't safely confirm the restart after startup.", nil)
		return
	}

	token := strings.TrimSpace(os.Getenv("RAILWAY_API_TOKEN"))
	if token == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID,
			"⚠️ <b>Restart is not configured.</b>\n\nThe Railway connection is missing. Please contact the bot administrator.", nil)
		return
	}

	notice, err := a.tg.SendMessage(m.Chat.ID,
		"♻️ <b>Restart requested.</b>\n\nChecking the service. I'll confirm here after the bot comes back online…", nil)
	if err != nil || notice == nil || notice.MessageID == 0 {
		a.log.Warn("could not send restart progress message", "err", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	err = a.db.SaveRestartNotice(ctx, m.Chat.ID, notice.MessageID)
	cancel()
	if err != nil {
		a.log.Error("could not persist restart confirmation", "err", err)
		_ = a.tg.EditMessageText(m.Chat.ID, notice.MessageID,
			"❌ <b>Restart cancelled.</b> I couldn't save the confirmation, so no restart was requested.", nil)
		return
	}

	go func(chatID int64, messageID int) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		environmentID := envOrDefault("RAILWAY_ENVIRONMENT_ID", defaultRailwayEnvironmentID)
		serviceID := envOrDefault("RAILWAY_SERVICE_ID", defaultRailwayServiceID)
		query := fmt.Sprintf(`query {
  serviceInstance(serviceId: %q, environmentId: %q) {
    latestDeployment { id status }
  }
}`, serviceID, environmentID)

		var latest railwayLatestDeployment
		if err := railwayGraphQL(ctx, token, query, &latest); err != nil {
			a.log.Warn("restart status check failed", "err", err)
			a.failRestartNotice(chatID, messageID, "❌ <b>Restart cancelled.</b> I couldn't check the current service status.")
			return
		}
		if latest.ServiceInstance == nil || latest.ServiceInstance.LatestDeployment == nil ||
			latest.ServiceInstance.LatestDeployment.ID == "" {
			a.failRestartNotice(chatID, messageID, "❌ <b>Restart cancelled.</b> The current service could not be found.")
			return
		}

		deployment := latest.ServiceInstance.LatestDeployment
		if deployment.Status != "SUCCESS" && deployment.Status != "CRASHED" {
			a.failRestartNotice(chatID, messageID, fmt.Sprintf(
				"⚠️ <b>Restart cancelled.</b> Latest deployment status is <code>%s</code>. Wait until it is healthy and try again.",
				htmlEscape(deployment.Status)))
			return
		}

		mutation := fmt.Sprintf(`mutation {
  deploymentRestart(id: %q)
}`, deployment.ID)
		var result struct {
			DeploymentRestart bool `json:"deploymentRestart"`
		}
		if err := railwayGraphQL(ctx, token, mutation, &result); err != nil {
			a.log.Warn("restart request failed", "err", err)
			a.failRestartNotice(chatID, messageID, "❌ <b>Restart failed.</b> Railway did not accept the request.")
			return
		}
		if !result.DeploymentRestart {
			a.failRestartNotice(chatID, messageID, "❌ <b>Restart failed.</b> Railway did not accept the request.")
			return
		}
		a.log.Info("service restart accepted by Railway", "deployment_id", deployment.ID)
		// Do not announce completion here: Railway is about to stop this
		// process. The next process edits this same message after boot.
	}(m.Chat.ID, notice.MessageID)
}

func (a *App) failRestartNotice(chatID int64, messageID int, message string) {
	if err := a.tg.EditMessageText(chatID, messageID, message, nil); err != nil {
		a.log.Warn("could not update failed restart notice", "chat_id", chatID, "message_id", messageID, "err", err)
	}
	if a.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := a.db.ClearRestartNotice(ctx); err != nil {
			a.log.Warn("could not clear failed restart notice", "err", err)
		}
	}
}

func (a *App) sendResetResult(chatID int64, message string) {
	_, _ = a.tg.SendMessage(chatID, message, nil)
}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func railwayGraphQL(ctx context.Context, token, query string, output any) error {
	body, err := json.Marshal(map[string]string{"query": query})
	if err != nil {
		return fmt.Errorf("could not prepare Railway request")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, railwayGraphQLEndpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("could not create Railway request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach Railway API")
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("could not read Railway response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Railway API returned HTTP %d", resp.StatusCode)
	}

	var decoded railwayGraphQLResponse
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return fmt.Errorf("Railway returned an unreadable response")
	}
	if len(decoded.Errors) > 0 {
		return fmt.Errorf("Railway API: %s", decoded.Errors[0].Message)
	}
	if len(decoded.Data) == 0 || string(decoded.Data) == "null" {
		return fmt.Errorf("Railway returned no data")
	}
	if err := json.Unmarshal(decoded.Data, output); err != nil {
		return fmt.Errorf("Railway returned unexpected data")
	}
	return nil
}

 
// deliverRestartNotice runs in the newly started process. It edits the
// progress message created by /restart, so the owner gets confirmation only
// after Railway has actually brought the bot process back up.
func (a *App) deliverRestartNotice() {
	if a.db == nil {
		return
	}
	time.Sleep(3 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	notice, err := a.db.GetRestartNotice(ctx)
	cancel()
	if err != nil {
		a.log.Warn("could not load pending restart confirmation", "err", err)
		return
	}
	if notice == nil {
		return
	}

	// Expire stale notices so an unrelated future boot cannot claim that an
	// old restart request has just completed.
	if notice.CreatedAt == 0 || time.Since(time.Unix(notice.CreatedAt, 0)) > 10*time.Minute {
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		_ = a.db.ClearRestartNotice(ctx)
		cancel()
		return
	}

	err = a.tg.EditMessageText(notice.ChatID, notice.MessageID,
		"✅ <b>Restart completed successfully.</b>\n\nIshita Music is back online and ready to use.", nil)
	if err != nil {
		a.log.Warn("could not edit restart confirmation message; sending a new reply", "err", err)
		_, err = a.tg.SendReplyMessage(notice.ChatID, notice.MessageID,
			"✅ <b>Restart completed successfully.</b> Ishita Music is back online.")
	}
	if err != nil {
		a.log.Warn("could not deliver restart completion message", "err", err)
		return
	}

	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	if err := a.db.ClearRestartNotice(ctx); err != nil {
		a.log.Warn("could not clear completed restart confirmation", "err", err)
	}
	cancel()
}
