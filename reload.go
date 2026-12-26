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

	token := strings.TrimSpace(os.Getenv("RAILWAY_API_TOKEN"))
	if token == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID,
			"⚠️ <b>Reset is not configured.</b>\n\nThe restart service is not connected yet. Please contact the bot administrator.", nil)
		return
	}

	_, _ = a.tg.SendMessage(m.Chat.ID,
		"♻️ <b>System reset requested.</b>\n\nChecking the service and preparing to restart…", nil)

	go func(chatID int64) {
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
			a.sendResetResult(chatID, "❌ Could not check the current service status. Please try again later.")
			return
		}
		if latest.ServiceInstance == nil || latest.ServiceInstance.LatestDeployment == nil ||
			latest.ServiceInstance.LatestDeployment.ID == "" {
			a.sendResetResult(chatID, "❌ The current service could not be found. No changes were made.")
			return
		}

		deployment := latest.ServiceInstance.LatestDeployment
		if deployment.Status != "SUCCESS" && deployment.Status != "CRASHED" {
			a.sendResetResult(chatID, fmt.Sprintf(
				"⚠️ Reset stopped: latest deployment status is <code>%s</code>. Wait until deployment is healthy, then try again.",
				htmlEscape(deployment.Status)))
			return
		}

		// Send a visible notice before the platform stops this process. The
		// final confirmation below is best-effort because the VM may shut
		// down immediately after Railway accepts the restart.
		a.sendResetResult(chatID,
			"♻️ <b>Restarting now.</b>\\n\\nThe service restart request is being sent…")

		mutation := fmt.Sprintf(`mutation {
  deploymentRestart(id: %q)
}`, deployment.ID)
		var result struct {
			DeploymentRestart bool `json:"deploymentRestart"`
		}
		if err := railwayGraphQL(ctx, token, mutation, &result); err != nil {
			a.log.Warn("restart request failed", "err", err)
			a.sendResetResult(chatID, "❌ The restart could not be completed. Please try again later.")
			return
		}
		if !result.DeploymentRestart {
			a.log.Warn("restart request was not accepted by the platform")
			a.sendResetResult(chatID, "❌ The restart request was not accepted. Please try again later.")
			return
		}
		a.log.Info("service restart accepted by the platform", "deployment_id", deployment.ID)
		a.sendResetResult(chatID,
			"✅ <b>System restart started.</b>\n\nIshita Music is restarting now. Please wait a moment.")
	}(m.Chat.ID)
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
