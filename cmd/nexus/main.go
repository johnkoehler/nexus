// Command nexus wires config, stores, connectors, and mappers together and
// runs the contact sync workflow on a poll loop plus a web UI until
// interrupted.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	"nexus/internal/connectors/sapling"
	"nexus/internal/idempotency"
	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/web"
	"nexus/internal/workflows"
)

func main() {
	logger := platform.NewLogger(slog.LevelInfo)

	if err := platform.LoadDotEnv(".env"); err != nil {
		logger.Error("failed to load .env", "error", err)
		os.Exit(1)
	}

	cfg, err := platform.LoadConfig()
	if err != nil {
		logger.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := platform.OpenDB(cfg.DBPath)
	if err != nil {
		logger.Error("failed to open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	clock := platform.RealClock{}
	cursors := platform.NewSQLiteCursorStore(db, clock)
	ledger := idempotency.NewSQLiteLedger(db, clock)
	runsStore := runs.NewSQLiteStore(db, clock)

	crmClient := mockcrm.NewClient(cfg.MockCRMBaseURL, cfg.MockCRMAPIToken, &http.Client{Timeout: 15 * time.Second})

	// Salesforce is optional: without a sandbox, writes go to an offline
	// in-memory fixture so the whole pipeline still runs.
	var sink interface {
		workflows.ContactSink
		workflows.LeadSink
		workflows.DealSink
	}
	sfTarget := "offline fixture (no sandbox configured)"
	if cfg.SalesforceBaseURL != "" {
		sink = salesforce.NewClient(cfg.SalesforceBaseURL, cfg.SalesforceAccessToken, &http.Client{Timeout: 15 * time.Second})
		sfTarget = cfg.SalesforceBaseURL
	} else {
		sink = salesforce.NewFixtureSink()
		logger.Warn("salesforce not configured; using offline in-memory fixture target")
	}

	// The SAPling is optional the same way.
	var erpSink workflows.CustomerSink
	erpTarget := "offline fixture (no ERP configured)"
	if cfg.SAPlingBaseURL != "" {
		erpSink = sapling.NewClient(cfg.SAPlingBaseURL, cfg.SAPlingAPIKey, &http.Client{Timeout: 15 * time.Second})
		erpTarget = cfg.SAPlingBaseURL
	} else {
		erpSink = sapling.NewFixtureSink()
		logger.Warn("sapling not configured; using offline in-memory fixture target")
	}

	deps := workflows.Deps{
		Cursors: cursors,
		Ledger:  ledger,
		Logger:  logger,
		Runs:    runsStore,
		Retry:   platform.RetryPolicy{MaxAttempts: 3, BaseDelay: 500 * time.Millisecond, MaxDelay: 5 * time.Second},
	}
	contacts := &workflows.SalesforceContactsWorkflow{Deps: deps, Source: crmClient, Sink: sink}
	erpContacts := &workflows.ERPContactsWorkflow{Deps: deps, Source: crmClient, Sink: erpSink}
	fanoutContacts := &workflows.FanoutContactsWorkflow{Deps: deps, Source: crmClient, Salesforce: sink, ERP: erpSink}
	leads := &workflows.SyncLeadsWorkflow{Deps: deps, Source: crmClient, Sink: sink}
	deals := &workflows.SyncDealsWorkflow{Deps: deps, Source: crmClient, Sink: sink, Contacts: contacts}

	// Contacts run first each cycle; deals also ensure their own contact, so
	// order is a courtesy rather than a correctness requirement.
	all := []workflows.Workflow{contacts, erpContacts, fanoutContacts, leads, deals}

	autoPoll := platform.NewSQLiteAutoPollStore(db, cfg.AutoPoll)

	webServer := web.NewServer(logger, all, cursors, autoPoll, runsStore, platform.NewDBResetter(db), crmClient, cfg.MockCRMBaseURL, sfTarget, erpTarget)
	httpServer := &http.Server{Addr: cfg.WebAddr, Handler: webServer.Handler()}

	var wg sync.WaitGroup
	wg.Add(1)

	go func() {
		defer wg.Done()
		logger.Info("starting web ui", "addr", cfg.WebAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("web ui server failed", "error", err)
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		logger.Info("starting poll scheduler (per-workflow auto-poll toggles in the UI)", "poll_interval", cfg.PollInterval, "default_on", cfg.AutoPoll)
		workflows.RunOnInterval(ctx, cfg.PollInterval, logger, "sync", workflows.AutoPoller{Workflows: all, Enabled: autoPoll.Enabled, Logger: logger})
	}()

	<-ctx.Done()
	logger.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("web ui shutdown failed", "error", err)
	}

	wg.Wait()
	logger.Info("nexus shut down")
}
