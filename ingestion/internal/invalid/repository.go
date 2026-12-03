package invalid

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/cloud-pricer/shared/telemetry"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Save(ctx context.Context, rawPayload interface{}, errorReason string) (err error) {
	ctx, finish := telemetry.DB(ctx, "INSERT", "invalid_metrics")
	defer func() { finish(err) }()
	data, _ := json.Marshal(rawPayload)
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO invalid_metrics (raw_payload, error_reason) VALUES ($1, $2)`,
		string(data), errorReason,
	)
	if err != nil {
		return fmt.Errorf("insert invalid metric: %w", err)
	}
	return nil
}
