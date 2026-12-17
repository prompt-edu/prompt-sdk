package utils

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/prompt-edu/prompt-sdk/tracing"
)

var coreClient = tracing.NewHTTPClient(10 * time.Second)

// FetchJSON performs an HTTP GET request to the given URL with the auth header,
// checks for a successful response, and returns the body. Pass the context of the request being
// handled, so the call joins its trace and stops when it is cancelled.
func FetchJSON(ctx context.Context, url, authHeader string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", authHeader)

	resp, err := coreClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("received non-200 response: %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}
