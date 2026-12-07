package utils

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/prompt-edu/prompt-sdk/tracing"
)

// HandleError sends a JSON error response with the specified status code. The error also reaches
// the request log line, as an Error for a 5xx, so handlers do not log it a second time.
//
// A 5xx answers with the status text only: the cause can be a database or network error, and
// those stay in the log and the trace. The client finds both through the X-Trace-Id header.
func HandleError(c *gin.Context, statusCode int, err error) {
	tracing.SetRequestError(c, err)
	message := err.Error()
	if statusCode >= http.StatusInternalServerError {
		message = http.StatusText(statusCode)
	}
	c.JSON(statusCode, ErrorResponse{Error: message})
}
