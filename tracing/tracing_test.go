package tracing

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

const incomingTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"

// recordSpans turns tracing on for one test and returns the spans that ended so far.
func recordSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	previousProvider, previousPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(previousProvider)
		otel.SetTextMapPropagator(previousPropagator)
	})
	return recorder
}

func newRouter(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(Middleware("test-service")...)
	router.GET("/course_phase/:coursePhaseID/things", handler)
	router.GET("/api/info", handler)
	return router
}

func serve(router *gin.Engine, path string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for key, values := range header {
		req.Header[key] = values
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

func TestMiddlewareContinuesTheCallersTrace(t *testing.T) {
	spans := recordSpans(t)
	router := newRouter(func(c *gin.Context) { c.Status(http.StatusNoContent) })

	resp := serve(router, "/course_phase/42/things", http.Header{
		"Traceparent": {"00-" + incomingTraceID + "-00f067aa0ba902b7-01"},
	})

	require.Equal(t, incomingTraceID, resp.Header().Get(TraceIDHeader))
	ended := spans.Ended()
	require.Len(t, ended, 1)
	require.Equal(t, incomingTraceID, ended[0].SpanContext().TraceID().String())
	require.Equal(t, "00f067aa0ba902b7", ended[0].Parent().SpanID().String())
}

func TestMiddlewareSkipsHealthProbes(t *testing.T) {
	spans := recordSpans(t)
	logs := logtest.NewGlobal()
	t.Cleanup(logs.Reset)
	router := newRouter(func(c *gin.Context) { c.Status(http.StatusOK) })

	resp := serve(router, "/api/info", nil)

	require.Empty(t, resp.Header().Get(TraceIDHeader))
	require.Empty(t, spans.Ended())
	require.Empty(t, logs.AllEntries())
}

func TestSpansStartedFromAGinContextJoinTheRequest(t *testing.T) {
	spans := recordSpans(t)
	router := newRouter(func(c *gin.Context) {
		// what handlers do today: the gin context itself, and contexts derived from it
		_, direct := Start(c, "direct")
		direct.End()
		derived, cancel := context.WithTimeout(c, time.Second)
		defer cancel()
		_, child := Start(derived, "derived")
		child.End()
	})

	serve(router, "/course_phase/42/things", nil)

	ended := spans.Ended()
	require.Len(t, ended, 3)
	request := ended[2]
	for _, span := range ended[:2] {
		require.Equal(t, request.SpanContext().SpanID(), span.Parent().SpanID(), "%s must hang below the request span", span.Name())
	}
}

func TestHTTPClientPropagatesTheTraceFromAGinContext(t *testing.T) {
	recordSpans(t)
	var received string
	downstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		received = r.Header.Get("Traceparent")
	}))
	defer downstream.Close()

	var requestTraceID string
	router := newRouter(func(c *gin.Context) {
		requestTraceID = trace.SpanContextFromContext(c.Request.Context()).TraceID().String()
		req, err := http.NewRequestWithContext(c, http.MethodGet, downstream.URL, nil)
		require.NoError(t, err)
		resp, err := NewHTTPClient(time.Second).Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
	})

	serve(router, "/course_phase/42/things", nil)

	require.Contains(t, received, requestTraceID, "the called service must see the trace of the request")
}

func TestRequestLogReportsServerErrorsOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		level  log.Level
	}{
		{"a 5xx is an error", http.StatusInternalServerError, log.ErrorLevel},
		{"a 4xx must not trip error alerts", http.StatusNotFound, log.InfoLevel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recordSpans(t)
			logs := logtest.NewGlobal()
			t.Cleanup(logs.Reset)
			router := newRouter(func(c *gin.Context) {
				c.Set("userID", "user-1")
				SetRequestError(c, errors.New("boom"))
				c.Status(tc.status)
			})

			resp := serve(router, "/course_phase/42/things", nil)

			entries := logs.AllEntries()
			require.Len(t, entries, 1)
			require.Equal(t, tc.level, entries[0].Level)
			require.Equal(t, tc.status, entries[0].Data["status"])
			require.Equal(t, "/course_phase/:coursePhaseID/things", entries[0].Data["route"])
			require.Equal(t, "user-1", entries[0].Data["user_id"])
			require.Equal(t, resp.Header().Get(TraceIDHeader), entries[0].Data["trace_id"])
			require.EqualError(t, entries[0].Data[log.ErrorKey].(error), "boom")
		})
	}
}

