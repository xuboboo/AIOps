package aiops

import (
	"context"
	"time"

	"github.com/xuboboo/AIOps/backend/internal/aiops/analysis"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var tracer = sdk.NewTracerProvider(sdk.WithResource(resource.Empty()), sdk.WithSampler(sdk.AlwaysSample())).Tracer("aiops.readonly")

type span struct {
	start        time.Time
	name, parent string
	span         trace.Span
}

// Store an allowlist of OTel fields. No raw request attributes, query text,
// entity names, trace baggage or vendor payloads enter application telemetry.
func begin(ctx context.Context, name string) (context.Context, span) {
	parent := trace.SpanContextFromContext(ctx).SpanID().String()
	ctx, s := tracer.Start(ctx, name)
	return ctx, span{Now(), name, parent, s}
}
func (s span) finish(r *Request, rev int) {
	s.span.End()
	stamp := s.span.SpanContext()
	r.Exec(`INSERT INTO protected_spans(trace_id,span_id,parent_id,name,started_at,duration_ms,attrs)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, stamp.TraceID().String(), stamp.SpanID().String(), s.parent, s.name, s.start, int(time.Since(s.start).Milliseconds()), M{"rule": analysis.Version, "policy": rev, "mode": "rules", "version": "1"})
}
