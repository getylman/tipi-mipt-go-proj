package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cloud-pricer/shared/apierror"
	"github.com/cloud-pricer/shared/types"
)

func calls(c *PricingClient) map[string]func() error {
	return map[string]func() error{
		"usage": func() error {
			_, err := c.Usage(context.Background(), &types.UsageRequest{})
			return err
		},
		"estimate": func() error {
			_, err := c.Estimate(context.Background(), &types.EstimateRequest{})
			return err
		},
	}
}

func TestPricingClientErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   *StatusError
	}{
		{"400", 400, `{"error":{"code":"VALIDATION_ERROR","message":"bad"}}`, &StatusError{400, apierror.ErrValidation, "bad"}},
		{"404", 404, `{"error":{"code":"NOT_FOUND","message":"no product"}}`, &StatusError{404, apierror.ErrNotFound, "no product"}},
		{"route 404", 404, "404 page not found", nil},
		{"400 without code", 400, `{}`, nil},
		{"409", 409, `{"error":{"code":"X","message":"x"}}`, nil},
		{"500", 500, `{"error":{"code":"INTERNAL_ERROR","message":"x"}}`, nil},
		{"503", 503, ``, nil},
		{"undecodable 200", 200, `not json`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			for op, call := range calls(New(srv.URL, time.Second)) {
				err := call()
				if err == nil {
					t.Fatalf("%s: expected error", op)
				}
				var se *StatusError
				if got := errors.As(err, &se); got != (tc.want != nil) {
					t.Fatalf("%s: StatusError = %v, err %v", op, got, err)
				}
				if tc.want != nil && *se != *tc.want {
					t.Errorf("%s: got %+v, want %+v", op, *se, *tc.want)
				}
			}
		})
	}
}

func TestPricingClientTransportErrors(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	for name, c := range map[string]*PricingClient{
		"timeout": New(slow.URL, 50*time.Millisecond),
		"network": New(closed.URL, time.Second),
	} {
		for op, call := range calls(c) {
			err := call()
			var se *StatusError
			if err == nil || errors.As(err, &se) {
				t.Errorf("%s/%s: want untyped error, got %v", name, op, err)
			}
		}
	}
}
