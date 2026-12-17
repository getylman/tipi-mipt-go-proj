package main

import (
	"context"
	"database/sql"
	"fmt"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"net/http"
	"os"
	"time"

	"github.com/cloud-pricer/ingestion/config"
	"github.com/cloud-pricer/ingestion/internal/client"
	"github.com/cloud-pricer/ingestion/internal/handler"
	"github.com/cloud-pricer/ingestion/internal/invalid"
	"github.com/cloud-pricer/ingestion/internal/validator"
	"github.com/cloud-pricer/shared/logger"
	"github.com/cloud-pricer/shared/telemetry"
	_ "github.com/lib/pq"
)

func main() {
	os.Exit(run())
}

func run() int {
	cfg := config.MustValidate()

	shutdown, err := telemetry.Init(context.Background(), "ingestion", cfg.Environment)
	if err != nil {
		fmt.Fprintln(os.Stderr, "telemetry init:", err)
		return 1
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := shutdown(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	log := logger.New(cfg.LogLevel, cfg.LogFormat)
	startupCtx, startupSpan := otel.Tracer("cloud-pricer/lifecycle").Start(context.Background(), "service.start")
	defer startupSpan.End()
	fail := func(msg string, err error) int {
		log.ErrorContext(startupCtx, msg, "err", err)
		fmt.Fprintf(os.Stderr, "%s: %v\n", msg, err)
		startupSpan.RecordError(err)
		startupSpan.SetStatus(codes.Error, msg)
		return 1
	}
	log.InfoContext(startupCtx, "starting ingestion service", "port", cfg.HTTPPort)

	db, err := connectAndMigrate(cfg.DatabaseURL, cfg.MigrationFile)
	if err != nil {
		return fail("db", err)
	}
	defer db.Close()
	log.InfoContext(startupCtx, "database ready")

	h := handler.New(
		log,
		validator.New(cfg.MaxItems),
		client.New(cfg.PricingEngineURL, cfg.PricingEngineTimeout),
		invalid.NewRepository(db),
	)

	mux := http.NewServeMux()
	telemetry.Register(mux, "POST /v1/usage", h.Usage, log)
	telemetry.Register(mux, "POST /v1/estimate", h.Estimate, log)
	telemetry.Probes(mux, db, cfg.PricingEngineURL)

	log.InfoContext(startupCtx, "server ready", "addr", ":"+cfg.HTTPPort)
	startupSpan.End()
	if err := telemetry.Serve(":"+cfg.HTTPPort, mux, cfg.ShutdownTimeout, log); err != nil {
		return fail("server", err)
	}
	return 0
}

func connectAndMigrate(dsn, migrationFile string) (*sql.DB, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping: %w", err)
	}
	db.SetMaxOpenConns(5)
	data, err := os.ReadFile(migrationFile)
	if err != nil {
		return nil, fmt.Errorf("read migration %q: %w", migrationFile, err)
	}
	if _, err := db.Exec(string(data)); err != nil {
		return nil, fmt.Errorf("run migration: %w", err)
	}
	return db, nil
}
