//
// Created by HuyN on 2026/10/17.
// Description: Tiếp nhận luồng dữ liệu hình ảnh cây trồng từ thiết bị qua HTTP POST, kiểm soát giới hạn dung lượng
// và chuyển tiếp trực tiếp sang AI Server thông qua upstream client.
//

package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"

	"CentralServer/internal/auth"
	"CentralServer/internal/upstream"
)

const (
	maxImageUpload = 15 << 20
	maxAIResponse  = 8 << 20
)

type imageAnalysisEvent struct {
	Type            string `json:"type"`
	DeviceID        string `json:"device_id"`
	Timestamp       string `json:"timestamp"`
	Status          string `json:"status"`
	Message         string `json:"message"`
	BBoxImageBase64 string `json:"bbox_image_base64"`
}

type ImageHandler struct {
	ai        *upstream.AIClient
	validator *auth.TokenValidator
	broadcast func(any)
}

func NewImageHandler(ai *upstream.AIClient, validator *auth.TokenValidator, broadcast func(any)) *ImageHandler {
	return &ImageHandler{
		ai:        ai,
		validator: validator,
		broadcast: broadcast,
	}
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
		var result imageAnalysisEvent
		if err := json.Unmarshal(body, &result); err != nil || result.BBoxImageBase64 == "" {
			http.Error(w, "Invalid AI image result", http.StatusBadGateway)
			return
		}
		result.Type = "image_analysis"
		result.DeviceID = claims.DeviceID
		h.broadcast(result)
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
