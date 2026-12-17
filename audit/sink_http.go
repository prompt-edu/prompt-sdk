package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/prompt-edu/prompt-sdk/tracing"
	"net/http"
	"net/url"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/prompt-edu/prompt-sdk/internal/urlcheck"
	"github.com/prompt-edu/prompt-sdk/utils"
)

// coreSink ships audit events from a phase service to the core ingest endpoint,
// authenticated with the phase's own shared secret.
type coreSink struct {
	url     string // full ingest URL, e.g. https://core/api/audit
	service string // this service's name, sent as X-Audit-Service
	key     string // this service's shared secret
	client  *http.Client
}

// NewCoreSink builds the HTTP sink used by phase services to report audit
// events to core. It is authenticated with a per-service shared secret read
// from AUDIT_INGEST_KEY (no Keycloak on the ingest path). It returns nil — which
// makes Middleware a no-op — when auditing is disabled or no key is configured,
// so callers can wire it in unconditionally.
func NewCoreSink(coreURL, serviceName string) Sink {
	if !Enabled() {
		return nil
	}
	key := utils.GetEnv("AUDIT_INGEST_KEY", "")
	if key == "" {
		return nil
	}
	if urlcheck.InsecureExternal(coreURL) {
		log.Warnf("audit: ingest URL %q sends the shared secret and event payload over plaintext HTTP to a non-internal host; "+
			"use HTTPS or keep phase->core traffic on an internal network", coreURL)
	}
	// url.JoinPath normalizes separators, so a coreURL with (or without) a
	// trailing slash still yields ".../api/audit" rather than "...//api/audit",
	// which gin would 404 at runtime.
	ingestURL, err := url.JoinPath(coreURL, "api", "audit")
	if err != nil {
		log.Warnf("audit: invalid core URL %q: %v; audit reporting disabled for this service", coreURL, err)
		return nil
	}
	return &coreSink{
		url:     ingestURL,
		service: serviceName,
		key:     key,
		client:  tracing.NewHTTPClient(10 * time.Second),
	}
}

// Record posts the event to core with limited retries. It is invoked from a
// background goroutine by the middleware, so blocking here does not affect the
// user request.
func (s *coreSink) Record(ctx context.Context, e Event) error {
	body, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("failed to marshal audit event: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("failed to build audit request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Audit-Service", s.service)
		req.Header.Set("X-Audit-Token", s.key)

		resp, err := s.client.Do(req)
		if err != nil {
			lastErr = err
			continue // network error: worth retrying
		}
		status := resp.StatusCode
		_ = resp.Body.Close()
		if status >= 200 && status < 300 {
			return nil
		}
		lastErr = fmt.Errorf("audit ingest returned status %d", status)
		// Only transient failures are worth retrying. A 4xx (e.g. 401 from a key
		// mismatch, or 400 from a malformed event) fails identically every time,
		// so retrying it just burns the delivery slots that other events need.
		if status != http.StatusTooManyRequests && status < 500 {
			return lastErr
		}
	}
	return lastErr
}
