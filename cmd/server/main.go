package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"coldreach/internal/api"
	"coldreach/internal/config"
	"coldreach/internal/db"
	"coldreach/internal/doctor"
)

func main() {
	doctorFlag := flag.Bool("doctor", false, "Print runtime capability diagnostics JSON and exit")
	flag.Parse()

	cfg := config.Load()

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	sqlDB, err := db.Open(rootCtx, cfg.DBPath)
	if err != nil {
		log.Fatalf("failed to open sqlite db: %v", err)
	}
	defer func() {
		if closeErr := sqlDB.Close(); closeErr != nil {
			log.Printf("sqlite close warning: %v", closeErr)
		}
	}()

	if *doctorFlag {
		rep := doctor.Check(rootCtx, cfg, sqlDB, true)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			log.Fatalf("encode doctor report: %v", err)
		}
		return
	}

	handler := api.NewHandler(cfg, sqlDB)
	router, err := api.NewRouter(handler)
	if err != nil {
		log.Fatalf("failed to initialize router: %v", err)
	}

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	if cfg.KeepaliveURL != "" {
		go startKeepalivePinger(rootCtx, cfg.KeepaliveURL, cfg.KeepaliveIntervalMin)
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("ColdReach listening on http://localhost:%s (db=%s)", cfg.Port, cfg.DBPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-rootCtx.Done():
		log.Println("shutting down server...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("graceful shutdown error: %v", err)
		}
	case err := <-errCh:
		if err != nil {
			log.Fatalf("server error: %v", err)
		}
	}
}

func startKeepalivePinger(ctx context.Context, baseURL string, intervalMin int) {
	if intervalMin <= 0 {
		intervalMin = 14
	}
	trimmed := strings.TrimRight(baseURL, "/")
	trimmed = strings.TrimSuffix(trimmed, "/healthz")
	target := trimmed + "/healthz"
	client := &http.Client{Timeout: 5 * time.Second}
	ticker := time.NewTicker(time.Duration(intervalMin) * time.Minute)
	defer ticker.Stop()

	log.Printf("keepalive self-pinger enabled: target=%s every %dm", target, intervalMin)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
			if err == nil {
				if resp, doErr := client.Do(req); doErr == nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
					_ = resp.Body.Close()
				} else {
					log.Printf("keepalive ping warning (%s): %v", fmt.Sprint(target), doErr)
				}
			}
			cancel()
		}
	}
}
