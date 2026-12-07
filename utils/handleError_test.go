package utils

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prompt-edu/prompt-sdk/tracing"
	log "github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/require"
)

func TestHandleErrorWritesErrorResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	HandleError(c, http.StatusBadRequest, errors.New("invalid course phase id"))

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.JSONEq(t, `{"error":"invalid course phase id"}`, recorder.Body.String())
}

// HandleError is the one place that reports a failed request, so handlers need no log call.
func TestHandleErrorReachesTheRequestLog(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logs := logtest.NewGlobal()
	t.Cleanup(logs.Reset)
	router := gin.New()
	router.Use(tracing.Middleware("test-service")...)
	router.GET("/fail", func(c *gin.Context) {
		HandleError(c, http.StatusInternalServerError, errors.New("database is gone"))
	})

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/fail", nil))

	require.JSONEq(t, `{"error":"Internal Server Error"}`, recorder.Body.String(), "the cause stays out of the response")
	require.Len(t, logs.AllEntries(), 1)
	require.Equal(t, log.ErrorLevel, logs.LastEntry().Level)
	require.EqualError(t, logs.LastEntry().Data[log.ErrorKey].(error), "database is gone")
}
