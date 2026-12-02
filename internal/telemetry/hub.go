//
// Created by HuyN on 2026/10/17.
// Description: Bộ điều phối trung tâm trong bộ nhớ (In-Memory Hub) sử dụng Go channels không khóa để đệm dữ liệu,
// gom mẻ theo thời gian/số lượng và kích hoạt ghi xuống database bất đồng bộ.
//

package telemetry

import (
	"CentralServer/utils"
	"context"
	"fmt"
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
	for range workerCount {
		h.wg.Add(1)
		go h.worker()
	}
	utils.Logger{}.Info(fmt.Sprintf("telemetry_hub stage=started workers=%d queue_capacity=%d", workerCount, cap(h.inboundChan)))
}

func (h *Hub) Push(reading SensorReading) bool {
	select {
	case h.inboundChan <- reading:
		return true
	default:
		return false
	}
}

func (h *Hub) worker() {
	defer h.wg.Done()

	const maxBatchSize = 128
	batch := make([]SensorReading, 0, maxBatchSize)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := h.store.InsertBatch(ctx, batch); err != nil {
			utils.Logger{}.Error(fmt.Sprintf("telemetry_hub stage=mongo_write outcome=failed batch_size=%d queue_depth=%d error_type=%T",
				len(batch), len(h.inboundChan), err))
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
	utils.Logger{}.Info(fmt.Sprintf("telemetry_hub stage=stopped pending_readings=%d", len(h.inboundChan)))
}
