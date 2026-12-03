package telemetry_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/cloud-pricer/shared/telemetry"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestHTTPPropagatesParentAcrossServices(t *testing.T) {
	t.Setenv("OTEL_SEMCONV_STABILITY_OPT_IN", "http")
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	oldTP, oldProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	defer func() {
		otel.SetTracerProvider(oldTP)
		otel.SetTextMapPropagator(oldProp)
		_ = tp.Shutdown(context.Background())
	}()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	pricing := http.NewServeMux()
	telemetry.Register(pricing, "POST /v1/usage", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }, log)
	upstream := httptest.NewServer(pricing)
	defer upstream.Close()
	ingestion := http.NewServeMux()
	telemetry.Register(ingestion, "POST /v1/usage", func(w http.ResponseWriter, r *http.Request) {
		req, _ := http.NewRequestWithContext(r.Context(), "POST", upstream.URL+"/v1/usage", nil)
		resp, err := (&http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport)}).Do(req)
		if err != nil {
			t.Error(err)
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
	}, log)
	req := httptest.NewRequest("POST", "/v1/usage", nil)
	req.Header.Set("traceparent", "00-11111111111111111111111111111111-2222222222222222-01")
	rr := httptest.NewRecorder()
	ingestion.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatal(rr.Code)
	}
	spans := exporter.GetSpans()
	if len(spans) != 3 {
		t.Fatalf("want two SERVER and one CLIENT spans, got %d", len(spans))
	}
	ids := map[string]bool{"2222222222222222": true}
	for _, s := range spans {
		ids[s.SpanContext.SpanID().String()] = true
	}
	for _, s := range spans {
		if s.SpanContext.TraceID().String() != "11111111111111111111111111111111" {
			t.Fatal("trace fragmented")
		}
		if !ids[s.Parent.SpanID().String()] {
			t.Fatalf("disconnected span parent %s", s.Parent.SpanID())
		}
		for _, a := range s.Attributes {
			if string(a.Key) == "http.method" || string(a.Key) == "http.status_code" {
				t.Fatalf("legacy HTTP convention: %s", a.Key)
			}
		}
	}
}

// A real database/sql connection whose Ping health can be changed during a request.
type probeDriver struct{ failed *atomic.Bool }

func (d probeDriver) Open(string) (driver.Conn, error) { return probeConn{d.failed}, nil }

type probeConn struct{ failed *atomic.Bool }

func (c probeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (c probeConn) Close() error                        { return nil }
func (c probeConn) Begin() (driver.Tx, error)           { return nil, errors.New("not supported") }
func (c probeConn) Ping(context.Context) error {
	if c.failed.Load() {
		return errors.New("database down")
	}
	return nil
}

func TestReadinessTracksDatabaseAndUpstreamWhileLivenessStaysOK(t *testing.T) {
	var dbFailed, upstreamFailed atomic.Bool
	sql.Register("probe-test", probeDriver{&dbFailed})
	db, err := sql.Open("probe-test", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			t.Error("wrong readiness endpoint")
		}
		if upstreamFailed.Load() {
			w.WriteHeader(503)
		} else {
			w.WriteHeader(200)
		}
	}))
	defer upstream.Close()
	mux := http.NewServeMux()
	telemetry.Probes(mux, db, upstream.URL)
	check := func(path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", path, w.Code, want)
		}
	}
	check("/readyz", 200)
	check("/healthz", 200)
	dbFailed.Store(true)
	check("/readyz", 503)
	check("/healthz", 200)
	dbFailed.Store(false)
	upstreamFailed.Store(true)
	check("/readyz", 503)
	check("/healthz", 200)
	upstreamFailed.Store(false)
	check("/readyz", 200)
}
