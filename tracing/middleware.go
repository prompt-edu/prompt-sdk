package tracing

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// TraceIDHeader is the response header carrying the trace ID of the request. Paste its value
// into the Jaeger search to open the trace.
const TraceIDHeader = "X-Trace-Id"

const requestErrorKey = "prompt.requestError"

// Middleware returns the handlers every service registers first on its router:
//
//	router := gin.New()
//	router.Use(tracing.Middleware("assessment")...)
//
// They open a span per request and continue the caller's trace, answer with the trace ID in
// TraceIDHeader, write one structured log line per request, and turn a panic into a 500. Health
// probes and CORS preflights are neither traced nor logged.
func Middleware(serviceName string) gin.HandlersChain {
	return gin.HandlersChain{
		otelgin.Middleware(serviceName, otelgin.WithGinFilter(func(c *gin.Context) bool { return !isNoise(c.Request) })),
		logRequest,
		// No writer: gin would print the panic as plain text next to the JSON logs. The request
		// line carries it instead, with the stack.
		gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, recovered any) {
			SetRequestError(c, fmt.Errorf("panic: %v\n%s", recovered, debug.Stack()))
			c.AbortWithStatus(http.StatusInternalServerError)
		}),
	}
}

// SetRequestError remembers why the request failed, so the request log line and the span can
// say so. Handlers do not call this directly: HandleError does it for them.
func SetRequestError(c *gin.Context, err error) {
	c.Set(requestErrorKey, err)
}

func isNoise(r *http.Request) bool {
	if r.Method == http.MethodOptions {
		return true
	}
	path := strings.TrimSuffix(r.URL.Path, "/")
	return strings.HasSuffix(path, "/info") || strings.HasSuffix(path, "/hello") || strings.HasSuffix(path, "/health")
}

func logRequest(c *gin.Context) {
	if isNoise(c.Request) {
		c.Next()
		return
	}

	start := time.Now()
	span := trace.SpanFromContext(c.Request.Context())
	// The route, not the path: a path can carry free text such as a search term or a name.
	fields := log.Fields{"method": c.Request.Method, "route": c.FullPath()}
	span.SetAttributes(attribute.String("url.path", c.FullPath()))
	if spanCtx := span.SpanContext(); spanCtx.IsValid() {
		fields["trace_id"] = spanCtx.TraceID().String()
		c.Header(TraceIDHeader, spanCtx.TraceID().String())
	}
	if c.Request.URL.RawQuery != "" {
		span.SetAttributes(attribute.String("url.query", redactedQuery))
	}

	c.Next()

	status := c.Writer.Status()
	fields["status"] = status
	fields["duration_ms"] = time.Since(start).Milliseconds()

	// Only technical IDs: names and e-mail addresses stay out of logs and traces.
	if userID := c.GetString("userID"); userID != "" {
		fields["user_id"] = userID
		span.SetAttributes(attribute.String("user.id", userID), attribute.StringSlice("user.roles", grantedRoles(c)))
	}
	if coursePhaseID := c.Param("coursePhaseID"); coursePhaseID != "" {
		fields["course_phase_id"] = coursePhaseID
		span.SetAttributes(attribute.String("prompt.course_phase.id", coursePhaseID))
	}

	entry := log.WithFields(fields)
	if err := requestError(c); err != nil {
		entry = entry.WithError(err)
		if status >= http.StatusInternalServerError {
			span.RecordError(err)
		}
	}
	if status >= http.StatusInternalServerError {
		// The caller left before the answer: work that was cut off fails, but nothing is broken.
		if errors.Is(c.Request.Context().Err(), context.Canceled) {
			entry.Info("request canceled by the client")
			return
		}
		entry.Error("request failed")
		return
	}
	// A 4xx is the caller's mistake, not ours, so it must not trip error alerts.
	entry.Info("request handled")
}

func requestError(c *gin.Context) error {
	if value, ok := c.Get(requestErrorKey); ok {
		if err, ok := value.(error); ok {
			return err
		}
	}
	// Errors registered the gin way, e.g. by c.AbortWithError.
	if last := c.Errors.Last(); last != nil {
		return last.Err
	}
	return nil
}

func grantedRoles(c *gin.Context) []string {
	value, _ := c.Get("userRoles")
	roles, _ := value.(map[string]bool)
	granted := []string{}
	for role, has := range roles {
		if has {
			granted = append(granted, role)
		}
	}
	slices.Sort(granted)
	return granted
}