func TestRequestLogDoesNotReportALeavingClientAsAnError(t *testing.T) {
	recordSpans(t)
	logs := logtest.NewGlobal()
	t.Cleanup(logs.Reset)
	router := newRouter(func(c *gin.Context) {
		SetRequestError(c, c.Request.Context().Err())
		c.Status(http.StatusInternalServerError)
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/course_phase/42/things", nil).WithContext(ctx)

	router.ServeHTTP(httptest.NewRecorder(), req)

	entries := logs.AllEntries()
	require.Len(t, entries, 1)
	require.Equal(t, log.InfoLevel, entries[0].Level)
	require.ErrorIs(t, entries[0].Data[log.ErrorKey].(error), context.Canceled)
}

func TestMiddlewareTurnsAPanicIntoALoggedServerError(t *testing.T) {
	recordSpans(t)
	logs := logtest.NewGlobal()
	t.Cleanup(logs.Reset)
	router := newRouter(func(*gin.Context) { panic("kaputt") })

	resp := serve(router, "/course_phase/42/things", nil)

	require.Equal(t, http.StatusInternalServerError, resp.Code)
	require.Len(t, logs.AllEntries(), 1)
	require.Equal(t, log.ErrorLevel, logs.LastEntry().Level)
}

func TestInitWithoutEndpointLeavesTracingOff(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")

	before := otel.GetTracerProvider()

	shutdown, err := Init("test-service")

	require.NoError(t, err)
	require.NoError(t, shutdown(t.Context()))
	require.Same(t, before, otel.GetTracerProvider(), "no endpoint, no tracer provider")
}

func TestDetachKeepsTheTraceButNotTheRequest(t *testing.T) {
	spans := recordSpans(t)
	var background context.Context
	router := newRouter(func(c *gin.Context) {
		c.Set("userID", "user-1")
		background = Detach(c)
	})

	serve(router, "/course_phase/42/things", nil)
	_, late := Start(background, "after the response")
	late.End()

	ended := spans.Ended()
	require.Len(t, ended, 2)
	require.Equal(t, ended[0].SpanContext().TraceID(), ended[1].SpanContext().TraceID())
	require.Nil(t, background.Value("userID"), "request values must not leak into background work")
	require.Nil(t, background.Done(), "background work must outlive the request")
}

func TestQueryValuesStayOutOfSpans(t *testing.T) {
	spans := recordSpans(t)
	var receivedQuery string
	downstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		receivedQuery = r.URL.RawQuery
	}))
	defer downstream.Close()

	router := newRouter(func(c *gin.Context) {
		req, err := http.NewRequestWithContext(c, http.MethodGet, downstream.URL+"?"+c.Request.URL.RawQuery, nil)
		require.NoError(t, err)
		resp, err := NewHTTPClient(time.Second).Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
	})

	serve(router, "/course_phase/42/things?email=alice@example.com", nil)

	require.Equal(t, "email=alice@example.com", receivedQuery, "the called service still gets the query")
	require.Len(t, spans.Ended(), 2)
	for _, span := range spans.Ended() {
		for _, attr := range span.Attributes() {
			require.NotContains(t, attr.Value.String(), "alice", "span %q, attribute %s", span.Name(), attr.Key)
		}
	}
}

func TestFreeTextInThePathStaysOutOfSpansAndLogs(t *testing.T) {
	spans := recordSpans(t)
	logs := logtest.NewGlobal()
	t.Cleanup(logs.Reset)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(Middleware("test-service")...)
	router.GET("/students/search/:searchString", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	serve(router, "/students/search/alice", nil)

	require.Len(t, spans.Ended(), 1)
	for _, attr := range spans.Ended()[0].Attributes() {
		require.NotContains(t, attr.Value.String(), "alice", "attribute %s", attr.Key)
	}
	require.Len(t, logs.AllEntries(), 1)
	for key, value := range logs.LastEntry().Data {
		require.NotContains(t, fmt.Sprint(value), "alice", "log field %s", key)
	}
	require.Equal(t, "/students/search/:searchString", logs.LastEntry().Data["route"])
}
