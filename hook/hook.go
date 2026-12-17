package hook

import (
	"io"
	"runtime"

	nested "github.com/antonfisher/nested-logrus-formatter"
	"github.com/sirupsen/logrus"
)

// New 用来创建一个个性化 *logrus.Logger，可添加自定义 Hook。
func New(hooks ...logrus.Hook) *logrus.Logger {
	logger := &logrus.Logger{
		Out:   io.Discard,
		Hooks: make(logrus.LevelHooks),
		Formatter: &nested.Formatter{
			TimestampFormat:       "2006-01-02 15:04:05",
			NoColors:              true,
			ShowFullLevel:         true,
			CustomCallerFormatter: func(*runtime.Frame) string { return "" },
		},
		ReportCaller: true,
		Level:        logrus.TraceLevel,
	}
	for _, hook := range hooks {
		logger.AddHook(hook)
	}
	return logger
}
