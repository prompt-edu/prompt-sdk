package tracing

import (
	"context"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// InstrumentPool makes every query of a pool built from cfg a span carrying the SQL text. Query
// arguments are left out, because they hold personal data.
//
//	cfg, err := pgxpool.ParseConfig(databaseURL)
//	tracing.InstrumentPool(cfg)
//	pool, err := pgxpool.NewWithConfig(ctx, cfg)
func InstrumentPool(cfg *pgxpool.Config) {
	// Waiting for a pooled connection would add a second span to every single query.
	cfg.ConnConfig.Tracer = ginAwareTracer{otelpgx.NewTracer(otelpgx.WithDisableAcquireTracer())}
}

// ginAwareTracer lets queries find the request span when a handler passes its *gin.Context as
// the query context.
type ginAwareTracer struct{ *otelpgx.Tracer }

func (t ginAwareTracer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return t.Tracer.TraceQueryStart(spanContext(ctx), conn, data)
}

func (t ginAwareTracer) TraceBatchStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceBatchStartData) context.Context {
	return t.Tracer.TraceBatchStart(spanContext(ctx), conn, data)
}

func (t ginAwareTracer) TraceCopyFromStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceCopyFromStartData) context.Context {
	return t.Tracer.TraceCopyFromStart(spanContext(ctx), conn, data)
}

func (t ginAwareTracer) TracePrepareStart(ctx context.Context, conn *pgx.Conn, data pgx.TracePrepareStartData) context.Context {
	return t.Tracer.TracePrepareStart(spanContext(ctx), conn, data)
}
