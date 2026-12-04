// Description: Đối chiếu truy vấn biểu đồ với dữ liệu MongoDB bằng các thao tác chỉ đọc.

package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"CentralServer/internal/telemetry"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestTelemetryWindowMongo(t *testing.T) {
	uri, dbName := os.Getenv("TEST_TELEMETRY_MONGO_URI"), os.Getenv("TEST_TELEMETRY_DB")
	if uri == "" || dbName == "" {
		t.Skip("Cần cấu hình MongoDB để kiểm thử tích hợp")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db, err := NewMongoDB(ctx, uri, dbName)
	if err != nil {
		t.Fatalf("không kết nối được MongoDB (%T)", err)
	}
	defer db.Close(ctx)
	repo := TelemetryRepo{coll: db.client.Database(dbName).Collection("sensor_telemetry")}
	to := time.Now().UTC().Truncate(time.Second)
	for _, tc := range []struct {
		device string
		window time.Duration
	}{{"esp8266", time.Hour}, {"esp8266", 24 * time.Hour}, {"esp8266", 7 * 24 * time.Hour}, {"esp8266", 30 * 24 * time.Hour}, {"__missing_telemetry_test__", time.Hour}} {
		from := to.Add(-tc.window)
		result, err := repo.GetWindowByDevice(ctx, tc.device, from, to)
		if err != nil {
			var cmd mongo.CommandError
			if errors.As(err, &cmd) {
				t.Fatalf("MongoDB %d: %s", cmd.Code, cmd.Message)
			}
			t.Fatalf("truy vấn thất bại (%T)", err)
		}
		count, err := repo.coll.CountDocuments(ctx, bson.M{"device_id": tc.device, "timestamp": bson.M{"$gte": telemetry.FormatSensorTime(from), "$lte": telemetry.FormatSensorTime(to)}})
		if err != nil || result.Total != count || result.Readings == nil || len(result.Readings) > 1000 || (count <= 1000 && int64(len(result.Readings)) != count) {
			t.Fatalf("%s %s: count=%d, total=%d, points=%d, err=%T", tc.device, tc.window, count, result.Total, len(result.Readings), err)
		}
		for i, point := range result.Readings {
			if point.DeviceID != tc.device || (i > 0 && point.Timestamp < result.Readings[i-1].Timestamp) {
				t.Fatal("sai thiết bị hoặc thứ tự thời gian")
			}
		}
		t.Logf("%s %s: total=%d, points=%d", tc.device, tc.window, count, len(result.Readings))
	}
}
