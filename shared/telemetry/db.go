package telemetry

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// DB spans cover complete logical operations including row decoding and batch commit.
// SQL text, arguments, user IDs and payloads are intentionally never exported.
func DB(ctx context.Context, operation, collection string, batchSize ...int) (context.Context, func(error)) {
	attrs := []attribute.KeyValue{attribute.String("db.system.name", "postgresql"), attribute.String("db.operation.name", operation), attribute.String("db.collection.name", collection)}
	namespace := ""
	if u, err := url.Parse(os.Getenv("DATABASE_URL")); err == nil {
		namespace = strings.TrimPrefix(u.Path, "/")
		port, _ := strconv.Atoi(u.Port())
		if port == 0 {
			port = 5432
		}
		attrs = append(attrs, attribute.String("db.namespace", namespace), attribute.String("server.address", u.Hostname()), attribute.Int("server.port", port))
	}
	name := operation + " " + collection
	if len(batchSize) > 0 {
		name = "BATCH " + name
	}
	attrs = append(attrs, attribute.String("db.query.summary", name))
	start := time.Now()
	ctx, span := otel.Tracer("cloud-pricer/database").Start(ctx, name, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attrs...), trace.WithTimestamp(start))
	if len(batchSize) > 0 {
		span.SetAttributes(attribute.Int("db.operation.batch.size", batchSize[0]))
	}
	hist, _ := otel.Meter("cloud-pricer/database").Float64Histogram("db.client.operation.duration", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(.001, .005, .01, .05, .1, .5, 1, 5, 10))
	return ctx, func(err error) {
		if err != nil {
			errorType := "database_error"
			var state interface{ SQLState() string }
			if errors.As(err, &state) {
				errorType = state.SQLState()
				span.SetAttributes(attribute.String("db.response.status_code", state.SQLState()))
			}
			attrs = append(attrs, attribute.String("error.type", errorType))
			span.SetAttributes(attribute.String("error.type", errorType))
			span.SetStatus(codes.Error, "database operation failed")
		}
		end := time.Now()
		hist.Record(ctx, end.Sub(start).Seconds(), metric.WithAttributes(attrs...))
		span.End(trace.WithTimestamp(end))
	}
}

func RecordItems(ctx context.Context, operation string, count int) {
	c, _ := otel.Meter("cloud-pricer/business").Int64Counter("cloud_pricer.items", metric.WithUnit("{item}"), metric.WithDescription("Items successfully calculated (estimate) or committed (usage)"))
	c.Add(ctx, int64(count), metric.WithAttributes(attribute.String("cloud_pricer.operation", operation)))
}
