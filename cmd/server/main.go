//
// Created by HuyN on 2026/10/14.
// Description: Entry point khởi tạo cấu hình, kết nối MongoDB Atlas, khởi chạy Telemetry Hub,
// Dashboard Hub và đăng ký toàn bộ các endpoint HTTP REST & WebSocket cho Central Server.
//

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"CentralServer/internal/auth"
	"CentralServer/internal/config"
	"CentralServer/internal/handler"
	"CentralServer/internal/store"
	"CentralServer/internal/telemetry"
	"CentralServer/internal/upstream"
	"CentralServer/utils"
)

func main() {
	logger := utils.Logger{}
	cfg, err := config.Load()
	if err != nil {
		logger.Error("server stage=config outcome=failed reason=" + err.Error())
		os.Exit(1)
	}
	logger.Info(fmt.Sprintf("server stage=config outcome=loaded ai_enabled=%t registration_enabled=%t", cfg.AIServerURL != "", cfg.DeviceRegistrationKey != ""))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Storage & Outbound Clients
	logger.Info("server stage=mongo_connect outcome=starting")
	mongoDB, err := store.NewMongoDB(ctx, cfg.MongoURI, cfg.MongoDBName)
	if err != nil {
		logger.Error(fmt.Sprintf("server stage=mongo_connect outcome=failed error_type=%T", err))
		os.Exit(1)
	}
	logger.Info("server stage=mongo_connect outcome=ready")
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := mongoDB.Close(shutCtx); err != nil {
			logger.Error(fmt.Sprintf("server stage=mongo_disconnect outcome=failed error_type=%T", err))
			return
		}
		logger.Info("server stage=mongo_disconnect outcome=complete")
	}()

	telemetryRepo, err := store.NewTelemetryRepo(ctx, mongoDB)
	if err != nil {
		logger.Error(fmt.Sprintf("server stage=telemetry_index outcome=failed error_type=%T", err))
		os.Exit(1)
	}
	logger.Info("server stage=telemetry_index outcome=ready")
	go configureRetention(ctx, mongoDB)

	var aiClient *upstream.AIClient
	if cfg.AIServerURL != "" {
		aiClient = upstream.NewAIClient(cfg.AIServerURL)
	}
	validator := auth.NewTokenValidator(cfg.JWTSecret)
	if cfg.DeviceRegistrationKey == "" {
		logger.Warn("Device registration is disabled because DEVICE_REGISTRATION_KEY is not set")
	}

	// DeviceRepo và RestHandler
	deviceRepo := store.NewDeviceRepo(mongoDB)
	restHandler := handler.NewRestHandler(telemetryRepo, deviceRepo, validator, cfg.DeviceRegistrationKey)

	// DashboardHub
	dashHub := handler.NewDashboardHub()
	go dashHub.Run()
	dashHandler := handler.NewDashboardHandler(dashHub)

	// Hub Worker
	hub := telemetry.NewHub(telemetryRepo, dashHub, 10000)
	hub.Start(4)
	defer hub.Stop()

	// Routing
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", health)
	imageHandler := handler.NewImageHandler(aiClient, validator, store.NewImageAnalysisRepo(mongoDB), dashHub.BroadcastSensorData)
	mux.HandleFunc("GET /ws/sensors", handler.HandleSensorWS(hub, validator))
	mux.Handle("POST /api/v1/devices/image", imageHandler)
	mux.HandleFunc("GET /api/v1/devices/{device_id}/image/latest", imageHandler.GetLatest)
	mux.HandleFunc("/ws/dashboard", dashHandler.ServeWS)

	// REST API lấy lịch sử & đăng ký thiết bị
	mux.HandleFunc("GET /api/v1/telemetry/recent", restHandler.GetRecentTelemetry)
	mux.HandleFunc("GET /api/v1/devices", restHandler.ListDevices)
	mux.HandleFunc("POST /api/v1/devices/register", restHandler.RegisterDevice)

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      enableCORS(mux),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	go func() {
		logger.Info(fmt.Sprintf("server stage=http_listen port=%q", cfg.Port))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server stage=http_listen outcome=failed error=" + err.Error())
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("server stage=http_shutdown outcome=starting")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error(fmt.Sprintf("server stage=http_shutdown outcome=failed error_type=%T timeout=%t",
			err, errors.Is(err, context.DeadlineExceeded)))
		return
	}
	logger.Info("server stage=http_shutdown outcome=complete")
}

func configureRetention(ctx context.Context, db *store.DB) {
	logger := utils.Logger{}
	for ctx.Err() == nil {
		attemptCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		err := db.EnsureRetention(attemptCtx)
		cancel()
		if err == nil {
			logger.Info("server stage=mongo_retention outcome=ready retention_months=3")
			return
		}
		if ctx.Err() != nil {
			return
		}
		logger.Error("server stage=mongo_retention outcome=failed retry_in=1m error=" + err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

func health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
	}
}

func enableCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}
