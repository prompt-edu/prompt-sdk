package promptSDK

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/prompt-edu/prompt-sdk/tracing"
	"github.com/prompt-edu/prompt-sdk/utils"
	log "github.com/sirupsen/logrus"
)

func CORSMiddleware(clientHost string) gin.HandlerFunc {
	return utils.CORS(clientHost)
}

func DeferDBRollback(tx pgx.Tx, ctx context.Context) {
	utils.DeferRollback(tx, ctx)
}

// InitTelemetry switches the service to structured logs and starts tracing. Bootstrap calls it;
// a service that does not use Bootstrap calls it first thing in main and defers the returned
// function, which sends the spans still in memory:
//
//	defer promptSDK.InitTelemetry("core")()
func InitTelemetry(serviceName string) (flush func()) {
	utils.InitLogging(serviceName)
	shutdown, err := tracing.Init(serviceName)
	if err != nil {
		// a service without traces is better than a service that does not start
		log.WithError(err).Warn("tracing is disabled")
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdown(ctx)
	}
}

func GetEnv(key, defaultValue string) string {
	return utils.GetEnv(key, defaultValue)
}

func FetchJSON(ctx context.Context, url, authHeader string) ([]byte, error) {
	return utils.FetchJSON(ctx, url, authHeader)
}
