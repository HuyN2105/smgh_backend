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
	"fmt"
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
		logger.Error("image_latest", "stage", "mongo_read", "status", 503, "error_type", fmt.Sprintf("%T", err))
		http.Error(w, "Image analysis storage is unavailable", http.StatusServiceUnavailable)
		return
	}
	if result == nil {
		logger.Info("image_latest", "stage", "mongo_read", "found", false)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	logger.Info("image_latest", "stage", "mongo_read", "found", true)
	if err := json.NewEncoder(w).Encode(result); err != nil {
		logger.Warn("image_latest", "stage", "response_write", "error_type", fmt.Sprintf("%T", err))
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
		logger.Warn("image_ingest", "stage", "central_auth", "status", http.StatusUnauthorized, "reason", err.Error())
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	logger = logger.With("device_id", claims.DeviceID)
	token := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(authorization), "Bearer "))
	if h.ai == nil {
		logger.Warn("image_ingest", "stage", "ai_config", "status", http.StatusServiceUnavailable, "reason", "ai_not_configured")
		http.Error(w, "Image analysis is offline", http.StatusServiceUnavailable)
		return
	}

	if r.ContentLength > maxImageUpload {
		logger.Warn("image_ingest", "stage", "upload", "status", http.StatusRequestEntityTooLarge, "reason", "image_too_large", "content_length", r.ContentLength)
		http.Error(w, "Image upload is too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImageUpload)
	logger.Info("image_ingest", "stage", "ai_request", "content_length", r.ContentLength)
	aiStarted := time.Now()
	resp, err := h.ai.ForwardImageStream(r, token)
	if err != nil {
		var sizeErr *http.MaxBytesError
		if errors.As(err, &sizeErr) {
			logger.Warn("image_ingest", "stage", "upload", "status", http.StatusRequestEntityTooLarge, "reason", "image_too_large")
			http.Error(w, "Image upload is too large", http.StatusRequestEntityTooLarge)
			return
		}
		writeAIError(w, logger, "ai_request", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		logger.Warn("image_ingest", "stage", "ai_response", "upstream_status", resp.StatusCode, "duration_ms", time.Since(aiStarted).Milliseconds())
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
	if len(body) > maxAIResponse || !json.Valid(body) {
		logger.Warn("image_ingest", "stage", "ai_response_body", "upstream_status", resp.StatusCode, "status", http.StatusBadGateway, "reason", "invalid_response_body")
		http.Error(w, "Invalid AI server response", http.StatusBadGateway)
		return
	}

	if resp.StatusCode == http.StatusOK {
		logger.Info("image_ingest", "stage", "ai_response", "upstream_status", resp.StatusCode, "response_bytes", len(body), "duration_ms", time.Since(aiStarted).Milliseconds())
		var result store.ImageAnalysis
		if err := json.Unmarshal(body, &result); err != nil || result.BBoxImageBase64 == "" {
			logger.Warn("image_ingest", "stage", "ai_result", "status", http.StatusBadGateway, "reason", "invalid_image_result")
			http.Error(w, "Invalid AI image result", http.StatusBadGateway)
			return
		}
		result.DeviceID = claims.DeviceID
		if err := h.analyses.SaveLatest(r.Context(), result); err != nil {
			logger.Error("image_ingest", "stage", "mongo_save", "status", http.StatusServiceUnavailable, "error_type", fmt.Sprintf("%T", err))
			http.Error(w, "Image analysis storage is unavailable", http.StatusServiceUnavailable)
			return
		}
		h.broadcast(imageAnalysisEvent{Type: "image_analysis", DeviceID: result.DeviceID})
		logger.Info("image_ingest", "stage", "mongo_save", "outcome", "stored", "detections", len(result.Detections), "dashboard_event", "queued")
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	if _, err := w.Write(body); err != nil {
		logger.Warn("image_ingest", "stage", "response_write", "status", resp.StatusCode, "error_type", fmt.Sprintf("%T", err))
		return
	}
	logger.Info("image_ingest", "stage", "complete", "status", resp.StatusCode, "response_bytes", len(body))
}

func writeAIError(w http.ResponseWriter, logger utils.Logger, stage string, err error) {
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		logger.Warn("image_ingest", "stage", stage, "status", http.StatusGatewayTimeout, "reason", "ai_timeout")
		http.Error(w, "AI server timed out", http.StatusGatewayTimeout)
		return
	}
	logger.Warn("image_ingest", "stage", stage, "status", http.StatusBadGateway, "reason", "ai_request_failed", "error_type", fmt.Sprintf("%T", err))
	http.Error(w, "AI server unreachable", http.StatusBadGateway)
}
