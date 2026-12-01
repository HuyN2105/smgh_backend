//
// Created by HuyN on 2026/10/17.
// Description: Quản lý thông tin định danh các nút cảm biến (IoT nodes) trong MongoDB và sinh mã JWT token
// thời hạn dài để nạp cho vi điều khiển.
//

package store

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Device struct {
	ID        string    `bson:"_id" json:"device_id"`
	Name      string    `bson:"name" json:"name"`
	SecretKey string    `bson:"secret_key" json:"-"`
	CreatedAt time.Time `bson:"created_at" json:"created_at"`
}

type DeviceRepo struct {
	coll *mongo.Collection
}

func NewDeviceRepo(m *DB) *DeviceRepo {
	return &DeviceRepo{
		coll: m.client.Database(m.Name).Collection("devices"),
	}
}

func (r *DeviceRepo) ListDevices(ctx context.Context) ([]Device, error) {
	opts := options.Find().
		SetProjection(bson.D{{Key: "_id", Value: 1}}).
		SetSort(bson.D{{Key: "_id", Value: 1}})
	cursor, err := r.coll.Find(ctx, bson.D{}, opts)
	if err != nil {
		return nil, err
	}
	devices := make([]Device, 0)
	if err := cursor.All(ctx, &devices); err != nil {
		return nil, err
	}
	return devices, nil
}

func (r *DeviceRepo) EnsureDevice(ctx context.Context, deviceID string) (bool, error) {
	result, err := r.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: deviceID}},
		bson.D{{Key: "$setOnInsert", Value: bson.D{{Key: "created_at", Value: time.Now().UTC()}}}},
		options.UpdateOne().SetUpsert(true),
	)
	if err != nil {
		return false, err
	}
	return result.UpsertedCount == 1, nil
}
