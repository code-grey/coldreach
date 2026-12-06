package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"coldreach/internal/api"
	"coldreach/internal/config"
	"coldreach/internal/db"
	"coldreach/internal/doctor"
)

func main() {
	os.Exit(run())
}

func run() int {
	doctorFlag := flag.Bool("doctor", false, "Print runtime capability diagnostics JSON and exit")
	auditDataFlag := flag.Bool("audit-data", false, "Audit all startups and founders in data/startups.json (or --audit-file) and print a Markdown table")
	auditFileFlag := flag.String("audit-file", "data/startups.json", "Path to startup seed JSON file for --audit-data")
	flag.Parse()

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *auditDataFlag {
		if err := runDataAudit(rootCtx, os.Stdout, *auditFileFlag); err != nil {
			log.Printf("audit failed: %v", err)
			return 1
		}
		return 0
	}

	cfg := config.Load()

	sqlDB, err := db.Open(rootCtx, cfg.DBPath)
	if err != nil {
		log.Printf("failed to open sqlite db: %v", err)
		return 1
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
			log.Printf("encode doctor report: %v", err)
			return 1
		}
		return 0
	}

	handler := api.NewHandler(cfg, sqlDB)
	handler.StartBackgroundSweeper(rootCtx)
	defer handler.WaitBackgroundSweeper()

	router, err := api.NewRouter(handler)
	if err != nil {
		log.Printf("failed to initialize router: %v", err)
		return 1
	}

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		BaseContext:       func(_ net.Listener) context.Context { return rootCtx },
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	var bgWG sync.WaitGroup
	if cfg.KeepaliveURL != "" {
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			startKeepalivePinger(rootCtx, cfg.KeepaliveURL, cfg.KeepaliveIntervalMin)
		}()
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("ColdReach listening on http://localhost:%s (db=%s)", cfg.Port, cfg.DBPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	exitCode := 0
	select {
	case <-rootCtx.Done():
		log.Println("shutting down server...")
	case err := <-errCh:
		if err != nil {
			log.Printf("server error: %v", err)
			exitCode = 1
		}
	}

	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
	bgWG.Wait()
	handler.WaitBackgroundSweeper()
	return exitCode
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
