//
// Created by HuyN on 2026/10/17.
// Description: Xử lý nâng cấp kết nối WebSocket cho thiết bị IoT (/ws/sensors), xác thực token qua query param,
// gán device_id chống giả mạo và đẩy dữ liệu cảm biến vào Telemetry Hub.
//

package handler

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"CentralServer/internal/auth"
	"CentralServer/internal/telemetry"
	"CentralServer/utils"

	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

func HandleSensorWS(hub *telemetry.Hub, validator *auth.TokenValidator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		logger := utils.Logger{}.With("connection_id", rand.Text())
		token := r.URL.Query().Get("token")
		if token == "" {
			token = r.Header.Get("Authorization")
		}

		claims, err := validator.ParseAndValidate(token)
		if err != nil {
			logger.Warn("sensor_ws", "Central Server từ chối JWT của thiết bị cảm biến", "stage", "auth", "status", 401, "reason", err.Error())
			http.Error(w, "Unauthorized "+err.Error(), http.StatusUnauthorized)
			return
		}

		logger = logger.With("device_id", claims.DeviceID)
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			logger.WithError(err).Warn("sensor_ws", "Không thể mở kết nối WebSocket cho thiết bị cảm biến", "stage", "upgrade")
			return
		}
		defer conn.Close()

		conn.SetReadLimit(4096) // Limit the size of incoming messages to 4KB
		logger.Info("sensor_ws", "Thiết bị cảm biến đã mở kết nối WebSocket", "stage", "connected")
		started := time.Now()
		var accepted, invalid, dropped int

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				withWebSocketError(logger, err).Info("sensor_ws", "Thiết bị cảm biến đã ngắt kết nối WebSocket", "stage", "disconnected",
					"duration_ms", time.Since(started).Milliseconds(), "accepted", accepted, "invalid", invalid, "dropped", dropped)
				break
			}

			var reading telemetry.SensorReading
			if err := json.Unmarshal(msg, &reading); err != nil {
				invalid++
				if invalid == 1 {
					logger.WithError(err).Warn("sensor_ws", "Bỏ qua gói cảm biến có JSON sai định dạng", "stage", "decode", "reason", "invalid_json")
				}
				continue
			}

			reading.DeviceID = claims.DeviceID
			reading.Timestamp = telemetry.NormalizeSensorTimestamp(reading.Timestamp, time.Now())

			if hub.Push(reading) {
				accepted++
				if accepted == 1 || accepted%100 == 0 {
					logger.Info("sensor_ws", "Số gói cảm biến đã xử lý trong phiên", "stage", "enqueue", "accepted", accepted, "invalid", invalid, "dropped", dropped)
				}
				logger.Debug("sensor_ws", "Đã nhận gói cảm biến", "stage", "reading_received", "message_bytes", len(msg), "metric_count", len(reading.Metrics))
			} else {
				dropped++
				if dropped == 1 {
					logger.Warn("sensor_ws", "Bỏ gói cảm biến vì hàng đợi đã đầy", "stage", "enqueue", "reason", "queue_full")
				}
			}
		}
	}
}

func withWebSocketError(logger utils.Logger, err error) utils.Logger {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		return logger.With("close_code", closeErr.Code)
	}
	return logger.WithError(err)
}
