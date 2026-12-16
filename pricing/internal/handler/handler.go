package handler

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/cloud-pricer/pricing/internal/apperr"
	"github.com/cloud-pricer/pricing/internal/estimate"
	"github.com/cloud-pricer/pricing/internal/usage"
	"github.com/cloud-pricer/shared/apierror"
	"github.com/cloud-pricer/shared/types"
	"github.com/cloud-pricer/shared/validate"
)

type Handler struct {
	log      *slog.Logger
	usage    *usage.Service
	estimate *estimate.Service
	products ProductLister
}

func New(
	log *slog.Logger,
	usageSvc *usage.Service,
	estimateSvc *estimate.Service,
	products ProductLister,
) *Handler {
	return &Handler{log: log, usage: usageSvc, estimate: estimateSvc, products: products}
}

func (h *Handler) Usage(w http.ResponseWriter, r *http.Request) {
	var req types.UsageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.log.WarnContext(r.Context(), "usage: decode failed", "error", err)
		apierror.ValidationError(w, "invalid JSON body", nil)
		return
	}

	if !validate.IsUUID(req.UserID) {
		apierror.ValidationError(w, "user_id must be a valid UUID", nil)
		return
	}
	if err := validateItems(req.Items); err != nil {
		apierror.ValidationError(w, err.Error(), nil)
		return
	}

	log := h.log.With("user_id", req.UserID, "items_count", len(req.Items))
	log.InfoContext(r.Context(), "usage request received")

	resp, err := h.usage.Process(r.Context(), &req)
	if err != nil {
		log.ErrorContext(r.Context(), "usage processing failed", "error", err)
		respondError(w, err)
		return
	}

	log.InfoContext(r.Context(), "usage saved", "total_price", resp.TotalPrice)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func (h *Handler) Estimate(w http.ResponseWriter, r *http.Request) {
	var req types.EstimateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.log.WarnContext(r.Context(), "estimate: decode failed", "error", err)
		apierror.ValidationError(w, "invalid JSON body", nil)
		return
	}

	if err := validateItems(req.Items); err != nil {
		apierror.ValidationError(w, err.Error(), nil)
		return
	}

	h.log.InfoContext(r.Context(), "estimate request received", "items_count", len(req.Items))

	resp, err := h.estimate.Calculate(r.Context(), &req)
	if err != nil {
		h.log.ErrorContext(r.Context(), "estimate failed", "error", err)
		respondError(w, err)
		return
	}

	h.log.InfoContext(r.Context(), "estimate calculated", "total_price", resp.TotalPrice)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func respondError(w http.ResponseWriter, err error) {
	var notFound *apperr.ProductNotFoundError
	if errors.As(err, &notFound) {
		apierror.NotFoundError(w, notFound.Error(), nil)
		return
	}
	apierror.InternalError(w, "internal server error")
}

func (h *Handler) ListProducts(w http.ResponseWriter, r *http.Request) {
	products, err := h.products.ListAll(r.Context())
	if err != nil {
		h.log.ErrorContext(r.Context(), "list products failed", "error", err)
		apierror.InternalError(w, "failed to list products")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"count": len(products), "products": products})
}

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}
