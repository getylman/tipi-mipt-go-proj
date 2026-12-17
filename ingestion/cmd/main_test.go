package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestRunStartupFailure(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen[r.URL.Path] += string(body)
		mu.Unlock()
	}))
	defer collector.Close()

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_COMPRESSION", "none")
	t.Setenv("DATABASE_URL", "postgres://u:p@127.0.0.1:1/x?sslmode=disable&connect_timeout=2")
	t.Setenv("PRICING_ENGINE_URL", "http://127.0.0.1:1")

	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	orig := os.Stderr
	os.Stderr = f
	code := func() int {
		defer func() { os.Stderr = orig }()
		return run()
	}()

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	out, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "connection refused") {
		t.Errorf("stderr does not contain the cause: %q", out)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(seen["/v1/traces"], "service.start") {
		t.Error("startup span was not ended and flushed")
	}
	if !strings.Contains(seen["/v1/logs"], "connection refused") {
		t.Error("error log was not flushed")
	}
}
