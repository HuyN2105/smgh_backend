//
// Created by HuyN on 2026/11/12.
// Description: Cung cấp các endpoint HTTP REST phục vụ truy vấn dữ liệu lịch sử cảm biến cho biểu đồ
// và đăng ký mới thiết bị kèm cấp phát JWT token.
//

package handler

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"CentralServer/internal/auth"
	"CentralServer/internal/store"
	"CentralServer/utils"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type telemetryHistory interface {
	GetRecentByDevice(ctx context.Context, deviceID string, limit int64) ([]bson.M, error)
	GetWindowByDevice(ctx context.Context, deviceID string, from, to time.Time) (store.TelemetryWindow, error)
}

type RestHandler struct {
	telemetryRepo   telemetryHistory
	deviceRepo      *store.DeviceRepo
	tokens          *auth.TokenValidator
	registrationKey string
}

func NewRestHandler(tRepo telemetryHistory, dRepo *store.DeviceRepo, tokens *auth.TokenValidator, registrationKey string) *RestHandler {
	return &RestHandler{
		telemetryRepo:   tRepo,
		deviceRepo:      dRepo,
		tokens:          tokens,
		registrationKey: registrationKey,
	}
}

func (h *RestHandler) ListDevices(w http.ResponseWriter, r *http.Request) {
	logger := utils.Logger{}.With("request_id", w.Header().Get("X-Request-ID"))
	devices, err := h.deviceRepo.ListDevices(r.Context())
	if err != nil {
		logger.WithError(err).Error("device_list", "Không thể đọc danh sách thiết bị từ MongoDB", "stage", "mongo_read", "status", 500)
		http.Error(w, "Không thể tải danh sách thiết bị", http.StatusInternalServerError)
		return
	}
	type deviceItem struct {
		DeviceID string `json:"device_id"`
	}
	items := make([]deviceItem, 0, len(devices))
	for _, device := range devices {
		items = append(items, deviceItem{DeviceID: device.ID})
	}
	w.Header().Set("Content-Type", "application/json")
	logger.Debug("device_list", "Đã tải danh sách thiết bị", "stage", "mongo_read", "count", len(items))
	if err := json.NewEncoder(w).Encode(items); err != nil {
		logger.WithError(err).Warn("device_list", "Không thể gửi danh sách thiết bị", "stage", "response_write")
	}
}

