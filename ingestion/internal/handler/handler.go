package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/cloud-pricer/ingestion/internal/client"
	"github.com/cloud-pricer/ingestion/internal/validator"
	"github.com/cloud-pricer/shared/apierror"
	"github.com/cloud-pricer/shared/types"
)

type Handler struct {
	log       *slog.Logger
	validator *validator.Validator
	pricing   PricingClient
	invalid   InvalidStore
}

func New(log *slog.Logger, v *validator.Validator, p PricingClient, inv InvalidStore) *Handler {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Handler{log: log, validator: v, pricing: p, invalid: inv}
}

func (h *Handler) Usage(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		h.log.WarnContext(r.Context(), "usage: decode failed", "error", err)
		apierror.ValidationError(w, "invalid JSON body", nil)
		return
	}

	var req types.UsageRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		h.saveInvalid(r.Context(), raw, "failed to parse usage request: "+err.Error())
		apierror.ValidationError(w, "invalid request format", nil)
		return
	}

	if err := h.validator.ValidateUsage(&req); err != nil {
		h.saveInvalid(r.Context(), raw, err.Error())
		apierror.ValidationError(w, err.Error(), nil)
		return
	}

	h.log.InfoContext(r.Context(), "usage: forwarding", "user_id", req.UserID)

	resp, err := h.pricing.Usage(r.Context(), &req)
	if err != nil {
		h.log.ErrorContext(r.Context(), "usage: upstream error", "error", err)
		respondPricingError(w, err)
		return
	}

	h.log.InfoContext(r.Context(), "usage: done", "user_id", req.UserID, "total", resp.TotalPrice)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func (h *Handler) Estimate(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		apierror.ValidationError(w, "invalid JSON body", nil)
		return
	}

	var req types.EstimateRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		h.saveInvalid(r.Context(), raw, "failed to parse estimate request: "+err.Error())
		apierror.ValidationError(w, "invalid request format", nil)
		return
	}

	if err := h.validator.ValidateEstimate(&req); err != nil {
		h.saveInvalid(r.Context(), raw, err.Error())
		apierror.ValidationError(w, err.Error(), nil)
		return
	}

	resp, err := h.pricing.Estimate(r.Context(), &req)
	if err != nil {
		h.log.ErrorContext(r.Context(), "estimate: upstream error", "error", err)
		respondPricingError(w, err)
		return
	}

	h.log.InfoContext(r.Context(), "estimate: done", "total", resp.TotalPrice)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func respondPricingError(w http.ResponseWriter, err error) {
	var se *client.StatusError
	if errors.As(err, &se) {
		apierror.Respond(w, se.Status, se.Code, se.Message, nil)
		return
	}
	apierror.UpstreamError(w, "pricing engine unavailable")
}

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (h *Handler) saveInvalid(ctx context.Context, payload interface{}, reason string) {
	if err := h.invalid.Save(ctx, payload, reason); err != nil {
		h.log.ErrorContext(ctx, "save invalid metric failed", "error", err)
	}
}
