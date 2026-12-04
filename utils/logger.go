// Description: Ghi log có cấu trúc ra stdout để theo dõi CentralServer trên Render.

package utils

import (
	"log/slog"
	"os"
	"strings"
)

// ConfigureLogging sets the minimum log level. INFO is the default.
func ConfigureLogging() {
	level := slog.LevelInfo
	if strings.EqualFold(strings.TrimSpace(os.Getenv("LOG_LEVEL")), "debug") {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})))
}

// Logger giữ API hiện có và hỗ trợ các trường log bổ sung.
type Logger struct{ logger *slog.Logger }

func (l Logger) backend() *slog.Logger {
	if l.logger != nil {
		return l.logger
	}
	return slog.Default()
}

func (l Logger) With(fields ...any) Logger         { return Logger{logger: l.backend().With(fields...)} }
func (l Logger) Info(event string, fields ...any)  { l.backend().Info(event, fields...) }
func (l Logger) Error(event string, fields ...any) { l.backend().Error(event, fields...) }
func (l Logger) Warn(event string, fields ...any)  { l.backend().Warn(event, fields...) }
func (l Logger) Debug(event string, fields ...any) { l.backend().Debug(event, fields...) }