// GetRecentTelemetry trả về dữ liệu lịch sử cho biểu đồ Next.js
func (h *RestHandler) GetRecentTelemetry(w http.ResponseWriter, r *http.Request) {
	logger := utils.Logger{}.With("request_id", w.Header().Get("X-Request-ID"))
	query := r.URL.Query()
	deviceID := strings.TrimSpace(query.Get("device_id"))
	if deviceID == "" || deviceID == "all" {
		logger.Warn("telemetry_history", "Yêu cầu lịch sử thiếu device_id hợp lệ", "stage", "validate", "status", 400, "reason", "invalid_device_id")
		http.Error(w, "Cần cung cấp device_id của một thiết bị", http.StatusBadRequest)
		return
	}
	if period := query.Get("range"); period != "" {
		h.getTelemetryWindow(w, r, deviceID, period)
		return
	}

	limit := int64(50)
	if lStr := r.URL.Query().Get("limit"); lStr != "" {
		if parsed, err := strconv.ParseInt(lStr, 10, 64); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	data, err := h.telemetryRepo.GetRecentByDevice(r.Context(), deviceID, limit)
	if err != nil {
		logger.WithError(err).Error("telemetry_history", "Không thể đọc các bản đo gần nhất từ MongoDB", "stage", "mongo_read", "status", 500, "device_id", deviceID, "limit", limit)
		http.Error(w, "Lỗi truy vấn dữ liệu", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	logger.Debug("telemetry_history", "Đã đọc các bản đo gần nhất", "stage", "mongo_read", "device_id", deviceID, "count", len(data))
	if err := json.NewEncoder(w).Encode(data); err != nil {
		logger.WithError(err).Warn("telemetry_history", "Không thể gửi các bản đo gần nhất", "stage", "response_write", "device_id", deviceID)
	}
}

func (h *RestHandler) getTelemetryWindow(w http.ResponseWriter, r *http.Request, deviceID, period string) {
	logger := utils.Logger{}.With("request_id", w.Header().Get("X-Request-ID"))
	var duration, bucket time.Duration
	switch period {
	case "1h":
		duration, bucket = time.Hour, time.Minute
	case "1d":
		duration, bucket = 24*time.Hour, 5*time.Minute
	case "1w":
		duration, bucket = 7*24*time.Hour, 30*time.Minute
	case "1m":
		duration, bucket = 30*24*time.Hour, 2*time.Hour
	default:
		logger.Warn("telemetry_history", "Khoảng thời gian truy vấn lịch sử không hợp lệ", "stage", "validate", "status", 400, "reason", "invalid_range")
		http.Error(w, "range phải là 1h, 1d, 1w hoặc 1m", http.StatusBadRequest)
		return
	}

	to := time.Now().UTC().Truncate(time.Second)
	from := to.Add(-duration)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	window, err := h.telemetryRepo.GetWindowByDevice(ctx, deviceID, from, to)
	if err != nil {
		logger.WithError(err).Error("telemetry_history", "Không thể truy vấn lịch sử bản đo theo khoảng thời gian", "stage", "mongo_read", "status", 500, "device_id", deviceID, "range", period)
		http.Error(w, "Lỗi truy vấn dữ liệu", http.StatusInternalServerError)
		return
	}

	response := struct {
		From          time.Time `json:"from"`
		To            time.Time `json:"to"`
		BucketSeconds int       `json:"bucket_seconds"`
		store.TelemetryWindow
	}{from, to, int(bucket / time.Second), window}
	w.Header().Set("Content-Type", "application/json")
	logger.Debug("telemetry_history", "Đã đọc lịch sử bản đo theo khoảng thời gian", "stage", "mongo_read", "device_id", deviceID, "range", period, "total", window.Total, "count", len(window.Readings))
	if err := json.NewEncoder(w).Encode(response); err != nil {
		logger.WithError(err).Warn("telemetry_history", "Không thể gửi lịch sử bản đo", "stage", "response_write")
	}
}

var deviceIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func (h *RestHandler) RegisterDevice(w http.ResponseWriter, r *http.Request) {
	logger := utils.Logger{}.With("request_id", w.Header().Get("X-Request-ID"))
	w.Header().Set("Cache-Control", "no-store")
	if h.registrationKey == "" {
		logger.Warn("device_register", "Chưa bật chức năng đăng ký thiết bị", "stage", "auth", "status", 503, "reason", "registration_disabled")
		http.Error(w, "Device registration is disabled", http.StatusServiceUnavailable)
		return
	}
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	got := sha256.Sum256([]byte(strings.TrimSpace(key)))
	want := sha256.Sum256([]byte(h.registrationKey))
	if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		logger.Warn("device_register", "Khóa đăng ký thiết bị không hợp lệ", "stage", "auth", "status", 401, "reason", "invalid_registration_key")
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		DeviceID string `json:"device_id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF {
		logger.Warn("device_register", "Dữ liệu đăng ký thiết bị không phải JSON hợp lệ", "stage", "validate", "status", 400, "reason", "invalid_json")
		http.Error(w, "Dữ liệu JSON không hợp lệ", http.StatusBadRequest)
		return
	}
	req.DeviceID = strings.TrimSpace(req.DeviceID)
	if req.DeviceID == "all" || !deviceIDPattern.MatchString(req.DeviceID) {
		logger.Warn("device_register", "ID đăng ký thiết bị không hợp lệ", "stage", "validate", "status", 400, "reason", "invalid_device_id")
		http.Error(w, "device_id không hợp lệ", http.StatusBadRequest)
		return
	}

	token, err := h.tokens.IssueDeviceToken(req.DeviceID)
	if err != nil {
		logger.WithError(err).Error("device_register", "Không thể cấp JWT cho thiết bị", "stage", "sign", "status", 500, "device_id", req.DeviceID)
		http.Error(w, "Không thể cấp JWT", http.StatusInternalServerError)
		return
	}
	created, err := h.deviceRepo.EnsureDevice(r.Context(), req.DeviceID)
	if err != nil {
		logger.WithError(err).Error("device_register", "Không thể lưu thiết bị vào MongoDB", "stage", "mongo_write", "status", 500, "device_id", req.DeviceID)
		http.Error(w, "Không thể lưu thiết bị", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{
		"device_id": req.DeviceID,
		"token":     token,
	}); err != nil {
		logger.WithError(err).Warn("device_register", "Không thể gửi phản hồi đăng ký thiết bị", "stage", "response_write", "device_id", req.DeviceID)
		return
	}
	logger.Info("device_register", "Đã cấp JWT cho thiết bị", "stage", "complete", "status", status, "device_id", req.DeviceID, "created", created)
}
