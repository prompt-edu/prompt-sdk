package tracing

import (
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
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
	return ginAwareTransport{next: otelhttp.NewTransport(base)}
}

type ginAwareTransport struct{ next http.RoundTripper }

func (t ginAwareTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.next.RoundTrip(req.WithContext(spanContext(req.Context())))
}
