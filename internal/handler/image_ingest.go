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
	result, err := h.analyses.GetLatest(r.Context(), r.PathValue("device_id"))
	if err != nil {
		utils.Logger{}.Error(fmt.Sprintf("image analysis lookup failed device_id=%q error_type=%T", r.PathValue("device_id"), err))
		http.Error(w, "Image analysis storage is unavailable", http.StatusServiceUnavailable)
		return
	}
	if result == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(result); err != nil {
		utils.Logger{}.Warn(fmt.Sprintf("image analysis lookup stage=response_write device_id=%q error_type=%T", result.DeviceID, err))
	}
}

func (h *ImageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	requestID := rand.Text()
	w.Header().Set("X-Request-ID", requestID)
	w.Header().Set("Cache-Control", "no-store")
	logger := utils.Logger{}
	logContext := "request_id=" + requestID

	authorization := r.Header.Get("Authorization")
	claims, err := h.validator.ParseAndValidate(authorization)
	if err != nil {
		logger.Warn(fmt.Sprintf("%s stage=central_auth status=%d reason=%s", logContext, http.StatusUnauthorized, err.Error()))
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	logContext += fmt.Sprintf(" device_id=%q", claims.DeviceID)
	token := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(authorization), "Bearer "))
	if h.ai == nil {
		logger.Warn(fmt.Sprintf("%s stage=ai_config status=%d reason=ai_not_configured", logContext, http.StatusServiceUnavailable))
		http.Error(w, "Image analysis is offline", http.StatusServiceUnavailable)
		return
	}

	if r.ContentLength > maxImageUpload {
		logger.Warn(fmt.Sprintf("%s stage=upload status=%d reason=image_too_large content_length=%d", logContext, http.StatusRequestEntityTooLarge, r.ContentLength))
		http.Error(w, "Image upload is too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImageUpload)
	resp, err := h.ai.ForwardImageStream(r, token)
	if err != nil {
		var sizeErr *http.MaxBytesError
		if errors.As(err, &sizeErr) {
			logger.Warn(fmt.Sprintf("%s stage=upload status=%d reason=image_too_large", logContext, http.StatusRequestEntityTooLarge))
			http.Error(w, "Image upload is too large", http.StatusRequestEntityTooLarge)
			return
		}
		writeAIError(w, logContext, "ai_request", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		logger.Warn(fmt.Sprintf("%s stage=ai_response upstream_status=%d", logContext, resp.StatusCode))
	}
	if resp.StatusCode != http.StatusOK && (resp.StatusCode < 400 || resp.StatusCode >= 500) {
		http.Error(w, "Unexpected AI server response", http.StatusBadGateway)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAIResponse+1))
	if err != nil {
		writeAIError(w, logContext, "ai_response_body", err)
		return
	}
	if len(body) > maxAIResponse || !json.Valid(body) {
		logger.Warn(fmt.Sprintf("%s stage=ai_response_body upstream_status=%d status=%d reason=invalid_response_body", logContext, resp.StatusCode, http.StatusBadGateway))
		http.Error(w, "Invalid AI server response", http.StatusBadGateway)
		return
	}

	if resp.StatusCode == http.StatusOK {
		var result store.ImageAnalysis
		if err := json.Unmarshal(body, &result); err != nil || result.BBoxImageBase64 == "" {
			logger.Warn(fmt.Sprintf("%s stage=ai_result status=%d reason=invalid_image_result", logContext, http.StatusBadGateway))
			http.Error(w, "Invalid AI image result", http.StatusBadGateway)
			return
		}
		result.DeviceID = claims.DeviceID
		if err := h.analyses.SaveLatest(r.Context(), result); err != nil {
			logger.Error(fmt.Sprintf("%s stage=mongo_save status=%d error_type=%T", logContext, http.StatusServiceUnavailable, err))
			http.Error(w, "Image analysis storage is unavailable", http.StatusServiceUnavailable)
			return
		}
		h.broadcast(imageAnalysisEvent{Type: "image_analysis", DeviceID: result.DeviceID})
		logger.Info(fmt.Sprintf("%s stage=complete status=%d", logContext, http.StatusOK))
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	if _, err := w.Write(body); err != nil {
		logger.Warn(fmt.Sprintf("%s stage=response_write status=%d error_type=%T", logContext, resp.StatusCode, err))
	}
}

func writeAIError(w http.ResponseWriter, logContext, stage string, err error) {
	logger := utils.Logger{}
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		logger.Warn(fmt.Sprintf("%s stage=%s status=%d reason=ai_timeout", logContext, stage, http.StatusGatewayTimeout))
		http.Error(w, "AI server timed out", http.StatusGatewayTimeout)
		return
	}
	logger.Warn(fmt.Sprintf("%s stage=%s status=%d reason=ai_request_failed", logContext, stage, http.StatusBadGateway))
	http.Error(w, "AI server unreachable", http.StatusBadGateway)
}
