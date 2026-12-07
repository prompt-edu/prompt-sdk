// Package tracing gives every PROMPT service distributed tracing with OpenTelemetry.
//
// Bootstrap wires all of it, so a phase service needs no code of its own: each request becomes a
// span, each database query and each outgoing HTTP call a child span, and the trace context
// travels to the next service in the traceparent header. Call Start to add a span around a piece
// of your own logic.
//
// Tracing is off until OTEL_EXPORTER_OTLP_ENDPOINT is set, e.g. to http://jaeger:4318.
package tracing

import (
	"context"
	"fmt"
	"os"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "github.com/prompt-edu/prompt-sdk/tracing"

// Init sets up tracing for the process and returns a function that flushes pending spans on
// shutdown. Without an OTLP endpoint in the environment it does nothing, and every other function
// of this package stays a cheap no-op.
//
// The exporter and the sampler read the standard OTEL_* variables, so OTEL_TRACES_SAMPLER and
// OTEL_TRACES_SAMPLER_ARG change how much is recorded without a code change.
func Init(serviceName string) (shutdown func(context.Context) error, err error) {
	noop := func(context.Context) error { return nil }
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" && os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") == "" {
		return noop, nil
	}

	ctx := context.Background()
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return noop, fmt.Errorf("create trace exporter: %w", err)
	}
	res, err := resource.New(ctx,
		resource.WithAttributes(
			attribute.String("service.name", serviceName),
			attribute.String("service.version", os.Getenv("SERVER_IMAGE_TAG")),
			attribute.String("deployment.environment.name", os.Getenv("ENVIRONMENT")),
		),
		resource.WithFromEnv(),
	)
	if err != nil {
		return noop, fmt.Errorf("describe traced service: %w", err)
	}

	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(res))
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	return provider.Shutdown, nil
}

// Start opens a span named name below the span already in ctx and returns a context carrying it.
// Pass that context on to database queries and HTTP calls so they show up below the new span, and
// end the span when the work is done:
//
//	ctx, span := tracing.Start(c, "match students to teams")
//	defer span.End()
//
// ctx may be the *gin.Context of the request.
func Start(ctx context.Context, name string) (context.Context, trace.Span) {
	return otel.Tracer(tracerName).Start(spanContext(ctx), name)
}

// Detach returns a context for work that outlives the request, such as a goroutine started by a
// handler. The work stays in the request's trace, but neither the request's cancellation nor its
// values come along, so it is safe to use after the handler has returned:
//
//	background := tracing.Detach(c)
//	go func() {
//		ctx, cancel := context.WithTimeout(background, time.Minute)
//		defer cancel()
//		sendMails(ctx)
//	}()
//
// Call it before starting the goroutine: gin reuses a *gin.Context once the handler returns.
func Detach(ctx context.Context) context.Context {
	return trace.ContextWithSpan(context.Background(), trace.SpanFromContext(spanContext(ctx)))
}

// spanContext makes the span of the current request visible in ctx.
//
// Handlers commonly pass their *gin.Context on as a context.Context. Gin does not look up
// OpenTelemetry's key in the request context, so the span would be lost and every query would
// start a trace of its own. The request's cancellation is deliberately not carried over.
func spanContext(ctx context.Context) context.Context {
	if trace.SpanContextFromContext(ctx).IsValid() {
		return ctx
	}
	ginCtx, ok := ctx.Value(gin.ContextKey).(*gin.Context)
	if !ok || ginCtx.Request == nil {
		return ctx
	}
	span := trace.SpanFromContext(ginCtx.Request.Context())
	if !span.SpanContext().IsValid() {
		return ctx
	}
	return trace.ContextWithSpan(ctx, span)
}
