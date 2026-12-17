// Command nexus wires config, stores, connectors, and mappers together and
// runs the contact sync workflow on a poll loop plus a web UI until
// interrupted.
package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"nexus/internal/composer"
	"nexus/internal/composer/blocks"
	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	"nexus/internal/connectors/sapling"
	"nexus/internal/idempotency"
	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/web"
	"nexus/internal/workflows"
	"nexus/internal/xref"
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
		workflows.SalesforceContactSource
		workflows.AccountSink
		workflows.AccountSource
	}
	sfTarget := "offline fixture (no sandbox configured)"
	if cfg.SalesforceBaseURL != "" {
		sink = salesforce.NewClient(cfg.SalesforceBaseURL, cfg.SalesforceAccessToken, &http.Client{Timeout: 15 * time.Second})
		sfTarget = cfg.SalesforceBaseURL
	} else {
		fixture := salesforce.NewFixtureSink()
		seedFixtureContacts(fixture)
		sink = fixture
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
		XRef:    xref.NewSQLiteStore(db),
		Retry:   platform.RetryPolicy{MaxAttempts: 3, BaseDelay: 500 * time.Millisecond, MaxDelay: 5 * time.Second},
	}
	// Organisations sync both ways; contact workflows ensure a contact's
	// organisation exists in the target first.
	sfOrgs := &workflows.SalesforceOrganisationsWorkflow{Deps: deps, Source: crmClient, Sink: sink}
	crmOrgs := &workflows.MockCRMOrganisationsWorkflow{Deps: deps, Source: sink, Sink: crmClient}
	contacts := &workflows.SalesforceContactsWorkflow{Deps: deps, Source: crmClient, Sink: sink, Accounts: sfOrgs}
	erpContacts := &workflows.ERPContactsWorkflow{Deps: deps, Source: crmClient, Sink: erpSink}
	fanoutContacts := &workflows.FanoutContactsWorkflow{Deps: deps, Source: crmClient, Salesforce: sink, ERP: erpSink, Accounts: sfOrgs}
	mockcrmContacts := &workflows.MockCRMContactsWorkflow{Deps: deps, Source: sink, Sink: crmClient, Orgs: crmOrgs}
	leads := &workflows.SyncLeadsWorkflow{Deps: deps, Source: crmClient, Sink: sink}
	deals := &workflows.SyncDealsWorkflow{Deps: deps, Source: crmClient, Sink: sink, Contacts: contacts}

	// Contacts run first each cycle; deals also ensure their own contact, so
	// order is a courtesy rather than a correctness requirement.
	all := []workflows.Workflow{sfOrgs, crmOrgs, contacts, erpContacts, fanoutContacts, mockcrmContacts, leads, deals}

	autoPoll := platform.NewSQLiteAutoPollStore(db, cfg.AutoPoll)

	// Composed workflows (experiment): flows built on the canvas, stored in
	// nexus.db and compiled from registered blocks. New flows start with
	// auto-poll off because they lack echo suppression.
	composed, err := newComposedSet(ctx, logger, db, blocks.Clients{
		MockCRMRead: crmClient, MockCRMWrite: crmClient,
		SalesforceRead: sink, SalesforceWrite: sink,
		SAPling: erpSink, XRef: deps.XRef,
	}, autoPoll, deps, all)
	if err != nil {
		logger.Error("failed to load composed workflows", "error", err)
		os.Exit(1)
	}

	offline := func(context.Context) error { return nil }
	sfPing, erpPing := offline, offline
	if sfClient, ok := sink.(*salesforce.Client); ok {
		sfPing = sfClient.Ping
	}
	if erpClient, ok := erpSink.(*sapling.Client); ok {
		erpPing = erpClient.Ping
	}
	checks := []web.Check{
		{Name: "Mock CRM", Role: "source", Target: cfg.MockCRMBaseURL, Ping: crmClient.Ping},
		{Name: "Salesforce", Role: "target", Target: sfTarget, Ping: sfPing},
		{Name: "SAPling", Role: "target", Target: erpTarget, Ping: erpPing},
	}
	webServer := web.NewServer(logger, all, cursors, autoPoll, runsStore, platform.NewDBResetter(db), checks).WithComposer(composed)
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
		workflows.RunOnInterval(ctx, cfg.PollInterval, logger, "sync", workflows.AutoPoller{Workflows: all, Extra: composed.Workflows, Enabled: autoPoll.Enabled, Logger: logger})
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

