//
// Description: Kiểm thử cách phân biệt lỗi xác thực, chuyển tiếp ảnh đến AI Server,
// phát thông báo cho Dashboard và đọc lại kết quả khi AI Server không khả dụng.
//

package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"CentralServer/internal/auth"
	"CentralServer/internal/store"
	"CentralServer/internal/upstream"

	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestImageUploadLogsUnauthorizedSource(t *testing.T) {
	logFile, err := os.Create(filepath.Join(t.TempDir(), "image-upload.log"))
	if err != nil {
		t.Fatal(err)
	}
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logFile, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
		_ = logFile.Close()
	})

	const upstreamBody = `{"error":"private upstream details"}`
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, upstreamBody)
	}))
	defer ai.Close()

	secret := []byte("image-auth-test-secret")
	validator := auth.NewTokenValidator(secret)
	validToken, err := validator.IssueDeviceToken("esp32_cam_01")
	if err != nil {
		t.Fatal(err)
	}
	wrongToken, err := auth.NewTokenValidator([]byte("different-secret")).IssueDeviceToken("esp32_cam_01")
	if err != nil {
		t.Fatal(err)
	}
	expiredToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"device_id": "esp32_cam_01",
		"exp":       time.Now().Add(-time.Hour).Unix(),
	}).SignedString(secret)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewImageHandler(upstream.NewAIClient(ai.URL), validator, nil, nil)
	loggedHandler := LogREST("/api/v1/devices/image", handler)

	for _, test := range []struct {
		name    string
		token   string
		wantLog string
	}{
		{"missing JWT", "", "stage=central_auth status=401 reason=missing_token"},
		{"wrong signature", wrongToken, "stage=central_auth status=401 reason=invalid_signature_or_algorithm"},
		{"expired JWT", expiredToken, "stage=central_auth status=401 reason=expired_token"},
		{"AI rejects valid JWT", validToken, "stage=ai_response upstream_status=401"},
	} {
		t.Run(test.name, func(t *testing.T) {
			offset, err := logFile.Seek(0, io.SeekCurrent)
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "/api/v1/devices/image?token=private_query", strings.NewReader("private image content"))
			if test.token != "" {
				request.Header.Set("Authorization", "Bearer "+test.token)
			}
			response := httptest.NewRecorder()
			loggedHandler.ServeHTTP(response, request)
			requestID := response.Header().Get("X-Request-ID")
			if response.Code != http.StatusUnauthorized || requestID == "" {
				t.Fatalf("status = %d, request ID = %q", response.Code, requestID)
			}
			logs, err := os.ReadFile(logFile.Name())
			if err != nil {
				t.Fatal(err)
			}
			output := string(logs[offset:])
			if !strings.Contains(output, test.wantLog) ||
				!strings.Contains(output, "event=http") ||
				!strings.Contains(output, "event=image_ingest") ||
				strings.Count(output, "request_id="+requestID) < 2 {
				t.Fatalf("unexpected diagnostic log: %q", output)
			}
			for _, sensitive := range []string{validToken, wrongToken, expiredToken, string(secret), "private_query", "private upstream details", "private image content"} {
				if strings.Contains(output, sensitive) {
					t.Fatal("diagnostic log contains sensitive data")
				}
			}
		})
	}
}

type testImageAnalyses struct {
	latest map[string][]byte
}

func (s testImageAnalyses) SaveLatest(_ context.Context, analysis store.ImageAnalysis) error {
	document, err := bson.Marshal(analysis)
	if err != nil {
		return err
	}
	s.latest[analysis.DeviceID] = document
	return nil
}

func (s testImageAnalyses) GetLatest(_ context.Context, id string) (*store.ImageAnalysis, error) {
	document, ok := s.latest[id]
	if !ok {
		return nil, nil
	}
	var analysis store.ImageAnalysis
	if err := bson.Unmarshal(document, &analysis); err != nil {
		return nil, err
	}
	return &analysis, nil
}

