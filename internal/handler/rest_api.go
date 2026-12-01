//
// Created by HuyN on 2026/11/12.
// Description: Cung cấp các endpoint HTTP REST phục vụ truy vấn dữ liệu lịch sử cảm biến cho biểu đồ
// và đăng ký mới thiết bị kèm cấp phát JWT token.
//

package handler

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"CentralServer/internal/auth"
	"CentralServer/internal/store"
)

type RestHandler struct {
	telemetryRepo   *store.TelemetryRepo
	deviceRepo      *store.DeviceRepo
	tokens          *auth.TokenValidator
	registrationKey string
}

func NewRestHandler(tRepo *store.TelemetryRepo, dRepo *store.DeviceRepo, tokens *auth.TokenValidator, registrationKey string) *RestHandler {
	return &RestHandler{
		telemetryRepo:   tRepo,
		deviceRepo:      dRepo,
		tokens:          tokens,
		registrationKey: registrationKey,
	}
}

func (h *RestHandler) ListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := h.deviceRepo.ListDevices(r.Context())
	if err != nil {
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
	_ = json.NewEncoder(w).Encode(items)
}

// GetRecentTelemetry trả về dữ liệu lịch sử cho biểu đồ Next.js
func (h *RestHandler) GetRecentTelemetry(w http.ResponseWriter, r *http.Request) {
	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))
	if deviceID == "" || deviceID == "all" {
		http.Error(w, "Cần cung cấp device_id của một thiết bị", http.StatusBadRequest)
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
		http.Error(w, "Lỗi truy vấn dữ liệu", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

var deviceIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func (h *RestHandler) RegisterDevice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.registrationKey == "" {
		http.Error(w, "Device registration is disabled", http.StatusServiceUnavailable)
		return
	}
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	got := sha256.Sum256([]byte(strings.TrimSpace(key)))
	want := sha256.Sum256([]byte(h.registrationKey))
	if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		DeviceID string `json:"device_id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Dữ liệu JSON không hợp lệ", http.StatusBadRequest)
		return
	}
	req.DeviceID = strings.TrimSpace(req.DeviceID)
	if req.DeviceID == "all" || !deviceIDPattern.MatchString(req.DeviceID) {
		http.Error(w, "device_id không hợp lệ", http.StatusBadRequest)
		return
	}

	token, err := h.tokens.IssueDeviceToken(req.DeviceID)
	if err != nil {
		log.Printf("Issue device token: %v", err)
		http.Error(w, "Không thể cấp JWT", http.StatusInternalServerError)
		return
	}
	created, err := h.deviceRepo.EnsureDevice(r.Context(), req.DeviceID)
	if err != nil {
		log.Printf("Save registered device: %v", err)
		http.Error(w, "Không thể lưu thiết bị", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if created {
		w.WriteHeader(http.StatusCreated)
	}
	_ = json.NewEncoder(w).Encode(map[string]string{
		"device_id": req.DeviceID,
		"token":     token,
	})
}
