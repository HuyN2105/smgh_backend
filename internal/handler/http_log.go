// Description: Ghi log yêu cầu REST, thời gian xử lý và kết quả gửi phản hồi.

package handler

import (
	"crypto/rand"
	"net/http"
	"time"

	"CentralServer/utils"
)

type loggedResponse struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *loggedResponse) WriteHeader(status int) {
	if status >= 200 && w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *loggedResponse) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(body)
	w.bytes += n
	return n, err
}

func (w *loggedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// LogREST wraps ordinary HTTP handlers. WebSocket handlers log their connection lifecycle separately.
func LogREST(route string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := rand.Text()
		started := time.Now()
		w.Header().Set("X-Request-ID", requestID)
		response := &loggedResponse{ResponseWriter: w}
		next.ServeHTTP(response, r)
		status := response.status
		if status == 0 {
			status = http.StatusOK
		}
		if r.Method == http.MethodHead {
			response.bytes = 0
		}
		fields := []any{"stage", "response", "request_id", requestID, "method", r.Method,
			"route", route, "status", status, "status_text", http.StatusText(status),
			"response_bytes", response.bytes, "duration_ms", time.Since(started).Milliseconds()}
		logger := utils.Logger{}
		switch {
		case status >= 500:
			logger.Error("http", "Yêu cầu HTTP thất bại ở máy chủ", fields...)
		case status >= 400:
			logger.Warn("http", "Yêu cầu HTTP trả mã lỗi 4xx", fields...)
		case route == "/health":
			logger.Debug("http", "Kiểm tra sức khỏe HTTP thành công", fields...)
		default:
			logger.Info("http", "Đã xử lý yêu cầu HTTP", fields...)
		}
	})
}
