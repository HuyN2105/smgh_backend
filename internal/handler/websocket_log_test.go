// Description: Kiểm tra Dashboard WebSocket bắt tay và gửi bản đo tới client.

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"CentralServer/internal/telemetry"
	"github.com/gorilla/websocket"
)

func TestDashboardWebSocketSendsTelemetry(t *testing.T) {
	hub := NewDashboardHub()
	go hub.Run()
	server := httptest.NewServer(http.HandlerFunc(NewDashboardHandler(hub).ServeWS))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	hub.BroadcastSensorData(telemetry.SensorReading{DeviceID: "esp8266", Metrics: map[string]float64{"temperature": 28}})
	var reading telemetry.SensorReading
	if err := conn.ReadJSON(&reading); err != nil {
		t.Fatal(err)
	}
	if reading.DeviceID != "esp8266" || reading.Metrics["temperature"] != 28 {
		t.Fatalf("unexpected telemetry: %+v", reading)
	}
}