func TestImageHandlerForwardsAndPublishesAnalysis(t *testing.T) {
	const aiResponse = `{
		"image_id": "camera_01_sample",
		"device_id": "camera_01",
		"timestamp": "2026-12-02 12:00:00",
		"status": "DISEASE_DETECTED",
		"message": "Leaf Septoria",
		"diseases": ["Leaf_Septoria"],
		"image_width": 640,
		"image_height": 480,
		"detections": [{
			"class_id": 4,
			"disease_name": "Leaf_Septoria",
			"confidence": 0.7215,
			"is_healthy": false,
			"bbox": [160, 120, 320, 240],
			"bbox_norm": [0.25, 0.25, 0.5, 0.5],
			"crop_image_base64": "/9j/AA==",
			"crop_bbox_norm": [0.1, 0.1, 0.9, 0.9],
			"disease_info": {
				"display_name_vi": "Bệnh đốm lá Septoria",
				"part": "Lá",
				"is_healthy": false,
				"severity": "Cảnh báo",
				"cause": "Nấm Septoria lycopersici",
				"symptoms": "Đốm nhỏ có viền nâu",
				"recommendation": "Tỉa bỏ lá già"
			}
		}],
		"bbox_image_base64": "/9j/2Q=="
	}`
	secret := []byte("image-handler-test")
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"device_id": "camera_01",
		"exp":       time.Now().Add(time.Hour).Unix(),
	}).SignedString(secret)
	if err != nil {
		t.Fatal(err)
	}
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/predict/image" {
			t.Errorf("unexpected AI request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("ngrok-skip-browser-warning") != "true" || r.Header.Get("Content-Type") != "image/jpeg" {
			t.Error("required headers were not forwarded")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "jpeg payload" {
			t.Errorf("unexpected upload body: %q, error: %v", body, err)
		}
		_, _ = io.WriteString(w, aiResponse)
	}))
	defer ai.Close()

	var event imageAnalysisEvent
	publish := func(data any) { event = data.(imageAnalysisEvent) }
	analyses := testImageAnalyses{latest: make(map[string][]byte)}
	handler := NewImageHandler(upstream.NewAIClient(ai.URL+"/"), auth.NewTokenValidator(secret), analyses, publish)
	getLatest := func(handler *ImageHandler) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/devices/camera_01/image/latest", nil)
		req.SetPathValue("device_id", "camera_01")
		recorder := httptest.NewRecorder()
		handler.GetLatest(recorder, req)
		return recorder
	}
	if response := getLatest(handler); response.Code != http.StatusNoContent {
		t.Fatalf("expected empty camera to return 204, got %d", response.Code)
	}
	request := func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/devices/image", strings.NewReader("jpeg payload"))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "image/jpeg")
		return req
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request())

	if response.Code != http.StatusOK || response.Body.String() != aiResponse {
		t.Fatalf("unexpected device response: %d %s", response.Code, response.Body)
	}
	if event.Type != "image_analysis" || event.DeviceID != "camera_01" {
		t.Fatalf("unexpected dashboard event: %+v", event)
	}

	event = imageAnalysisEvent{}
	ai.Close()
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request())
	if response.Code != http.StatusBadGateway || event.Type != "" {
		t.Fatalf("unreachable AI produced status %d and event %+v", response.Code, event)
	}

	handler = NewImageHandler(nil, auth.NewTokenValidator(secret), analyses, publish)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request())
	if response.Code != http.StatusServiceUnavailable || event.Type != "" {
		t.Fatalf("disabled AI produced status %d and event %+v", response.Code, event)
	}
	response = getLatest(handler)
	var expected, result map[string]any
	if err := json.Unmarshal([]byte(aiResponse), &expected); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil {
		t.Fatalf("latest analysis unavailable with AI disabled: %d %s", response.Code, response.Body)
	}
	if !reflect.DeepEqual(result, expected) {
		t.Fatalf("latest analysis lost image or diagnostic fields: %+v", result)
	}
}
