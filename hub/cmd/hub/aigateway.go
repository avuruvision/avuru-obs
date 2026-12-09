package main

import (
	"log/slog"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
)

// aiGatewayAdapter builds the Bifrost adapter from the chart-injected env, or
// returns nil (feature off) when AVURUOBS_AI_GATEWAY_URL is unset. The
// credentials come from the AI-gateway Secret only the hub mounts.
func aiGatewayAdapter() aigateway.Adapter {
	url := envOr("AVURUOBS_AI_GATEWAY_URL", "")
	if url == "" {
		return nil
	}
	providers := splitCSV(envOr("AVURUOBS_AI_GATEWAY_PROVIDERS", ""))
	slog.Info("ai gateway management enabled", "url", url, "providers", providers)
	return aigateway.NewBifrost(url,
		envOr("AVURUOBS_AI_GATEWAY_ADMIN_USERNAME", ""),
		envOr("AVURUOBS_AI_GATEWAY_ADMIN_PASSWORD", ""),
		providers)
}
