package main

import (
	"context"
	"fmt"
	"go.opentelemetry.io/otel"
	"net/http"
	"os"
	"time"

	"github.com/cloud-pricer/pricing/config"
	sqlcdb "github.com/cloud-pricer/pricing/db/sqlc"
	"github.com/cloud-pricer/pricing/internal/estimate"
	"github.com/cloud-pricer/pricing/internal/handler"
	"github.com/cloud-pricer/pricing/internal/repository"
	"github.com/cloud-pricer/pricing/internal/usage"
	"github.com/cloud-pricer/shared/logger"
	"github.com/cloud-pricer/shared/telemetry"
)

func main() {
	cfg := config.MustValidate()

	shutdown, err := telemetry.Init(context.Background(), "pricing", cfg.Environment)
	if err != nil {
		panic(err)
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
	log.InfoContext(startupCtx, "starting pricing engine", "port", cfg.HTTPPort)

	db, err := repository.Connect(cfg.DatabaseURL)
	if err != nil {
		log.ErrorContext(startupCtx, "db connect", "err", err)
		return
	}
	defer db.Close()

	if err := repository.Migrate(db, cfg.MigrationFile); err != nil {
		log.ErrorContext(startupCtx, "migration", "err", err)
		return
	}
	log.InfoContext(startupCtx, "database ready")

	q := sqlcdb.New(db)
	productRepo := repository.NewProductRepository(q)
	userRepo := repository.NewUserRepository(q)
	consumptionRepo := repository.NewConsumptionRepository(db, q)

	usageSvc := usage.NewService(productRepo, userRepo, consumptionRepo)
	estimateSvc := estimate.NewService(productRepo)
	h := handler.New(log, usageSvc, estimateSvc, productRepo)

	mux := http.NewServeMux()
	telemetry.Register(mux, "POST /v1/usage", h.Usage, log)
	telemetry.Register(mux, "POST /v1/estimate", h.Estimate, log)
	telemetry.Register(mux, "GET /v1/products", h.ListProducts, log)
	telemetry.Probes(mux, db, "")

	log.InfoContext(startupCtx, "server ready", "addr", ":"+cfg.HTTPPort)
	startupSpan.End()
	if err := telemetry.Serve(":"+cfg.HTTPPort, mux, cfg.ShutdownTimeout, log); err != nil {
		log.ErrorContext(startupCtx, "server", "err", err)
	}
}
