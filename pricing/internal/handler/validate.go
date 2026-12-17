package handler

import (
	"errors"
	"fmt"

	"github.com/cloud-pricer/shared/types"
)

func validateItems(items []types.UsageItem) error {
	if len(items) == 0 {
		return errors.New("items list is empty")
	}
	for i, item := range items {
		if item.ProductID == "" {
			return fmt.Errorf("items[%d]: product_id is required", i)
		}
		if item.Quantity <= 0 {
			return fmt.Errorf("items[%d]: quantity must be > 0 (got %v)", i, item.Quantity)
		}
	}
	return nil
}
