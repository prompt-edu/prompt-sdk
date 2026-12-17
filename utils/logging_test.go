package utils

import (
	"bytes"
	"encoding/json"
	"testing"

	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestInitLoggingWritesJSONWithTheServiceName(t *testing.T) {
	previousOut, previousFormatter, previousHooks := log.StandardLogger().Out, log.StandardLogger().Formatter, log.StandardLogger().ReplaceHooks(make(log.LevelHooks))
	t.Cleanup(func() {
		log.SetOutput(previousOut)
		log.SetFormatter(previousFormatter)
		log.StandardLogger().ReplaceHooks(previousHooks)
	})
	var out bytes.Buffer
	log.SetOutput(&out)

	t.Setenv("LOG_FORMAT", "json")
	InitLogging("assessment")
	log.WithField("status", 500).Error("request failed")

	var line map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &line))
	require.Equal(t, "assessment", line["service"])
	require.Equal(t, "error", line["level"])
	require.Equal(t, "request failed", line["msg"])
	require.EqualValues(t, 500, line["status"])
}
