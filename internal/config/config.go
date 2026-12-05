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
	SMTPHost             string
	SMTPPort             string
	SMTPFrom             string
	KeepaliveURL         string
	KeepaliveIntervalMin int
}

// Load reads environment variables with sensible zero-key defaults.
func Load() Config {
	interval := 14
	if raw := strings.TrimSpace(os.Getenv("KEEPALIVE_INTERVAL_MIN")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			interval = v
		}
	}

	return Config{
		Port:                 getEnv("PORT", "8080"),
		DBPath:               getEnv("DB_PATH", "./coldreach.db"),
		OllamaURL:            strings.TrimRight(getEnv("OLLAMA_URL", "http://localhost:11434"), "/"),
		OllamaModel:          getEnv("OLLAMA_MODEL", "qwen2.5:3b"),
		SMTPHost:             strings.TrimSpace(os.Getenv("SMTP_HOST")),
		SMTPPort:             getEnv("SMTP_PORT", "1025"),
		SMTPFrom:             getEnv("SMTP_FROM", "coldreach@localhost"),
		KeepaliveURL:         strings.TrimSpace(os.Getenv("KEEPALIVE_URL")),
		KeepaliveIntervalMin: interval,
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