// seedFixtureContacts puts two accounts and three contacts in the offline Salesforce fixture as
// if users had created them there, so mockcrm/sync_contacts has something to
// pull without a sandbox. Hermione shares an email with a seeded Mock CRM
// contact (linked, not duplicated); Minerva's Account, Hogwarts, matches a
// seeded Mock CRM organisation by name (linked); Griphook and his Account,
// Gringotts Bank, are new.
func seedFixtureContacts(f *salesforce.FixtureSink) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	f.AddAccount(salesforce.RawAccount{ID: "001FIXTURE01", Name: "Hogwarts", Website: "https://hogwarts.edu", Industry: "Education", SystemModstamp: now.Add(-72 * time.Hour)})
	f.AddAccount(salesforce.RawAccount{ID: "001FIXTURE02", Name: "Gringotts Bank", Website: "https://gringotts.test", Industry: "Banking", SystemModstamp: now.Add(-60 * time.Hour)})
	f.AddContact(salesforce.RawContact{ID: "003FIXTURE01", FirstName: "Hermione", LastName: "Granger", Email: "hermione@ministryofmagic.org", Phone: "555-0199", SystemModstamp: now.Add(-48 * time.Hour)})
	f.AddContact(salesforce.RawContact{ID: "003FIXTURE02", FirstName: "Minerva", LastName: "McGonagall", Email: "minerva@hogwarts.edu", Phone: "555-0142", AccountID: "001FIXTURE01", AccountName: "Hogwarts", SystemModstamp: now.Add(-24 * time.Hour)})
	f.AddContact(salesforce.RawContact{ID: "003FIXTURE03", FirstName: "Griphook", LastName: "Goblin", Email: "griphook@gringotts.test", AccountID: "001FIXTURE02", AccountName: "Gringotts Bank", SystemModstamp: now.Add(-12 * time.Hour)})
}

// newComposedSet registers the composer's blocks, seeds the sample flow into
// an empty store, and loads the stored flows. Invalid flows are logged and
// skipped so a draft never blocks startup.
func newComposedSet(ctx context.Context, logger *slog.Logger, db *sql.DB, clients blocks.Clients, autoPoll platform.AutoPollStore, deps workflows.Deps, builtIn []workflows.Workflow) (*workflows.ComposedSet, error) {
	reg := composer.NewRegistry()
	if err := blocks.Register(reg, clients); err != nil {
		return nil, err
	}
	store := composer.NewSQLiteStore(db, platform.RealClock{})

	reserved := make([]string, len(builtIn))
	for i, w := range builtIn {
		reserved[i] = w.ID()
	}
	manualOnly := func(ctx context.Context, id string) error { return autoPoll.Set(ctx, id, false) }
	set := workflows.NewComposedSet(deps, store, reg, reserved, manualOnly)

	flows, err := store.List(ctx)
	if err != nil {
		return nil, err
	}
	if len(flows) == 0 {
		sample := blocks.SampleContactsFlow()
		if err := manualOnly(ctx, sample.ID); err != nil {
			return nil, err
		}
		if err := store.Save(ctx, sample); err != nil {
			return nil, err
		}
		logger.Info("seeded sample composed flow (auto-poll off)", "flow", sample.ID)
	}

	skipped, err := set.Load(ctx)
	for _, s := range skipped {
		logger.Warn("skipping composed flow", "flow", s.ID, "error", s.Err)
	}
	return set, err
}
