package utils

import (
	"strings"

	log "github.com/sirupsen/logrus"
)

// InitLogging makes the service log one JSON object per line and stamps each line with the
// service name, so a log system can filter and alert on fields. Set LOG_FORMAT=text for
// readable output during local development.
func InitLogging(serviceName string) {
	if strings.EqualFold(GetEnv("LOG_FORMAT", "json"), "text") {
		log.SetFormatter(&log.TextFormatter{FullTimestamp: true})
	} else {
		log.SetFormatter(&log.JSONFormatter{})
	}
	log.AddHook(serviceField(serviceName))
}

type serviceField string

func (serviceField) Levels() []log.Level { return log.AllLevels }

func (s serviceField) Fire(entry *log.Entry) error {
	entry.Data["service"] = string(s)
	return nil
}
