//
// Description: Kiểm thử việc từ chối truy vấn lịch sử thiếu ID thiết bị hoặc dùng ID all,
// cùng các trường hợp đăng ký thiếu khóa quản trị hoặc dùng ID dành riêng.
//

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"CentralServer/internal/auth"
)

func TestGetRecentTelemetryRequiresSingleDevice(t *testing.T) {
	handler := NewRestHandler(nil, nil, nil, "")
	for _, query := range []string{"", "?device_id=all"} {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/telemetry/recent"+query, nil)
		response := httptest.NewRecorder()
		handler.GetRecentTelemetry(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("query %q: got status %d, want 400", query, response.Code)
		}
	}
}

func TestRegisterDeviceRequiresOperatorKey(t *testing.T) {
	tokens := auth.NewTokenValidator([]byte("test-device-signing-key"))
	deviceJWT, err := tokens.IssueDeviceToken("esp8266")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name          string
		configuredKey string
		authorization string
		deviceID      string
		want          int
	}{
		{"disabled", "", "", "esp8266", http.StatusServiceUnavailable},
		{"anonymous", "registration-key", "", "esp8266", http.StatusUnauthorized},
		{"device JWT", "registration-key", "Bearer " + deviceJWT, "esp8266", http.StatusUnauthorized},
		{"reserved device ID", "registration-key", "Bearer registration-key", "all", http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := NewRestHandler(nil, nil, tokens, tt.configuredKey)
			request := httptest.NewRequest(http.MethodPost, "/api/v1/devices/register", strings.NewReader(`{"device_id":"`+tt.deviceID+`"}`))
			request.Header.Set("Authorization", tt.authorization)
			response := httptest.NewRecorder()
			handler.RegisterDevice(response, request)
			if response.Code != tt.want {
				t.Fatalf("status = %d, want %d", response.Code, tt.want)
			}
		})
	}
}
