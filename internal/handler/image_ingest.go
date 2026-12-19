//
// Created by HuyN on 2026/10/17.
// Description: Tiếp nhận luồng dữ liệu hình ảnh cây trồng từ thiết bị qua HTTP POST, kiểm soát giới hạn dung lượng
// và chuyển tiếp trực tiếp sang AI Server thông qua upstream client.
//

package handler

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"CentralServer/internal/auth"
	"CentralServer/internal/store"
	"CentralServer/internal/upstream"
	"CentralServer/utils"
)

const (
	maxImageUpload = 15 << 20
	maxAIResponse  = 8 << 20
)

type imageAnalysisEvent struct {
	Type     string `json:"type"`
	DeviceID string `json:"device_id"`
}

type imageAnalysisStore interface {
	SaveLatest(context.Context, store.ImageAnalysis) error
	GetLatest(context.Context, string) (*store.ImageAnalysis, error)
}

type ImageHandler struct {
	ai        *upstream.AIClient
	validator *auth.TokenValidator
	analyses  imageAnalysisStore
	broadcast func(any)
}

func NewImageHandler(ai *upstream.AIClient, validator *auth.TokenValidator, analyses imageAnalysisStore, broadcast func(any)) *ImageHandler {
	return &ImageHandler{
		ai:        ai,
		validator: validator,
		analyses:  analyses,
		broadcast: broadcast,
	}
}

func (h *ImageHandler) GetLatest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	deviceID := r.PathValue("device_id")
	logger := utils.Logger{}.With("request_id", w.Header().Get("X-Request-ID"), "device_id", deviceID)
	result, err := h.analyses.GetLatest(r.Context(), deviceID)
	if err != nil {
		logger.WithError(err).Error("image_latest", "Không thể đọc kết quả ảnh từ MongoDB", "stage", "mongo_read", "status", 503)
		http.Error(w, "Image analysis storage is unavailable", http.StatusServiceUnavailable)
		return
	}
	if result == nil {
		logger.Debug("image_latest", "Camera chưa có kết quả phân tích", "stage", "mongo_read", "found", false)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	logger.Debug("image_latest", "Đã đọc kết quả ảnh mới nhất từ MongoDB", "stage", "mongo_read", "found", true)
	if err := json.NewEncoder(w).Encode(result); err != nil {
		logger.WithError(err).Warn("image_latest", "Không thể gửi kết quả ảnh cho dashboard", "stage", "response_write")
	}
}

