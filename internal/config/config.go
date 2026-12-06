package config

import (
	"os"
	"strconv"
	"strings"
)

// Config holds runtime configuration sourced from environment variables.
type Config struct {
	Port                 string
	DBPath               string
	OllamaURL            string
	OllamaModel          string
	OllamaTimeoutSec     int
	SMTPHost             string
	SMTPPort             string
	SMTPFrom             string
	KeepaliveURL         string
	KeepaliveIntervalMin int
	EnableBGVerifier     bool
	BGVerifyIntervalSec  int
}

// Load reads environment variables with sensible zero-key defaults.
func Load() Config {
	interval := 14
	if raw := strings.TrimSpace(os.Getenv("KEEPALIVE_INTERVAL_MIN")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			interval = v
		}
	}

	enableBG := true
	if raw := strings.ToLower(strings.TrimSpace(os.Getenv("ENABLE_BG_VERIFIER"))); raw == "false" || raw == "0" || raw == "no" || raw == "off" {
		enableBG = false
	}
	pacingSec := 15
	if raw := strings.TrimSpace(os.Getenv("BG_VERIFY_INTERVAL_SEC")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			pacingSec = v
		}
	}

	ollamaTimeoutSec := 45
	if raw := strings.TrimSpace(os.Getenv("OLLAMA_TIMEOUT_SEC")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			ollamaTimeoutSec = v
		}
	}

	ollamaURL := strings.TrimSpace(os.Getenv("OLLAMA_URL"))
	if ollamaURL == "" {
		ollamaURL = strings.TrimSpace(os.Getenv("OLLAMA_BASE_URL"))
	}
	ollamaURL = strings.TrimRight(ollamaURL, "/")

	return Config{
		Port:                 getEnv("PORT", "8080"),
		DBPath:               getEnv("DB_PATH", "./coldreach.db"),
		OllamaURL:            ollamaURL,
		OllamaModel:          getEnv("OLLAMA_MODEL", "qwen2.5:3b"),
		OllamaTimeoutSec:     ollamaTimeoutSec,
		SMTPHost:             strings.TrimSpace(os.Getenv("SMTP_HOST")),
		SMTPPort:             getEnv("SMTP_PORT", "1025"),
		SMTPFrom:             getEnv("SMTP_FROM", "coldreach@localhost"),
		KeepaliveURL:         strings.TrimSpace(os.Getenv("KEEPALIVE_URL")),
		KeepaliveIntervalMin: interval,
		EnableBGVerifier:     enableBG,
		BGVerifyIntervalSec:  pacingSec,
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
