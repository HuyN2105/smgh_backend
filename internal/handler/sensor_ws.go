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
	"fmt"
	"net"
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
			logger.Warn("sensor_ws", "stage", "auth", "status", 401, "reason", err.Error())
			http.Error(w, "Unauthorized "+err.Error(), http.StatusUnauthorized)
			return
		}

		logger = logger.With("device_id", claims.DeviceID)
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			logger.Warn("sensor_ws", "stage", "upgrade", "error_type", fmt.Sprintf("%T", err))
			return
		}
		defer conn.Close()

		conn.SetReadLimit(4096) // Limit the size of incoming messages to 4KB
		logger.Info("sensor_ws", "stage", "connected")
		started := time.Now()
		var accepted, invalid, dropped int

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				logger.Info("sensor_ws", "stage", "disconnected", "detail", websocketErrorDetails(err),
					"duration_ms", time.Since(started).Milliseconds(), "accepted", accepted, "invalid", invalid, "dropped", dropped)
				break
			}

			var reading telemetry.SensorReading
			if err := json.Unmarshal(msg, &reading); err != nil {
				invalid++
				if invalid == 1 {
					logger.Warn("sensor_ws", "stage", "decode", "reason", "invalid_json", "error_type", fmt.Sprintf("%T", err))
				}
				continue
			}

			reading.DeviceID = claims.DeviceID
			reading.Timestamp = telemetry.NormalizeSensorTimestamp(reading.Timestamp, time.Now())

			if hub.Push(reading) {
				accepted++
				if accepted == 1 || accepted%100 == 0 {
					logger.Info("sensor_ws", "stage", "enqueue", "accepted", accepted, "invalid", invalid, "dropped", dropped)
				}
				logger.Debug("sensor_ws", "stage", "reading_received", "message_bytes", len(msg), "metric_count", len(reading.Metrics))
			} else {
				dropped++
				if dropped == 1 {
					logger.Warn("sensor_ws", "stage", "enqueue", "reason", "queue_full")
				}
			}
		}
	}
}

func websocketErrorDetails(err error) string {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		return fmt.Sprintf("close_code=%d", closeErr.Code)
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return "reason=timeout"
	}
	return fmt.Sprintf("error_type=%T", err)
}
