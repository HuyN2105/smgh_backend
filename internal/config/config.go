//
// Created by HuyN on 2026/10/17.
// Description: Nạp và quản lý các biến môi trường hệ thống (Port, MongoDB URI, JWT Secret, AI Server URL)
// từ file .env cục bộ hoặc biến môi trường runtime của nền tảng cloud.
//

package config

import (
	"CentralServer/utils"
	"errors"
	"os"
	"strings"
)

type Config struct {
	Port                  string
	MongoURI              string
	MongoDBName           string
	AIServerURL           string
	JWTSecret             []byte
	DeviceRegistrationKey string
}

func Load() (*Config, error) {
	port := os.Getenv("PORT")
	if port == "" {
		utils.Logger{}.Warn("Failed to parse PORT environment variable, using default port 8080")
		port = "8080"
	}

	mongoURI := os.Getenv("MONGO_URI")
	if mongoURI == "" {
		err := errors.New("MONGO_URI environment variable is not set")
		utils.Logger{}.Error("Failed to parse MONGO_URI environment variable")
		return nil, err
	}

	mongoDBName := os.Getenv("MONGO_DB_NAME")
	if mongoDBName == "" {
		err := errors.New("MONGO_DB_NAME environment variable is not set")
		utils.Logger{}.Error("Failed to parse MONGO_DB_NAME environment variable")
		return nil, err
	}

	JWTSecret := os.Getenv("JWT_SECRET")
	if JWTSecret == "" {
		err := errors.New("JWT_SECRET environment variable is not set")
		utils.Logger{}.Error("Failed to parse JWT_SECRET environment variable")
		return nil, err
	}

	return &Config{
		Port:                  port,
		MongoURI:              mongoURI,
		MongoDBName:           mongoDBName,
		AIServerURL:           strings.TrimSpace(os.Getenv("AI_SERVER_URL")),
		JWTSecret:             []byte(JWTSecret),
		DeviceRegistrationKey: strings.TrimSpace(os.Getenv("DEVICE_REGISTRATION_KEY")),
	}, nil
}
