package aiattribution

import (
	"errors"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configopaque"
)

// Config is the aiattribution processor configuration.
type Config struct {
	// HubResolveURL is the hub's internal resolve endpoint
	// (e.g. http://hub:8080/internal/v1/ai/gateway-keys/resolve).
	HubResolveURL string `mapstructure:"hub_resolve_url"`
	// InternalToken authenticates the gateway→hub call — the SAME token the
	// ingest-key authenticator uses (AVURUOBS_INGEST_INTERNAL_TOKEN).
	InternalToken configopaque.String `mapstructure:"internal_token"`
	// KeyAttribute is the span attribute carrying the gateway-validated key id
	// (Bifrost: bifrost.virtual_key.id).
	KeyAttribute string `mapstructure:"key_attribute"`
	// CacheTTL bounds how long a positive OR negative verdict is trusted before
	// re-resolving (default 30s).
	CacheTTL time.Duration `mapstructure:"cache_ttl"`
	// StaleGrace lets a cached verdict keep serving through a hub outage past
	// CacheTTL, up to this age (default 5m) — a hub blip never drops telemetry.
	StaleGrace time.Duration `mapstructure:"stale_grace"`
	// Timeout bounds each hub call (default 5s).
	Timeout time.Duration `mapstructure:"timeout"`
}

func createDefaultConfig() component.Config {
	return &Config{
		KeyAttribute: "bifrost.virtual_key.id",
		CacheTTL:     30 * time.Second,
		StaleGrace:   5 * time.Minute,
		Timeout:      5 * time.Second,
	}
}

// Validate refuses a processor that could never resolve anything.
func (c *Config) Validate() error {
	if c.HubResolveURL == "" {
		return errors.New("hub_resolve_url is required")
	}
	if c.KeyAttribute == "" {
		return errors.New("key_attribute must not be empty")
	}
	if c.CacheTTL <= 0 {
		return errors.New("cache_ttl must be positive")
	}
	if c.StaleGrace < c.CacheTTL {
		return errors.New("stale_grace must be at least cache_ttl")
	}
	return nil
}
