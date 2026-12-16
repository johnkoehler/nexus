package platform

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"
)

// Config holds everything main.go needs to wire up connectors and workflows.
// It is loaded once and passed down explicitly rather than read from env
// deep inside the call stack.
type Config struct {
	MockCRMBaseURL  string
	MockCRMAPIToken string

	// Salesforce is optional. With no base URL, Nexus uses an offline
	// in-memory fixture target so everything still runs.
	SalesforceBaseURL     string
	SalesforceAccessToken string

	PollInterval time.Duration
	// AutoPoll runs the background poll loop. Disable with NEXUS_AUTO_POLL=false
	// to trigger syncs only via the UI (Poll Now).
	AutoPoll bool

	// WebAddr is where the UI and the /webhooks/mockcrm receiver listen.
	WebAddr string
	// DBPath is the SQLite file holding cursors, ledger and run history.
	DBPath string
}

const (
	defaultPollInterval = 15 * time.Second
	defaultWebAddr      = ":8081" // Mock CRM owns :8080
	defaultDBPath       = "nexus.db"
	defaultMockCRMURL   = "http://localhost:8080"
)

// LoadConfig reads configuration from environment variables. It fails fast
// with a clear error if a required value is missing.
func LoadConfig() (Config, error) {
	cfg := Config{
		MockCRMBaseURL:        envOr("MOCKCRM_BASE_URL", defaultMockCRMURL),
		MockCRMAPIToken:       os.Getenv("MOCKCRM_API_TOKEN"),
		SalesforceBaseURL:     os.Getenv("NEXUS_SALESFORCE_BASE_URL"),
		SalesforceAccessToken: os.Getenv("NEXUS_SALESFORCE_ACCESS_TOKEN"),
		PollInterval:          defaultPollInterval,
		AutoPoll:              true,
		WebAddr:               envOr("NEXUS_WEB_ADDR", defaultWebAddr),
		DBPath:                envOr("NEXUS_DB_PATH", defaultDBPath),
	}

	if raw := os.Getenv("POLL_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("parse POLL_INTERVAL: %w", err)
		}
		if d <= 0 {
			return Config{}, fmt.Errorf("POLL_INTERVAL must be positive, got %s", raw)
		}
		cfg.PollInterval = d
	}

	if raw := os.Getenv("NEXUS_AUTO_POLL"); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("parse NEXUS_AUTO_POLL: %w", err)
		}
		cfg.AutoPoll = b
	}

	if cfg.MockCRMAPIToken == "" {
		return Config{}, fmt.Errorf("MOCKCRM_API_TOKEN is required (Mock CRM prints it at startup, or set API_TOKEN there)")
	}
	if (cfg.SalesforceBaseURL == "") != (cfg.SalesforceAccessToken == "") {
		return Config{}, fmt.Errorf("NEXUS_SALESFORCE_BASE_URL and NEXUS_SALESFORCE_ACCESS_TOKEN must be set together")
	}

	if cfg.SalesforceBaseURL != "" {
		u, err := url.Parse(cfg.SalesforceBaseURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return Config{}, fmt.Errorf("NEXUS_SALESFORCE_BASE_URL must be a full URL like https://yourorg.my.salesforce.com, got %q", cfg.SalesforceBaseURL)
		}
	}

	return cfg, nil
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
