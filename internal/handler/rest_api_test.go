//
// Description: Kiểm thử việc từ chối truy vấn lịch sử thiếu ID thiết bị hoặc dùng ID all,
// cùng các trường hợp đăng ký thiếu khóa quản trị hoặc dùng ID dành riêng.
//

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"CentralServer/internal/auth"
	"CentralServer/internal/telemetry"

	"go.mongodb.org/mongo-driver/v2/bson"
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

type testTelemetryHistory struct {
	deviceID string
	limit    int64
	duration time.Duration
	bucket   time.Duration
}

func (s *testTelemetryHistory) GetRecentByDevice(_ context.Context, deviceID string, limit int64) ([]bson.M, error) {
	s.deviceID, s.limit = deviceID, limit
	return []bson.M{}, nil
}

func (s *testTelemetryHistory) GetWindowByDevice(_ context.Context, deviceID string, from, to time.Time, bucket time.Duration) ([]telemetry.SensorReading, error) {
	s.deviceID, s.duration, s.bucket = deviceID, to.Sub(from), bucket
	return []telemetry.SensorReading{}, nil
}

func TestGetTelemetryWindow(t *testing.T) {
	for _, tt := range []struct {
		period   string
		duration time.Duration
		bucket   time.Duration
	}{
		{"1h", time.Hour, time.Minute},
		{"1d", 24 * time.Hour, 5 * time.Minute},
		{"1w", 7 * 24 * time.Hour, 30 * time.Minute},
		{"1m", 30 * 24 * time.Hour, 2 * time.Hour},
	} {
		t.Run(tt.period, func(t *testing.T) {
			history := &testTelemetryHistory{}
			handler := NewRestHandler(history, nil, nil, "")
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/api/v1/telemetry/recent?device_id=esp8266&range="+tt.period, nil)
			handler.GetRecentTelemetry(response, request)
			if response.Code != http.StatusOK || history.deviceID != "esp8266" || history.duration != tt.duration || history.bucket != tt.bucket {
				t.Fatalf("status = %d, query = %+v", response.Code, history)
			}
			var body struct {
				From          time.Time                 `json:"from"`
				To            time.Time                 `json:"to"`
				BucketSeconds int                       `json:"bucket_seconds"`
				Readings      []telemetry.SensorReading `json:"readings"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.To.Sub(body.From) != tt.duration ||
				body.BucketSeconds != int(tt.bucket/time.Second) || body.Readings == nil || len(body.Readings) != 0 {
				t.Fatalf("unexpected chart response: %s (%v)", response.Body.String(), err)
			}
		})
	}
}

func TestTelemetryRangeKeepsRecentAPICompatible(t *testing.T) {
	history := &testTelemetryHistory{}
	handler := NewRestHandler(history, nil, nil, "")
	response := httptest.NewRecorder()
	handler.GetRecentTelemetry(response, httptest.NewRequest(http.MethodGet, "/api/v1/telemetry/recent?device_id=esp8266&limit=60", nil))
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "[]" || history.limit != 60 {
		t.Fatalf("unexpected recent response: %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	handler.GetRecentTelemetry(response, httptest.NewRequest(http.MethodGet, "/api/v1/telemetry/recent?device_id=esp8266&range=2d", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unsupported range returned status %d", response.Code)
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
