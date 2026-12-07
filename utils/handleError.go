package utils

import (
	"github.com/gin-gonic/gin"
	"github.com/prompt-edu/prompt-sdk/tracing"
)

// HandleError sends a JSON error response with the specified status code. The error also reaches
// the request log line, as an Error for a 5xx, so handlers do not log it a second time.
func HandleError(c *gin.Context, statusCode int, err error) {
	tracing.SetRequestError(c, err)
	c.JSON(statusCode, ErrorResponse{Error: err.Error()})
}
