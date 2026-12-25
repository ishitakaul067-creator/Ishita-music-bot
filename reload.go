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
			"⚠️ <b>Railway reset is not configured.</b>\n\nAdd <code>RAILWAY_API_TOKEN</code> to the Ishita-music-bot Railway Variables, then redeploy.", nil)
		return
	}

	_, _ = a.tg.SendMessage(m.Chat.ID,
		"♻️ <b>Railway reset requested.</b>\n\nChecking the latest deployment and preparing a container restart…", nil)

	go func(chatID int64) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		projectID := envOrDefault("RAILWAY_PROJECT_ID", defaultRailwayProjectID)
		environmentID := envOrDefault("RAILWAY_ENVIRONMENT_ID", defaultRailwayEnvironmentID)
		serviceID := envOrDefault("RAILWAY_SERVICE_ID", defaultRailwayServiceID)

		query := fmt.Sprintf(`query {
  serviceInstance(serviceId: %q, environmentId: %q) {
    latestDeployment { id status }
  }
}`, serviceID, environmentID)

		var latest railwayLatestDeployment
		if err := railwayGraphQL(ctx, token, query, &latest); err != nil {
			a.sendResetResult(chatID, "❌ Railway status check failed: "+err.Error())
			return
		}
		if latest.ServiceInstance == nil || latest.ServiceInstance.LatestDeployment == nil ||
			latest.ServiceInstance.LatestDeployment.ID == "" {
			a.sendResetResult(chatID, "❌ Railway did not return a current deployment for this service.")
			return
		}

		deployment := latest.ServiceInstance.LatestDeployment
		if deployment.Status != "SUCCESS" && deployment.Status != "CRASHED" {
			a.sendResetResult(chatID, fmt.Sprintf(
				"⚠️ Reset stopped: latest deployment status is <code>%s</code>. Wait until deployment is healthy, then try again.",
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
			a.sendResetResult(chatID, "❌ Railway restart failed: "+err.Error())
			return
		}
		if !result.DeploymentRestart {
			a.sendResetResult(chatID, "❌ Railway did not accept the restart request.")
			return
		}
		a.sendResetResult(chatID,
			"✅ <b>Railway restart triggered.</b>\n\nThe existing deployment is restarting; no rebuild was started.")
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
