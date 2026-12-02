//
// Created by HuyN on 2026/10/17.
// Description: Xử lý nâng cấp kết nối WebSocket cho thiết bị IoT (/ws/sensors), xác thực token qua query param,
// gán device_id chống giả mạo và đẩy dữ liệu cảm biến vào Telemetry Hub.
//

package handler

import (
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

const DateTimeLayout = "2006/01/02 15:04:05"

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

func HandleSensorWS(hub *telemetry.Hub, validator *auth.TokenValidator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		logger := utils.Logger{}
		token := r.URL.Query().Get("token")
		if token == "" {
			token = r.Header.Get("Authorization")
		}

		claims, err := validator.ParseAndValidate(token)
		if err != nil {
			logger.Warn(fmt.Sprintf("sensor_ws stage=auth status=401 reason=%s", err.Error()))
			http.Error(w, "Unauthorized "+err.Error(), http.StatusUnauthorized)
			return
		}

		device := fmt.Sprintf("device_id=%q", claims.DeviceID)
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			logger.Warn(fmt.Sprintf("sensor_ws stage=upgrade %s error_type=%T", device, err))
			return
		}
		defer conn.Close()

		conn.SetReadLimit(4096) // Limit the size of incoming messages to 4KB
		logger.Info("sensor_ws stage=connected " + device)
		started := time.Now()
		var accepted, invalid, dropped int

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				logger.Info(fmt.Sprintf("sensor_ws stage=disconnected %s %s duration=%s accepted=%d invalid=%d dropped=%d",
					device, websocketErrorDetails(err), time.Since(started).Round(time.Millisecond), accepted, invalid, dropped))
				break
			}

			var reading telemetry.SensorReading
			if err := json.Unmarshal(msg, &reading); err != nil {
				invalid++
				if invalid == 1 {
					logger.Warn(fmt.Sprintf("sensor_ws stage=decode %s reason=invalid_json error_type=%T", device, err))
				}
				continue
			}

			reading.DeviceID = claims.DeviceID
			if reading.Timestamp == "" {
				reading.Timestamp = time.Now().Format(DateTimeLayout)
			}

			if hub.Push(reading) {
				accepted++
			} else {
				dropped++
				if dropped == 1 {
					logger.Warn("sensor_ws stage=enqueue reason=queue_full " + device)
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
