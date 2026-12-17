package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloud-pricer/pricing/internal/estimate"
	"github.com/cloud-pricer/pricing/internal/mocks"
	"github.com/cloud-pricer/pricing/internal/usage"
	"github.com/cloud-pricer/shared/apierror"
	"github.com/cloud-pricer/shared/types"
)

const (
	validUser = "550e8400-e29b-41d4-a716-446655440000"
	validBody = `{"user_id":"` + validUser + `","items":[{"product_id":"vcpu","quantity":4}]}`
)

type fixture struct {
	h           *Handler
	products    *mocks.ProductStore
	users       *mocks.UserStore
	consumption *mocks.ConsumptionStore
	logs        *bytes.Buffer
}

func newFixture() *fixture {
	f := &fixture{
		products:    &mocks.ProductStore{Products: map[string]types.Product{"vcpu": {ID: "vcpu", PricePerUnit: 2}}},
		users:       &mocks.UserStore{},
		consumption: &mocks.ConsumptionStore{},
		logs:        &bytes.Buffer{},
	}
	f.h = New(slog.New(slog.NewTextHandler(f.logs, nil)),
		usage.NewService(f.products, f.users, f.consumption), estimate.NewService(f.products), f.products)
	return f
}

func call(t *testing.T, fn http.HandlerFunc, body string) (int, apierror.APIError) {
	t.Helper()
	w := httptest.NewRecorder()
	fn(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
	var resp struct {
		Error apierror.APIError `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return w.Code, resp.Error
}

var badItems = map[string]string{
	"missing items":     ``,
	"empty items":       `,"items":[]`,
	"empty product_id":  `,"items":[{"product_id":"","quantity":1}]`,
	"zero quantity":     `,"items":[{"product_id":"vcpu","quantity":0}]`,
	"negative quantity": `,"items":[{"product_id":"vcpu","quantity":-1000}]`,
	"bad second item":   `,"items":[{"product_id":"vcpu","quantity":1},{"product_id":"vcpu","quantity":-1}]`,
}

func TestUsageValidation(t *testing.T) {
	bodies := map[string]string{}
	for name, items := range badItems {
		bodies[name] = `{"user_id":"` + validUser + `"` + items + `}`
	}
	bodies["non-UUID user_id"] = `{"user_id":"bob","items":[{"product_id":"vcpu","quantity":1}]}`
	bodies["missing user_id"] = `{"items":[{"product_id":"vcpu","quantity":1}]}`

	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			status, e := call(t, f.h.Usage, body)
			if status != http.StatusBadRequest || e.Code != apierror.ErrValidation {
				t.Fatalf("got %d %s, want 400 %s", status, e.Code, apierror.ErrValidation)
			}
			if f.products.CalledWith != nil || f.users.UpsertedID != "" || f.consumption.Called {
				t.Error("service was called for an invalid request")
			}
		})
	}
}

func TestEstimateValidation(t *testing.T) {
	for name, items := range badItems {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			status, e := call(t, f.h.Estimate, `{"x":1`+items+`}`)
			if status != http.StatusBadRequest || e.Code != apierror.ErrValidation {
				t.Fatalf("got %d %s, want 400 %s", status, e.Code, apierror.ErrValidation)
			}
			if f.products.CalledWith != nil {
				t.Error("service was called for an invalid request")
			}
		})
	}
}

func TestInternalErrorIsNotLeaked(t *testing.T) {
	const secret = "pq: password authentication failed"
	for name, setup := range map[string]func(*fixture){
		"products":    func(f *fixture) { f.products.Err = errors.New(secret) },
		"users":       func(f *fixture) { f.users.Err = errors.New(secret) },
		"consumption": func(f *fixture) { f.consumption.Err = errors.New(secret) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			setup(f)
			status, e := call(t, f.h.Usage, validBody)
			if status != http.StatusInternalServerError || e.Message != "internal server error" {
				t.Fatalf("got %d %q", status, e.Message)
			}
			if !strings.Contains(f.logs.String(), secret) {
				t.Error("full error is missing from the log")
			}
		})
	}
}

func TestUnknownProductIs404(t *testing.T) {
	f := newFixture()
	body := `{"user_id":"` + validUser + `","items":[{"product_id":"gpu_9090","quantity":1}]}`
	for name, fn := range map[string]http.HandlerFunc{"usage": f.h.Usage, "estimate": f.h.Estimate} {
		status, e := call(t, fn, body)
		if status != http.StatusNotFound || e.Code != apierror.ErrNotFound || e.Message != `product "gpu_9090" not found` {
			t.Errorf("%s: got %d %s %q", name, status, e.Code, e.Message)
		}
	}
	if f.consumption.Called {
		t.Error("consumption saved for an unknown product")
	}
}

func TestEstimateStoreErrorIs500(t *testing.T) {
	f := newFixture()
	f.products.Err = errors.New("dial tcp: connection refused")
	status, e := call(t, f.h.Estimate, validBody)
	if status != http.StatusInternalServerError || e.Code != apierror.ErrInternal || e.Message != "internal server error" {
		t.Fatalf("got %d %s %q", status, e.Code, e.Message)
	}
	if !strings.Contains(f.logs.String(), "connection refused") {
		t.Error("full error is missing from the log")
	}
}
