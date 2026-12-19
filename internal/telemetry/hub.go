//
// Created by HuyN on 2026/10/17.
// Description: Bộ điều phối trung tâm trong bộ nhớ (In-Memory Hub) sử dụng Go channels không khóa để đệm dữ liệu,
// gom mẻ theo thời gian/số lượng và kích hoạt ghi xuống database bất đồng bộ.
//

package telemetry

import (
	"CentralServer/utils"
	"context"
	"sync"
	"time"
)

type Store interface {
	InsertBatch(ctx context.Context, readings []SensorReading) error
}

type DashboardBroadcaster interface {
	BroadcastSensorData(data any)
}

type Hub struct {
	store       Store
	dashboard   DashboardBroadcaster
	inboundChan chan SensorReading
	shutdown    chan struct{}
	wg          sync.WaitGroup
}

func NewHub(store Store, dashboard DashboardBroadcaster, bufferCap int) *Hub {
	return &Hub{
		store:       store,
		dashboard:   dashboard,
		inboundChan: make(chan SensorReading, bufferCap),
		shutdown:    make(chan struct{}),
	}
}

func (h *Hub) Start(workerCount int) {
	for workerID := 1; workerID <= workerCount; workerID++ {
		h.wg.Add(1)
		go h.worker(workerID)
	}
	utils.Logger{}.Info("telemetry_hub", "Đã khởi động các worker xử lý dữ liệu cảm biến", "stage", "started", "workers", workerCount, "queue_capacity", cap(h.inboundChan))
}

func (h *Hub) Push(reading SensorReading) bool {
	select {
	case h.inboundChan <- reading:
		return true
	default:
		return false
	}
}

func (h *Hub) worker(workerID int) {
	defer h.wg.Done()

	const maxBatchSize = 128
	batch := make([]SensorReading, 0, maxBatchSize)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	logger := utils.Logger{}.With("worker_id", workerID)
	var stored int
	var nextSummary time.Time

	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		started := time.Now()
		if err := h.store.InsertBatch(ctx, batch); err != nil {
			logger.WithError(err).Error("telemetry_hub", "Ghi lô dữ liệu cảm biến vào MongoDB thất bại", "stage", "mongo_write", "outcome", "failed",
				"batch_size", len(batch), "queue_depth", len(h.inboundChan), "duration_ms", time.Since(started).Milliseconds())
		} else {
			stored += len(batch)
			logger.Debug("telemetry_hub", "Đã lưu lô dữ liệu cảm biến vào MongoDB", "stage", "mongo_write", "outcome", "stored", "batch_size", len(batch),
				"duration_ms", time.Since(started).Milliseconds())
			if !started.Before(nextSummary) {
				logger.Info("telemetry_hub", "Tổng số bản đo đã lưu kể từ lần báo cáo trước", "stage", "mongo_write_summary", "stored", stored, "queue_depth", len(h.inboundChan))
				stored = 0
				nextSummary = started.Add(30 * time.Second)
			}
		}
		cancel()
		batch = batch[:0] // Retain memory allocations
	}

	for {
		select {
		case <-h.shutdown:
			flush()
			return
		case reading := <-h.inboundChan:
			batch = append(batch, reading)

			// Đẩy dữ liệu real-time sang Web Dashboard
			if h.dashboard != nil {
				h.dashboard.BroadcastSensorData(reading)
			}

			if len(batch) >= maxBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (h *Hub) Stop() {
	close(h.shutdown)
	h.wg.Wait()
	utils.Logger{}.Info("telemetry_hub", "Các worker xử lý dữ liệu cảm biến đã dừng", "stage", "stopped", "pending_readings", len(h.inboundChan))
}
