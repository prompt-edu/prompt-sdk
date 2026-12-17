package tracing

import (
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// NewHTTPClient returns a client whose calls show up as spans and carry the trace context to the
// called service. Use it for every outgoing call and build the request with
// http.NewRequestWithContext, passing the context of the request being handled.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: WrapTransport(nil)}
}

// WrapTransport adds tracing to base, for clients that need a transport of their own. A nil base
// means http.DefaultTransport.
func WrapTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return ginAwareTransport{next: otelhttp.NewTransport(withoutQueryValues{next: base})}
}

// redactedQuery stands in for a query string on spans. Query values can be e-mail addresses or
// search terms, and those stay out of traces.
const redactedQuery = "REDACTED"

// withoutQueryValues runs inside the otelhttp transport, where the span of the call exists.
type withoutQueryValues struct{ next http.RoundTripper }

func (t withoutQueryValues) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.RawQuery != "" {
		redacted := *req.URL
		redacted.User, redacted.RawQuery = nil, redactedQuery
		trace.SpanFromContext(req.Context()).SetAttributes(attribute.String("url.full", redacted.String()))
	}
	return t.next.RoundTrip(req)
}

type ginAwareTransport struct{ next http.RoundTripper }

func (t ginAwareTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.next.RoundTrip(req.WithContext(spanContext(req.Context())))
}
