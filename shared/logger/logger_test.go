package logger_test

import (
	"context"
	"testing"

	"github.com/cloud-pricer/shared/logger"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/global"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/trace"
)

type capture struct{ records []sdklog.Record }

func (c *capture) Export(_ context.Context, records []sdklog.Record) error {
	for _, r := range records {
		c.records = append(c.records, r.Clone())
	}
	return nil
}
func (c *capture) Shutdown(context.Context) error   { return nil }
func (c *capture) ForceFlush(context.Context) error { return nil }

func TestStructuredLogsHaveNativeTraceAndStringCorrelationFields(t *testing.T) {
	out := &capture{}
	lp := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(out)))
	old := global.GetLoggerProvider()
	global.SetLoggerProvider(lp)
	defer func() { global.SetLoggerProvider(old); _ = lp.Shutdown(context.Background()) }()
	tid, _ := trace.TraceIDFromHex("11111111111111111111111111111111")
	sid, _ := trace.SpanIDFromHex("2222222222222222")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}))
	log := logger.New("info", "json").With("operation", "usage")
	log.DebugContext(ctx, "filtered")
	log.InfoContext(ctx, "saved", "items", 2)
	if len(out.records) != 1 {
		t.Fatalf("want one Info record, got %d", len(out.records))
	}
	r := out.records[0]
	if r.TraceID() != tid || r.SpanID() != sid {
		t.Fatal("native OTLP trace context missing")
	}
	attrs := map[string]string{}
	r.WalkAttributes(func(a otellog.KeyValue) bool { attrs[a.Key] = a.Value.AsString(); return true })
	if attrs["trace_id"] != tid.String() || attrs["span_id"] != sid.String() || attrs["operation"] != "usage" {
		t.Fatalf("missing structured fields: %v", attrs)
	}
}
