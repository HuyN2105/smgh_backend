//
// Description: Lưu và truy xuất kết quả phân tích ảnh gần nhất của từng camera
// trong MongoDB, đồng thời gắn ngày hết hạn khi ghi kết quả.
//

package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type DiseaseInfo struct {
	DisplayNameVI  string `bson:"display_name_vi,omitempty" json:"display_name_vi,omitempty"`
	Part           string `bson:"part,omitempty" json:"part,omitempty"`
	IsHealthy      *bool  `bson:"is_healthy,omitempty" json:"is_healthy,omitempty"`
	Severity       string `bson:"severity,omitempty" json:"severity,omitempty"`
	Cause          string `bson:"cause,omitempty" json:"cause,omitempty"`
	Symptoms       string `bson:"symptoms,omitempty" json:"symptoms,omitempty"`
	Recommendation string `bson:"recommendation,omitempty" json:"recommendation,omitempty"`
}

type ImageDetection struct {
	ClassID         int          `bson:"class_id" json:"class_id"`
	DiseaseName     string       `bson:"disease_name" json:"disease_name"`
	Confidence      float64      `bson:"confidence" json:"confidence"`
	IsHealthy       bool         `bson:"is_healthy" json:"is_healthy"`
	BBox            []int        `bson:"bbox" json:"bbox"`
	BBoxNorm        []float64    `bson:"bbox_norm,omitempty" json:"bbox_norm,omitempty"`
	CropImageBase64 string       `bson:"crop_image_base64,omitempty" json:"crop_image_base64,omitempty"`
	CropBBoxNorm    []float64    `bson:"crop_bbox_norm,omitempty" json:"crop_bbox_norm,omitempty"`
	DiseaseInfo     *DiseaseInfo `bson:"disease_info,omitempty" json:"disease_info,omitempty"`
}

type ImageAnalysis struct {
	DeviceID        string           `bson:"_id" json:"device_id"`
	ImageID         string           `bson:"image_id" json:"image_id"`
	Timestamp       string           `bson:"timestamp" json:"timestamp"`
	Status          string           `bson:"status" json:"status"`
	Message         string           `bson:"message" json:"message"`
	Diseases        []string         `bson:"diseases" json:"diseases"`
	ImageWidth      int              `bson:"image_width,omitempty" json:"image_width,omitempty"`
	ImageHeight     int              `bson:"image_height,omitempty" json:"image_height,omitempty"`
	Detections      []ImageDetection `bson:"detections" json:"detections"`
	BBoxImageBase64 string           `bson:"bbox_image_base64" json:"bbox_image_base64"`
	ExpiresAt       time.Time        `bson:"expires_at" json:"-"`
}

type ImageAnalysisRepo struct {
	coll *mongo.Collection
}

func NewImageAnalysisRepo(db *DB) *ImageAnalysisRepo {
	return &ImageAnalysisRepo{coll: db.client.Database(db.Name).Collection("camera_image_analysis")}
}

func (r *ImageAnalysisRepo) SaveLatest(ctx context.Context, analysis ImageAnalysis) error {
	analysis.ExpiresAt = retentionExpiry(time.Now())
	_, err := r.coll.ReplaceOne(ctx, bson.D{{Key: "_id", Value: analysis.DeviceID}}, analysis,
		options.Replace().SetUpsert(true))
	return err
}

func (r *ImageAnalysisRepo) GetLatest(ctx context.Context, deviceID string) (*ImageAnalysis, error) {
	var analysis ImageAnalysis
	err := r.coll.FindOne(ctx, bson.D{{Key: "_id", Value: deviceID}}).Decode(&analysis)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &analysis, nil
}
