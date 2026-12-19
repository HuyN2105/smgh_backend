// Description: Ghi log có cấu trúc ra stdout để theo dõi CentralServer trên Render.

package utils

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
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

// Logger ghi thông điệp dễ đọc cùng mã sự kiện ổn định để lọc trên Render.
type Logger struct{ logger *slog.Logger }

func (l Logger) backend() *slog.Logger {
	if l.logger != nil {
		return l.logger
	}
	return slog.Default()
}

func (l Logger) With(fields ...any) Logger { return Logger{logger: l.backend().With(fields...)} }

func (l Logger) Info(event, message string, fields ...any) {
	l.write(slog.LevelInfo, event, message, fields)
}

func (l Logger) Error(event, message string, fields ...any) {
	l.write(slog.LevelError, event, message, fields)
}

func (l Logger) Warn(event, message string, fields ...any) {
	l.write(slog.LevelWarn, event, message, fields)
}

func (l Logger) Debug(event, message string, fields ...any) {
	l.write(slog.LevelDebug, event, message, fields)
}

func (l Logger) write(level slog.Level, event, message string, fields []any) {
	ctx := context.Background()
	backend := l.backend()
	if backend.Enabled(ctx, level) {
		backend.Log(ctx, level, message, append([]any{"event", event}, fields...)...)
	}
}

// WithError chỉ ghi loại lỗi và phân loại an toàn. Chuỗi lỗi từ thư viện
// có thể chứa URI, thông tin xác thực hoặc nội dung do client gửi.
func (l Logger) WithError(err error) Logger {
	var networkErr net.Error
	var dnsErr *net.DNSError
	var certificateErr x509.CertificateInvalidError
	var unknownAuthority x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	kind := "unknown"
	switch {
	case errors.Is(err, context.Canceled):
		kind = "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		kind = "timeout"
	case errors.Is(err, net.ErrClosed):
		kind = "connection_closed"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		kind = "unexpected_end_of_stream"
	case errors.As(err, &dnsErr):
		kind = "dns"
	case errors.As(err, &certificateErr), errors.As(err, &unknownAuthority), errors.As(err, &hostnameErr):
		kind = "tls_certificate"
	case errors.As(err, &networkErr) && networkErr.Timeout():
		kind = "timeout"
	case networkErr != nil:
		kind = "network"
	}
	result := l.With("error_type", fmt.Sprintf("%T", err), "error_kind", kind)
	var codedError interface{ ErrorCodes() []int }
	if errors.As(err, &codedError) {
		if codes := codedError.ErrorCodes(); len(codes) > 0 {
			return result.With("error_codes", codes)
		}
	}
	return result
}
