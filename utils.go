package promptSDK

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/prompt-edu/prompt-sdk/utils"
)

func CORSMiddleware(clientHost string) gin.HandlerFunc {
	return utils.CORS(clientHost)
}

func DeferDBRollback(tx pgx.Tx, ctx context.Context) {
	utils.DeferRollback(tx, ctx)
}

// InitLogging switches the service to structured logs. Bootstrap calls it; services that do
// not use Bootstrap call it first thing in main.
func InitLogging(serviceName string) {
	utils.InitLogging(serviceName)
}

func GetEnv(key, defaultValue string) string {
	return utils.GetEnv(key, defaultValue)
}

func FetchJSON(ctx context.Context, url, authHeader string) ([]byte, error) {
	return utils.FetchJSON(ctx, url, authHeader)
}
