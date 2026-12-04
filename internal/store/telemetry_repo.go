//
// Created by HuyN on 2026/10/17.
// Description: Tầng truy xuất dữ liệu (Repository) cho collection telemetry; thực hiện ghi hàng loạt (InsertMany)
// và truy vấn lịch sử bản ghi cảm biến theo từng thiết bị.
//

package store

import (
	"CentralServer/internal/telemetry"
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type TelemetryDoc struct {
	DeviceID  string             `bson:"device_id"`
	Timestamp string             `bson:"timestamp"`
	Metrics   map[string]float64 `bson:"metrics"`
	CreatedAt string             `bson:"created_at"`
	ExpiresAt time.Time          `bson:"expires_at"`
}

type TelemetryRepo struct {
	coll *mongo.Collection
}

func NewTelemetryRepo(ctx context.Context, db *DB) (*TelemetryRepo, error) {
	coll := db.client.Database(db.Name).Collection("sensor_telemetry")

	// Index: (device_id ASC, ts DESC) for time-series range scans
	indexModel := mongo.IndexModel{
		Keys: bson.D{
			{Key: "device_id", Value: 1},
			{Key: "timestamp", Value: -1},
		},
	}

	_, err := coll.Indexes().CreateOne(ctx, indexModel)
	if err != nil {
		return nil, err
	}

	return &TelemetryRepo{coll: coll}, nil
}

func (r *TelemetryRepo) InsertBatch(ctx context.Context, readings []telemetry.SensorReading) error {
	if len(readings) == 0 {
		return nil
	}

	docs := make([]any, len(readings))
	now := time.Now()
	createdAt := telemetry.FormatSensorCreatedAt(now)
	expiresAt := retentionExpiry(now)

	for i, rd := range readings {
		ts := rd.Timestamp
		if ts == "" {
			ts = telemetry.FormatSensorTime(now)
		}

		docs[i] = TelemetryDoc{
			DeviceID:  rd.DeviceID,
			Timestamp: ts,
			Metrics:   rd.Metrics,
			CreatedAt: createdAt,
			ExpiresAt: expiresAt,
		}
	}

	_, err := r.coll.InsertMany(ctx, docs, options.InsertMany().SetOrdered(false))
	return err
}

// GetRecentByDevice lấy danh sách N bản ghi mới nhất của một thiết bị
func (r *TelemetryRepo) GetRecentByDevice(ctx context.Context, deviceID string, limit int64) ([]bson.M, error) {
	filter := bson.M{"device_id": deviceID}
	opts := options.Find().
		SetSort(bson.D{{Key: "timestamp", Value: -1}}). // Sắp xếp mới nhất lên đầu
		SetProjection(bson.D{{Key: "expires_at", Value: 0}}).
		SetLimit(limit)

	cursor, err := r.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer func(cursor *mongo.Cursor, ctx context.Context) {
		err := cursor.Close(ctx)
		if err != nil {
			return
		}
	}(cursor, ctx)

	var results []bson.M
	if err := cursor.All(ctx, &results); err != nil {
		return nil, err
	}

	return results, nil
}

// TelemetryWindow gồm số bản ghi trước khi lấy mẫu và các điểm trả về cho biểu đồ.
type TelemetryWindow struct {
	Total    int64                     `json:"total_readings"`
	Readings []telemetry.SensorReading `json:"readings"`
}

// GetWindowByDevice giữ từng bản ghi khi cửa sổ có tối đa 1.000 mẫu.
// Với dữ liệu dày hơn, MongoDB chia nhóm theo số bản ghi và chọn mẫu cuối mỗi nhóm.
func (r *TelemetryRepo) GetWindowByDevice(ctx context.Context, deviceID string, from, to time.Time) (TelemetryWindow, error) {
	const maxPoints = 1000
	filter := bson.M{"device_id": deviceID, "timestamp": bson.M{
		"$gte": telemetry.FormatSensorTime(from), "$lte": telemetry.FormatSensorTime(to),
	}}
	// _id phân biệt các bản ghi có cùng timestamp (độ phân giải một giây).
	order := bson.D{{Key: "timestamp", Value: "$timestamp"}, {Key: "id", Value: "$_id"}}
	sample := bson.D{{Key: "order", Value: "$windowOrder"}, {Key: "device_id", Value: "$device_id"},
		{Key: "timestamp", Value: "$timestamp"}, {Key: "metrics", Value: "$metrics"}}
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$addFields", Value: bson.M{"windowOrder": order}}},
		{{Key: "$bucketAuto", Value: bson.M{
			"groupBy": "$windowOrder", "buckets": maxPoints,
			"output": bson.M{"count": bson.M{"$sum": 1}, "reading": bson.M{"$max": sample}},
		}}},
		{{Key: "$sort", Value: bson.M{"_id.min": 1}}},
	}
	cursor, err := r.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return TelemetryWindow{}, err
	}
	defer cursor.Close(ctx)
	result := TelemetryWindow{Readings: make([]telemetry.SensorReading, 0)}
	for cursor.Next(ctx) {
		var group struct {
			Count   int64                   `bson:"count"`
			Reading telemetry.SensorReading `bson:"reading"`
		}
		if err := cursor.Decode(&group); err != nil {
			return TelemetryWindow{}, err
		}
		result.Total += group.Count
		result.Readings = append(result.Readings, group.Reading)
	}
	return result, cursor.Err()
}
