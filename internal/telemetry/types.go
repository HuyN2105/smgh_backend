//
// Created by HuyN on 2026/10/17.
// Description: Định nghĩa các cấu trúc dữ liệu (struct) chuẩn cho gói tin cảm biến đầu vào (SensorPayload)
// và bản ghi lưu trữ nội bộ (SensorReading) với kiểu metrics động map[string]float64.
//

package telemetry

import "time"

const sensorTimeLayout = "2006/01/02 15:04:05"

var vietnamTime = time.FixedZone("UTC+7", 7*60*60)

type SensorReading struct {
	DeviceID  string             `json:"device_id" bson:"device_id"`
	Timestamp string             `json:"timestamp" bson:"timestamp"`
	Metrics   map[string]float64 `json:"metrics" bson:"metrics"`
}

// FormatSensorTime giữ định dạng mà API và Dashboard dùng cho timestamp.
func FormatSensorTime(t time.Time) string {
	return t.In(vietnamTime).Format(sensorTimeLayout)
}

// FormatSensorCreatedAt lưu thời điểm ghi cùng độ lệch múi giờ.
func FormatSensorCreatedAt(t time.Time) string {
	return t.In(vietnamTime).Format(time.RFC3339)
}

// NormalizeSensorTimestamp đổi thời gian có múi giờ sang UTC+7.
// Chuỗi cũ không có múi giờ được giữ nguyên để tránh cộng thêm 7 giờ vào giờ thiết bị.
func NormalizeSensorTimestamp(timestamp string, receivedAt time.Time) string {
	if timestamp == "" {
		return FormatSensorTime(receivedAt)
	}
	if parsed, err := time.Parse(time.RFC3339, timestamp); err == nil {
		return FormatSensorTime(parsed)
	}
	return timestamp
}
