//
// Created by HuyN on 2026/10/17.
// Description: Quản lý DashboardHub và endpoint WebSocket (/ws/dashboard) để phân phối (broadcast)
// luồng dữ liệu cảm biến thời gian thực trực tiếp tới giao diện Next.js.
//

package handler

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"CentralServer/internal/telemetry"
	"CentralServer/utils"

	"github.com/gorilla/websocket"
)

var dashboardUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		// Cho phép dashboard web kết nối từ mọi domain
		return true
	},
}

// Client đại diện cho một kết nối từ giao diện web/dashboard
type Client struct {
	id   string
	hub  *DashboardHub
	conn *websocket.Conn
	send chan []byte
}

// DashboardHub quản lý danh sách các trình duyệt/app đang xem dữ liệu trực tiếp
type DashboardHub struct {
	clients    map[*Client]bool
	broadcast  chan []byte
	register   chan *Client
	unregister chan *Client
	mu         sync.RWMutex
}

func NewDashboardHub() *DashboardHub {
	return &DashboardHub{
		clients:    make(map[*Client]bool),
		broadcast:  make(chan []byte, 256),
		register:   make(chan *Client),
		unregister: make(chan *Client),
	}
}

// Run lắng nghe các sự kiện thêm/xóa client và phân phối dữ liệu
func (h *DashboardHub) Run() {
	logger := utils.Logger{}
	for {
		select {
		case client := <-h.register:
			h.mu.Lock()
			h.clients[client] = true
			h.mu.Unlock()
			logger.Info("dashboard_ws", "Dashboard đã mở kết nối WebSocket", "stage", "connected", "connection_id", client.id, "clients", len(h.clients))

		case client := <-h.unregister:
			h.mu.Lock()
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				close(client.send)
				logger.Debug("dashboard_ws", "Đã gỡ kết nối dashboard khỏi hub", "stage", "disconnected", "connection_id", client.id, "clients", len(h.clients))
			}
			h.mu.Unlock()

		case message := <-h.broadcast:
			h.mu.Lock()
			queued := 0
			for client := range h.clients {
				select {
				case client.send <- message:
					queued++
				default:
					close(client.send)
					delete(h.clients, client)
					logger.Warn("dashboard_ws", "Ngắt dashboard vì hàng đợi gửi đã đầy", "stage", "broadcast", "reason", "client_queue_full", "connection_id", client.id)
				}
			}
			h.mu.Unlock()
			logger.Debug("dashboard_ws", "Đã phân phối dữ liệu vào hàng đợi của dashboard", "stage", "fanout", "queued_clients", queued, "message_bytes", len(message))
		}
	}
}

// BroadcastSensorData gửi gói dữ liệu cảm biến mới nhận được tới toàn bộ màn hình dashboard
func (h *DashboardHub) BroadcastSensorData(data any) {
	logger := utils.Logger{}
	bytes, err := json.Marshal(data)
	if err != nil {
		logger.WithError(err).Error("dashboard_ws", "Không thể mã hóa dữ liệu gửi dashboard", "stage", "encode")
		return
	}
	h.broadcast <- bytes
	switch event := data.(type) {
	case telemetry.SensorReading:
		logger.Debug("dashboard_ws", "Đã xếp bản đo vào hàng đợi gửi dashboard", "stage", "broadcast_queued", "event_type", "telemetry", "device_id", event.DeviceID)
	case imageAnalysisEvent:
		logger.Debug("dashboard_ws", "Đã xếp thông báo kết quả AI vào hàng đợi gửi dashboard", "stage", "broadcast_queued", "event_type", event.Type, "device_id", event.DeviceID)
	}
}

type DashboardHandler struct {
	hub *DashboardHub
}

func NewDashboardHandler(hub *DashboardHub) *DashboardHandler {
	return &DashboardHandler{hub: hub}
}

// ServeWS xử lý nâng cấp kết nối HTTP lên WebSocket cho dashboard frontend
func (h *DashboardHandler) ServeWS(w http.ResponseWriter, r *http.Request) {
	conn, err := dashboardUpgrader.Upgrade(w, r, nil)
	if err != nil {
		utils.Logger{}.WithError(err).Warn("dashboard_ws", "Không thể mở kết nối WebSocket cho dashboard", "stage", "upgrade")
		return
	}

	client := &Client{
		id:   rand.Text(),
		hub:  h.hub,
		conn: conn,
		send: make(chan []byte, 64),
	}
	h.hub.register <- client

	// Goroutine gửi dữ liệu từ kênh send xuống client qua socket
	go client.writePump()
	// Goroutine đọc để giữ kết nối và phát hiện khi client đóng tab/trình duyệt
	go client.readPump()
}

func (c *Client) readPump() {
	defer func() {
		c.hub.unregister <- c
		_ = c.conn.Close()
	}()

	c.conn.SetReadLimit(512)
	_ = c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.conn.SetPongHandler(func(string) error {
		_ = c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	for {
		_, _, err := c.conn.ReadMessage()
		if err != nil {
			if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) && !errors.Is(err, net.ErrClosed) {
				c.logFailure("read", err)
			}
			break
		}
	}
}

func (c *Client) writePump() {
	ticker := time.NewTicker(30 * time.Second)
	logger := utils.Logger{}.With("connection_id", c.id)
	started := time.Now()
	var frames, messages int
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
		logger.Info("dashboard_ws", "Đã kết thúc phiên gửi WebSocket cho dashboard", "stage", "write_summary",
			"duration_ms", time.Since(started).Milliseconds(), "frames_sent", frames, "messages_sent", messages)
	}()

	for {
		select {
		case message, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}

			w, err := c.conn.NextWriter(websocket.TextMessage)
			if err != nil {
				c.logFailure("write", err)
				return
			}
			if _, err := w.Write(message); err != nil {
				c.logFailure("write", err)
				return
			}

			// Gom các message còn tồn đọng trong queue gửi cùng lúc
			n := len(c.send)
			for range n {
				if _, err := w.Write([]byte{'\n'}); err != nil {
					c.logFailure("write", err)
					return
				}
				if _, err := w.Write(<-c.send); err != nil {
					c.logFailure("write", err)
					return
				}
			}

			if err := w.Close(); err != nil {
				c.logFailure("flush", err)
				return
			}
			frames++
			messages += n + 1
			if frames == 1 {
				logger.Debug("dashboard_ws", "Đã gửi frame WebSocket đầu tiên cho dashboard", "stage", "first_frame_sent", "messages", n+1)
			} else {
				logger.Debug("dashboard_ws", "Đã gửi frame WebSocket cho dashboard", "stage", "frame_sent", "messages", n+1)
			}

		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				c.logFailure("ping", err)
				return
			}
		}
	}
}

func (c *Client) logFailure(stage string, err error) {
	logger := utils.Logger{}.With("connection_id", c.id)
	withWebSocketError(logger, err).Warn("dashboard_ws", "Lỗi kết nối WebSocket của dashboard", "stage", stage)
}
