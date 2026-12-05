package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"coldreach/internal/config"
	"coldreach/internal/db"
	"coldreach/internal/drafter"
	"coldreach/internal/matcher"
	"coldreach/internal/outreach"
	"coldreach/internal/profile"
	"coldreach/internal/verifier"
)

type stubResolver struct{}

func (stubResolver) LookupMX(_ context.Context, _ string) ([]*net.MX, error) {
	return []*net.MX{{Host: "aspmx.l.google.com.", Pref: 1}}, nil
}

func (stubResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if strings.HasPrefix(name, "_dmarc.") {
		return []string{"v=DMARC1; p=reject;"}, nil
	}
	return []string{"v=spf1 include:_spf.google.com ~all"}, nil
}

type stubProber struct{}

func (stubProber) Probe(_ context.Context, _, _ string) string { return "port_25_blocked" }

func setupTestServer(t *testing.T) (http.Handler, func()) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "api_test.db")
	sqlDB, err := db.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}

	cfg := config.Config{
		Port:        "0",
		DBPath:      dbPath,
		OllamaURL:   "http://127.0.0.1:1", // unreachable -> guarantees deterministic fallback
		OllamaModel: "qwen2.5:3b",
		SMTPFrom:    "coldreach@localhost",
	}
	v := verifier.NewWithDeps(stubResolver{}, stubProber{})
	h := NewHandlerWithVerifier(cfg, sqlDB, v)
	router, err := NewRouter(h)
	if err != nil {
		_ = sqlDB.Close()
		t.Fatalf("NewRouter: %v", err)
	}
	return router, func() { _ = sqlDB.Close() }
}

