package usage

import (
	"context"
	"fmt"
	"github.com/cloud-pricer/pricing/internal/apperr"
	"github.com/cloud-pricer/shared/telemetry"
	"math"

	"github.com/cloud-pricer/shared/types"
)

type Service struct {
	products    ProductStore
	users       UserStore
	consumption ConsumptionStore
}

func NewService(
	products ProductStore,
	users UserStore,
	consumption ConsumptionStore,
) *Service {
	return &Service{products: products, users: users, consumption: consumption}
}

func (s *Service) Process(ctx context.Context, req *types.UsageRequest) (*types.UsageResponse, error) {
	ids := make([]string, len(req.Items))
	for i, item := range req.Items {
		ids[i] = item.ProductID
	}

	products, err := s.products.GetByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load products: %w", err)
	}

	// один проход: проверка + расчёт
	breakdown := make([]types.UsageLineItem, 0, len(req.Items))
	var total float64
	for _, item := range req.Items {
		p, ok := products[item.ProductID]
		if !ok {
			return nil, &apperr.ProductNotFoundError{ProductID: item.ProductID}
		}
		itemTotal := round2(item.Quantity * p.PricePerUnit)
		breakdown = append(breakdown, types.UsageLineItem{
			ProductID:  item.ProductID,
			Quantity:   item.Quantity,
			UnitPrice:  p.PricePerUnit,
			TotalPrice: itemTotal,
		})
		total += itemTotal
	}

	if err := s.users.Upsert(ctx, req.UserID); err != nil {
		return nil, fmt.Errorf("upsert user: %w", err)
	}
	if err := s.consumption.SaveBatch(ctx, req.UserID, breakdown); err != nil {
		return nil, fmt.Errorf("save consumption: %w", err)
	}

	telemetry.RecordItems(ctx, "usage", len(req.Items))
	return &types.UsageResponse{
		Status:     "ok",
		UserID:     req.UserID,
		TotalPrice: round2(total),
		Breakdown:  breakdown,
	}, nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
