package handler_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloud-pricer/ingestion/internal/client"
	"github.com/cloud-pricer/ingestion/internal/handler"
	"github.com/cloud-pricer/ingestion/internal/mocks"
	"github.com/cloud-pricer/ingestion/internal/validator"
	"github.com/cloud-pricer/shared/apierror"
)

func TestHandler_PricingErrorMapping(t *testing.T) {
	upstream := apierror.APIError{Code: apierror.ErrUpstream, Message: "pricing engine unavailable"}
	for _, tc := range []struct {
		name   string
		err    error
		status int
		want   apierror.APIError
	}{
		{"400", &client.StatusError{Status: 400, Code: apierror.ErrValidation, Message: "bad"}, 400, apierror.APIError{Code: apierror.ErrValidation, Message: "bad"}},
		{"wrapped 404", fmt.Errorf("x: %w", &client.StatusError{Status: 404, Code: apierror.ErrNotFound, Message: "no product"}), 404, apierror.APIError{Code: apierror.ErrNotFound, Message: "no product"}},
		{"other", errors.New("timeout"), 502, upstream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := handler.New(nil, validator.New(10), &mocks.PricingClient{UsageErr: tc.err, EstimateErr: tc.err}, &mocks.InvalidStore{})
			body := `{"user_id":"550e8400-e29b-41d4-a716-446655440000","items":[{"product_id":"vcpu","quantity":1}]}`
			for op, fn := range map[string]http.HandlerFunc{"usage": h.Usage, "estimate": h.Estimate} {
				w := httptest.NewRecorder()
				fn(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
				var resp struct {
					Error apierror.APIError `json:"error"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
					t.Fatal(err)
				}
				if w.Code != tc.status || resp.Error != tc.want {
					t.Errorf("%s: got %d %+v, want %d %+v", op, w.Code, resp.Error, tc.status, tc.want)
				}
			}
		})
	}
}
