package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"CentralServer/internal/auth"
	"CentralServer/internal/store"
	"CentralServer/internal/upstream"

	"github.com/golang-jwt/jwt/v5"
)

type testImageAnalyses struct {
	latest map[string]store.ImageAnalysis
}

func (s testImageAnalyses) SaveLatest(_ context.Context, analysis store.ImageAnalysis) error {
	s.latest[analysis.DeviceID] = analysis
	return nil
}

func (s testImageAnalyses) GetLatest(_ context.Context, id string) (*store.ImageAnalysis, error) {
	analysis, ok := s.latest[id]
	if !ok {
		return nil, nil
	}
	return &analysis, nil
}

func TestImageHandlerForwardsAndPublishesAnalysis(t *testing.T) {
	const aiResponse = `{"image_id":"camera_01_sample","device_id":"camera_01","timestamp":"2026-12-02 12:00:00","status":"DISEASE_DETECTED","message":"Leaf Septoria","diseases":["Leaf_Septoria"],"detections":[{"class_id":4,"disease_name":"Leaf_Septoria","confidence":0.7215,"is_healthy":false,"bbox":[1,2,3,4]}],"bbox_image_base64":"/9j/2Q=="}`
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
	analyses := testImageAnalyses{latest: make(map[string]store.ImageAnalysis)}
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
	var result store.ImageAnalysis
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil {
		t.Fatalf("latest analysis unavailable with AI disabled: %d %s", response.Code, response.Body)
	}
	if result.DeviceID != "camera_01" || result.BBoxImageBase64 != "/9j/2Q==" ||
		len(result.Detections) != 1 || result.Detections[0].Confidence != 0.7215 {
		t.Fatalf("latest analysis lost image or diagnostic fields: %+v", result)
	}
}