func (h *ImageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	requestID := w.Header().Get("X-Request-ID")
	if requestID == "" {
		requestID = rand.Text()
		w.Header().Set("X-Request-ID", requestID)
	}
	w.Header().Set("Cache-Control", "no-store")
	logger := utils.Logger{}.With("request_id", requestID)

	authorization := r.Header.Get("Authorization")
	claims, err := h.validator.ParseAndValidate(authorization)
	if err != nil {
		logger.Warn("image_ingest", "Central Server từ chối JWT của camera", "stage", "central_auth", "status", http.StatusUnauthorized, "reason", err.Error())
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	logger = logger.With("device_id", claims.DeviceID)
	token := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(authorization), "Bearer "))
	if h.ai == nil {
		logger.Warn("image_ingest", "Không thể phân tích ảnh vì thiếu AI_SERVER_URL", "stage", "ai_config", "status", http.StatusServiceUnavailable, "reason", "ai_not_configured")
		http.Error(w, "Image analysis is offline", http.StatusServiceUnavailable)
		return
	}

	if r.ContentLength > maxImageUpload {
		logger.Warn("image_ingest", "Từ chối ảnh vượt giới hạn dung lượng", "stage", "upload", "status", http.StatusRequestEntityTooLarge, "reason", "image_too_large", "content_length", r.ContentLength)
		http.Error(w, "Image upload is too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImageUpload)
	logger.Debug("image_ingest", "Đang chuyển ảnh camera tới AI Server", "stage", "ai_request", "content_length", r.ContentLength)
	aiStarted := time.Now()
	resp, err := h.ai.ForwardImageStream(r, token)
	if err != nil {
		var sizeErr *http.MaxBytesError
		if errors.As(err, &sizeErr) {
			logger.Warn("image_ingest", "Từ chối ảnh vượt giới hạn trong khi đọc dữ liệu", "stage", "upload", "status", http.StatusRequestEntityTooLarge, "reason", "image_too_large")
			http.Error(w, "Image upload is too large", http.StatusRequestEntityTooLarge)
			return
		}
		writeAIError(w, logger, "ai_request", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		message := "AI Server trả về mã HTTP ngoài dự kiến"
		if resp.StatusCode == http.StatusUnauthorized {
			message = "AI Server từ chối JWT của camera"
		}
		logger.Warn("image_ingest", message, "stage", "ai_response", "upstream_status", resp.StatusCode,
			"ai_duration_ms", time.Since(aiStarted).Milliseconds())
	}
	if resp.StatusCode != http.StatusOK && (resp.StatusCode < 400 || resp.StatusCode >= 500) {
		http.Error(w, "Unexpected AI server response", http.StatusBadGateway)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAIResponse+1))
	if err != nil {
		writeAIError(w, logger, "ai_response_body", err)
		return
	}
	switch {
	case len(body) > maxAIResponse:
		logger.Warn("image_ingest", "Phản hồi AI vượt giới hạn dung lượng", "stage", "ai_response_body", "status", http.StatusBadGateway,
			"upstream_status", resp.StatusCode, "reason", "ai_response_too_large", "limit_bytes", maxAIResponse)
		http.Error(w, "Invalid AI server response", http.StatusBadGateway)
		return
	case !json.Valid(body):
		logger.Warn("image_ingest", "Phản hồi AI không phải JSON hợp lệ", "stage", "ai_response_body", "status", http.StatusBadGateway,
			"upstream_status", resp.StatusCode, "reason", "invalid_ai_json")
		http.Error(w, "Invalid AI server response", http.StatusBadGateway)
		return
	}

	if resp.StatusCode == http.StatusOK {
		aiDuration := time.Since(aiStarted).Milliseconds()
		logger.Debug("image_ingest", "Đã nhận phản hồi từ AI Server", "stage", "ai_response", "upstream_status", resp.StatusCode,
			"response_bytes", len(body), "ai_duration_ms", aiDuration)
		var result store.ImageAnalysis
		if err := json.Unmarshal(body, &result); err != nil || result.BBoxImageBase64 == "" {
			logger.Warn("image_ingest", "Kết quả AI thiếu ảnh đánh dấu hoặc sai định dạng", "stage", "ai_result", "status", http.StatusBadGateway, "reason", "invalid_image_result")
			http.Error(w, "Invalid AI image result", http.StatusBadGateway)
			return
		}
		result.DeviceID = claims.DeviceID
		if err := h.analyses.SaveLatest(r.Context(), result); err != nil {
			logger.WithError(err).Error("image_ingest", "Không thể lưu kết quả phân tích ảnh vào MongoDB", "stage", "mongo_save", "status", http.StatusServiceUnavailable)
			http.Error(w, "Image analysis storage is unavailable", http.StatusServiceUnavailable)
			return
		}
		h.broadcast(imageAnalysisEvent{Type: "image_analysis", DeviceID: result.DeviceID})
		logger.Info("image_ingest", "Đã lưu kết quả AI và xếp thông báo cho dashboard", "stage", "mongo_save", "outcome", "stored",
			"ai_duration_ms", aiDuration, "detections", len(result.Detections), "dashboard_event", "queued")
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	if _, err := w.Write(body); err != nil {
		logger.WithError(err).Warn("image_ingest", "Không thể gửi phản hồi phân tích cho camera", "stage", "response_write", "status", resp.StatusCode)
		return
	}
	logger.Debug("image_ingest", "Đã gửi phản hồi phân tích cho camera", "stage", "complete", "status", resp.StatusCode, "response_bytes", len(body))
}

func writeAIError(w http.ResponseWriter, logger utils.Logger, stage string, err error) {
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		logger.WithError(err).Warn("image_ingest", "AI Server quá thời gian phản hồi", "stage", stage, "status", http.StatusGatewayTimeout, "reason", "ai_timeout")
		http.Error(w, "AI server timed out", http.StatusGatewayTimeout)
		return
	}
	logger.WithError(err).Warn("image_ingest", "Không thể nhận phản hồi từ AI Server", "stage", stage, "status", http.StatusBadGateway, "reason", "ai_request_failed")
	http.Error(w, "AI server unreachable", http.StatusBadGateway)
}
