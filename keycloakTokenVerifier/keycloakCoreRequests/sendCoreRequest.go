package keycloakCoreRequests

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/prompt-edu/prompt-sdk/tracing"
	log "github.com/sirupsen/logrus"
)

var client = tracing.NewHTTPClient(10 * time.Second)

func sendRequest(ctx context.Context, coreURL url.URL, method, subPath, authHeader string, body io.Reader) (*http.Response, error) {
	requestURL := coreURL.JoinPath(subPath)
	req, err := http.NewRequestWithContext(ctx, method, requestURL.String(), body)
	if err != nil {
		log.Error("Error creating request:", err)
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}

	resp, err := client.Do(req)
	if err != nil {
		log.Error("Error sending request:", err)
		return nil, err
	}

	return resp, nil
}
