//
// Created by HuyN on 2026/10/17.
// Description: Tiếp nhận luồng dữ liệu hình ảnh cây trồng từ thiết bị qua HTTP POST, kiểm soát giới hạn dung lượng
// và chuyển tiếp trực tiếp sang AI Server thông qua upstream client.
//

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"

	"CentralServer/internal/auth"
	"CentralServer/internal/store"
	"CentralServer/internal/upstream"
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
		log.Printf("Read latest AI image analysis: %v", err)
		http.Error(w, "Image analysis storage is unavailable", http.StatusServiceUnavailable)
		return
	}
	if result == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (h *ImageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	authorization := r.Header.Get("Authorization")
	claims, err := h.validator.ParseAndValidate(authorization)
	if err != nil || claims.DeviceID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	token := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(authorization), "Bearer "))
	if h.ai == nil {
		http.Error(w, "Image analysis is offline", http.StatusServiceUnavailable)
		return
	}

	if r.ContentLength > maxImageUpload {
		http.Error(w, "Image upload is too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImageUpload)
	resp, err := h.ai.ForwardImageStream(r, token)
	if err != nil {
		var sizeErr *http.MaxBytesError
		if errors.As(err, &sizeErr) {
			http.Error(w, "Image upload is too large", http.StatusRequestEntityTooLarge)
			return
		}
		writeAIError(w, err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && (resp.StatusCode < 400 || resp.StatusCode >= 500) {
		http.Error(w, "Unexpected AI server response", http.StatusBadGateway)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAIResponse+1))
	if err != nil {
		writeAIError(w, err)
		return
	}
	if len(body) > maxAIResponse || !json.Valid(body) {
		http.Error(w, "Invalid AI server response", http.StatusBadGateway)
		return
	}

	if resp.StatusCode == http.StatusOK {
		var result store.ImageAnalysis
		if err := json.Unmarshal(body, &result); err != nil || result.BBoxImageBase64 == "" {
			http.Error(w, "Invalid AI image result", http.StatusBadGateway)
			return
		}
		result.DeviceID = claims.DeviceID
		if err := h.analyses.SaveLatest(r.Context(), result); err != nil {
			log.Printf("Save AI image analysis: %v", err)
			http.Error(w, "Image analysis storage is unavailable", http.StatusServiceUnavailable)
			return
		}
		h.broadcast(imageAnalysisEvent{Type: "image_analysis", DeviceID: result.DeviceID})
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}

func writeAIError(w http.ResponseWriter, err error) {
	log.Printf("AI image request failed: %v", err)
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		http.Error(w, "AI server timed out", http.StatusGatewayTimeout)
		return
	}
	http.Error(w, "AI server unreachable", http.StatusBadGateway)
}
