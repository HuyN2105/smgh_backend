//
// Description: Tính ngày hết hạn sau ba tháng theo lịch cho dữ liệu cảm biến và kết quả ảnh.
// Tạo chỉ mục TTL trong MongoDB và bổ sung ngày hết hạn cho bản ghi cũ có ngày hợp lệ.
//

package store

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const retentionMonths = 3

func retentionExpiry(savedAt time.Time) time.Time {
	savedAt = savedAt.UTC()
	year, month, day := savedAt.Date()
	targetMonth := time.Date(year, month+retentionMonths, 1, 0, 0, 0, 0, time.UTC)
	lastDay := targetMonth.AddDate(0, 1, -1).Day()
	return time.Date(targetMonth.Year(), targetMonth.Month(), min(day, lastDay),
		savedAt.Hour(), savedAt.Minute(), savedAt.Second(), savedAt.Nanosecond(), time.UTC)
}

// EnsureRetention creates TTL indexes and backfills expiry dates for legacy documents.
func (d *DB) EnsureRetention(ctx context.Context) error {
	collections := []struct {
		name, dateField, format, timezone string
	}{
		{"sensor_telemetry", "created_at", "%Y/%m/%d %H:%M:%S", "UTC"},
		{"camera_image_analysis", "timestamp", "%Y-%m-%d %H:%M:%S", "Asia/Ho_Chi_Minh"},
	}
	for _, c := range collections {
		coll := d.client.Database(d.Name).Collection(c.name)
		_, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{
			Keys:    bson.D{{Key: "expires_at", Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(0),
		})
		if err != nil {
			return fmt.Errorf("%s: create TTL index: %w", c.name, err)
		}

		parsedDate := bson.M{"$dateFromString": bson.M{
			"dateString": "$" + c.dateField,
			"format":     c.format,
			"timezone":   c.timezone,
			"onError":    nil,
			"onNull":     nil,
		}}
		expiry := bson.M{"$let": bson.M{
			"vars": bson.M{"savedAt": parsedDate},
			"in": bson.M{"$cond": bson.A{
				bson.M{"$ne": bson.A{"$$savedAt", nil}},
				bson.M{"$dateAdd": bson.M{"startDate": "$$savedAt", "unit": "month", "amount": retentionMonths}},
				"$$REMOVE",
			}},
		}}
		filter := bson.M{"expires_at": bson.M{"$exists": false}, c.dateField: bson.M{"$type": "string"}}
		_, err = coll.UpdateMany(ctx, filter, mongo.Pipeline{
			bson.D{{Key: "$set", Value: bson.M{"expires_at": expiry}}},
		})
		if err != nil {
			return fmt.Errorf("%s: backfill TTL dates: %w", c.name, err)
		}
	}
	return nil
}
