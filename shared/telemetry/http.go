package telemetry

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// Register wraps each route separately, so http.route and span names are templates.
func Register(mux *http.ServeMux, pattern string, h http.HandlerFunc, log *slog.Logger) {
	route := strings.SplitN(pattern, " ", 2)[1]
	meter := otel.Meter("cloud-pricer/business")
	requests, _ := meter.Int64Counter("cloud_pricer.requests", metric.WithUnit("{request}"), metric.WithDescription("Completed business API requests"))
	mux.Handle(pattern, otelhttp.NewHandler(otelhttp.WithRouteTag(route, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := &responseWriter{ResponseWriter: w, status: 200}
		start := time.Now()
		defer func() {
			outcome := "success"
			if rw.status >= 500 {
				outcome = "failure"
			} else if rw.status >= 400 {
				outcome = "rejected"
			}
			requests.Add(r.Context(), 1, metric.WithAttributes(attribute.String("cloud_pricer.operation", strings.TrimPrefix(route, "/v1/")), attribute.String("cloud_pricer.outcome", outcome)))
			sc := trace.SpanContextFromContext(r.Context())
			log.InfoContext(r.Context(), "request completed", "trace_id", sc.TraceID().String(), "span_id", sc.SpanID().String(), "http.request.method", r.Method, "http.route", route, "http.response.status_code", rw.status, "duration_s", time.Since(start).Seconds())
		}()
		h(rw, r)
	})), pattern, otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method + " " + route })))
}

type responseWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *responseWriter) WriteHeader(status int) {
	if !w.wrote {
		w.status = status
		w.wrote = true
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *responseWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(p)
}
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Probes deliberately bypass business instrumentation and SLO accounting.
func Probes(mux *http.ServeMux, db *sql.DB, upstream string) {
	live := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}
	mux.HandleFunc("GET /healthz", live)
	mux.HandleFunc("GET /health", live)
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		if upstream != "" {
			req, _ := http.NewRequestWithContext(ctx, "GET", upstream+"/readyz", nil)
			resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
			if err != nil {
				http.Error(w, "pricing unavailable", 503)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				http.Error(w, "pricing not ready", 503)
				return
			}
		}
		live(w, r)
	})
}

func Serve(addr string, h http.Handler, timeout time.Duration, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	select {
	case err := <-done:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, span := otel.Tracer("cloud-pricer/lifecycle").Start(context.Background(), "service.shutdown")
		defer span.End()
		log.InfoContext(shutdownCtx, "shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
