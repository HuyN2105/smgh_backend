//
// Description: Kiểm thử trạng thái HTTP, nội dung phản hồi và Cache-Control của endpoint
// /health cho hai phương thức GET và HEAD.
//

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthForUptimeMonitor(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", health)

	for _, check := range []struct {
		method string
		body   string
	}{
		{http.MethodGet, "{\"status\":\"ok\"}\n"},
		{http.MethodHead, ""},
	} {
		response := httptest.NewRecorder()
		enableCORS(mux).ServeHTTP(response, httptest.NewRequest(check.method, "/health", nil))
		if response.Code != http.StatusOK || response.Body.String() != check.body || response.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s /health: status=%d body=%q cache-control=%q", check.method, response.Code, response.Body.String(), response.Header().Get("Cache-Control"))
		}
	}
}