func doReq(t *testing.T, router http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestEndToEndColdReachAPIFlow(t *testing.T) {
	router, cleanup := setupTestServer(t)
	defer cleanup()

	// 1. /healthz & /api/doctor
	if rec := doReq(t, router, http.MethodGet, "/healthz", nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz = %d", rec.Code)
	}
	rec := doReq(t, router, http.MethodGet, "/api/doctor", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/doctor = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"inference_mode":"fallback"`) {
		t.Fatalf("expected fallback inference_mode, got %s", rec.Body.String())
	}

	// 2. GET /api/profile/current initially returns null
	rec = doReq(t, router, http.MethodGet, "/api/profile/current", nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "null" {
		t.Fatalf("expected null initial profile, got %d %q", rec.Code, rec.Body.String())
	}

	// 3. Reject non-PDF uploaded as .pdf (magic-byte check)
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormFile("file", "fake_resume.pdf")
	_, _ = fw.Write([]byte("Not a real PDF file at all"))
	_ = mw.Close()
	mpReq := httptest.NewRequest(http.MethodPost, "/api/profile/parse", &mpBuf)
	mpReq.Header.Set("Content-Type", mw.FormDataContentType())
	mpRec := httptest.NewRecorder()
	router.ServeHTTP(mpRec, mpReq)
	if mpRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on fake PDF upload, got %d: %s", mpRec.Code, mpRec.Body.String())
	}

	// 4. Parse plain text JSON profile + update via PUT
	rec = doReq(t, router, http.MethodPost, "/api/profile/parse", map[string]any{
		"raw_text":         "Meera Iyer\nEducation: B.Tech CS, IIT Madras\nSkills: Go, eBPF, ClickHouse, Docker, Kubernetes\nProjects:\n1. kernelflow: eBPF latency profiler in Go and Linux",
		"target_roles":     []string{"Systems Intern"},
		"proudest_project": "sqlwal: Embedded WAL replicator in Go",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/profile/parse = %d: %s", rec.Code, rec.Body.String())
	}
	var parsedProf profile.Profile
	if err := json.Unmarshal(rec.Body.Bytes(), &parsedProf); err != nil {
		t.Fatalf("unmarshal parsed profile: %v", err)
	}
	if parsedProf.ID == 0 || parsedProf.Name != "Meera Iyer" {
		t.Fatalf("unexpected parsed profile: %+v", parsedProf)
	}

	// 5. Load sample 'systems' profile & update Fact Chips (preserving raw_text when omitted)
	rec = doReq(t, router, http.MethodPost, "/api/profile/sample/systems", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/profile/sample/systems = %d: %s", rec.Code, rec.Body.String())
	}
	var sysProf profile.Profile
	_ = json.Unmarshal(rec.Body.Bytes(), &sysProf)
	origRaw := sysProf.RawText
	sysProf.RawText = ""
	sysProf.Skills = append(sysProf.Skills, "ClickHouse")
	rec = doReq(t, router, http.MethodPut, "/api/profile/current", sysProf)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ClickHouse") {
		t.Fatalf("PUT /api/profile/current failed: %d %s", rec.Code, rec.Body.String())
	}
	var updatedProf profile.Profile
	_ = json.Unmarshal(rec.Body.Bytes(), &updatedProf)
	if updatedProf.RawText != origRaw {
		t.Fatalf("expected PUT /api/profile/current to preserve raw_text when omitted")
	}

	// 6. Ranked matches + sector=all + sector/query filter
	if rec = doReq(t, router, http.MethodGet, "/api/matches?sector=all", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "signoz.io") {
		t.Fatalf("expected sector=all to return full match list, got %d", rec.Code)
	}
	rec = doReq(t, router, http.MethodGet, "/api/matches?sector=DevTools&q=SigNoz", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/matches = %d: %s", rec.Code, rec.Body.String())
	}
	var matchResp struct {
		ProfileID int64                 `json:"profile_id"`
		Matches   []matcher.MatchResult `json:"matches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &matchResp); err != nil {
		t.Fatalf("unmarshal matches: %v", err)
	}
	if len(matchResp.Matches) == 0 || matchResp.Matches[0].Startup.Domain != "signoz.io" {
		t.Fatalf("expected SigNoz match, got %+v", matchResp.Matches)
	}
	founderID := matchResp.Matches[0].Founder.ID

	// 7. Verify founder MX/SPF/DMARC & check persistence on GET /api/founders/{id}
	rec = doReq(t, router, http.MethodPost, "/api/founders/"+founderID+"/verify", map[string]any{"deep_probe": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/founders/%s/verify = %d: %s", founderID, rec.Code, rec.Body.String())
	}
	var verRes verifier.VerifyResult
	_ = json.Unmarshal(rec.Body.Bytes(), &verRes)
	if verRes.MXProvider != "Google Workspace" || !verRes.SPF || !verRes.DMARC || verRes.SMTPProbe != "port_25_blocked" {
		t.Fatalf("unexpected verify response: %+v", verRes)
	}

	rec = doReq(t, router, http.MethodGet, "/api/founders/"+founderID, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mx_provider":"Google Workspace"`) {
		t.Fatalf("expected persisted MX provider on GET founder: %d %s", rec.Code, rec.Body.String())
	}

	// 8. Generate draft + edit draft + re-lint
	rec = doReq(t, router, http.MethodPost, "/api/drafts/generate", map[string]any{
		"founder_id": founderID,
		"tone":       "direct_technical",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/drafts/generate = %d: %s", rec.Code, rec.Body.String())
	}
	var genResp struct {
		Draft       DraftRecord        `json:"draft"`
		SharedFacts []string           `json:"shared_facts"`
		Lint        drafter.LintResult `json:"lint"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &genResp); err != nil {
		t.Fatalf("unmarshal draft generate: %v", err)
	}
	if genResp.Draft.ID == 0 || !genResp.Lint.OK || len(genResp.SharedFacts) == 0 {
		t.Fatalf("unexpected generate response: %+v", genResp)
	}

	// Edit draft with a banned word and confirm linter flags it on PUT
	rec = doReq(t, router, http.MethodPut, "/api/drafts/1", map[string]any{
		"subject": genResp.Draft.Subject,
		"body":    genResp.Draft.Body + "\n\nI am passionate about SigNoz.",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/drafts/1 = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"ok":false`) || !strings.Contains(rec.Body.String(), `"passionate"`) {
		t.Fatalf("expected linter to flag banned word on PUT, got %s", rec.Body.String())
	}

	// 9. Hard Email Safety Lock rejects startup domain
	rec = doReq(t, router, http.MethodPost, "/api/outreach/send", map[string]any{
		"draft_id":       genResp.Draft.ID,
		"test_recipient": "pranay@signoz.io",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 safety lock for signoz.io, got %d: %s", rec.Code, rec.Body.String())
	}

	// 10. Allowed test recipient logs test_sent in preview_only mode
	rec = doReq(t, router, http.MethodPost, "/api/outreach/send", map[string]any{
		"draft_id":       genResp.Draft.ID,
		"test_recipient": "candidate.demo@example.com",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/outreach/send = %d: %s", rec.Code, rec.Body.String())
	}
	var sendResp struct {
		Outreach    outreach.Item `json:"outreach"`
		MIMEPreview string        `json:"mime_preview"`
		MailtoURL   string        `json:"mailto_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sendResp)
	if sendResp.Outreach.DeliveryMode != "preview_only" || sendResp.Outreach.Status != "test_sent" || sendResp.Outreach.FollowupDueAt == "" {
		t.Fatalf("unexpected outreach item: %+v", sendResp.Outreach)
	}
	if !strings.HasPrefix(sendResp.MailtoURL, "mailto:candidate.demo@example.com?") {
		t.Fatalf("unexpected mailto_url: %s", sendResp.MailtoURL)
	}

	// 11. List & PATCH outreach item
	rec = doReq(t, router, http.MethodGet, "/api/outreach?status=test_sent", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SigNoz") {
		t.Fatalf("GET /api/outreach = %d: %s", rec.Code, rec.Body.String())
	}

	rec = doReq(t, router, http.MethodPatch, "/api/outreach/1", map[string]any{
		"status":          "Coffee Chat",
		"notes":           "Positive reply; scheduling coffee chat",
		"followup_due_at": "2026-12-12",
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"coffee_chat"`) {
		t.Fatalf("PATCH /api/outreach/1 = %d: %s", rec.Code, rec.Body.String())
	}
	if rec = doReq(t, router, http.MethodPatch, "/api/outreach/1", map[string]any{"followup_due_at": "bad-date"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid followup_due_at, got %d", rec.Code)
	}

	// 12. Unknown /api/* returns JSON 404; SPA routes serve index.html
	if rec = doReq(t, router, http.MethodGet, "/api/nonexistent", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown /api route, got %d", rec.Code)
	}
	if rec = doReq(t, router, http.MethodGet, "/matches", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ColdReach") {
		t.Fatalf("expected SPA index.html fallback on /matches, got %d %s", rec.Code, rec.Body.String())
	}
}
