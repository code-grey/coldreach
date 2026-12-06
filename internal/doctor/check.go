package doctor

import (
	"context"
	"database/sql"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"coldreach/internal/config"
	"coldreach/internal/verifier"
)

var doctorHTTPClient = &http.Client{Timeout: 2 * time.Second}

// OllamaStatus describes local Ollama availability (internal URL redacted).
type OllamaStatus struct {
	Configured bool   `json:"configured"`
	Reachable  bool   `json:"reachable"`
	Model      string `json:"model"`
}

// SMTPStatus describes SMTP relay configuration (internal host redacted).
type SMTPStatus struct {
	Configured bool `json:"configured"`
}

// Report captures runtime capability diagnostics for /api/doctor and --doctor.
type Report struct {
	PDFToText          bool            `json:"pdftotext"`
	SQLiteWAL          bool            `json:"sqlite_wal"`
	Ollama             OllamaStatus    `json:"ollama"`
	SMTP               SMTPStatus      `json:"smtp"`
	Port25Open         bool            `json:"port_25_open"`
	InferenceMode      string          `json:"inference_mode"`
	BackgroundVerifier *verifier.Stats `json:"background_verifier,omitempty"`
}

// Check inspects local dependencies and optional runtime services.
func Check(ctx context.Context, cfg config.Config, db *sql.DB, probePort25 bool) Report {
	_, pdfErr := exec.LookPath("pdftotext")

	walOK := false
	if db != nil {
		var mode string
		if err := db.QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&mode); err == nil {
			walOK = strings.EqualFold(strings.TrimSpace(mode), "wal")
		}
	}

	var (
		ollamaOK bool
		port25   bool
		wg       sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ollamaOK = CheckOllama(ctx, cfg.OllamaURL)
	}()

	if probePort25 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := net.Dialer{Timeout: 1200 * time.Millisecond}
			if conn, err := d.DialContext(ctx, "tcp", "gmail-smtp-in.l.google.com:25"); err == nil {
				_ = conn.Close()
				port25 = true
			}
		}()
	}
	wg.Wait()

	mode := "fallback"
	if ollamaOK {
		mode = "ollama"
	}

	return Report{
		PDFToText: pdfErr == nil,
		SQLiteWAL: walOK,
		Ollama: OllamaStatus{
			Configured: strings.TrimSpace(cfg.OllamaURL) != "",
			Reachable:  ollamaOK,
			Model:      cfg.OllamaModel,
		},
		SMTP: SMTPStatus{
			Configured: strings.TrimSpace(cfg.SMTPHost) != "",
		},
		Port25Open:    port25,
		InferenceMode: mode,
	}
}

// CheckOllama pings the Ollama tags endpoint with a tight timeout.
func CheckOllama(ctx context.Context, ollamaURL string) bool {
	if strings.TrimSpace(ollamaURL) == "" {
		return false
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(checkCtx, http.MethodGet, strings.TrimRight(ollamaURL, "/")+"/api/tags", nil)
	if err != nil {
		return false
	}
	resp, err := doctorHTTPClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}
