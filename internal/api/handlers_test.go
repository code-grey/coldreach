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
	"strconv"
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
	dbPath := filepath.Join(t.TempDir(), "zero_key_test.db")
	sqlDB, err := db.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	zeroCfg := config.Load()
	zeroCfg.DBPath = dbPath
	router, err := NewRouter(NewHandlerWithVerifier(zeroCfg, sqlDB, verifier.NewWithDeps(stubResolver{}, stubProber{})))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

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

func doReqWithSession(t *testing.T, router http.Handler, sessID, method, path string, body any) *httptest.ResponseRecorder {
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
	if sessID != "" {
		req.Header.Set("X-Session-ID", sessID)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestConcurrentSessionIsolationAcrossReviewers(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "zero_key_test.db")
	sqlDB, err := db.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	zeroCfg := config.Load()
	zeroCfg.DBPath = dbPath
	router, err := NewRouter(NewHandlerWithVerifier(zeroCfg, sqlDB, verifier.NewWithDeps(stubResolver{}, stubProber{})))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// Reviewer A parses their resume; Reviewer B parses a different resume.
	recA := doReqWithSession(t, router, "reviewer-alpha", http.MethodPost, "/api/profile/parse", map[string]any{
		"name":     "Alpha Candidate",
		"raw_text": "Alpha Candidate\nSkills: Go, Linux, eBPF\nProjects:\n1. Silo — Container runtime in Go.",
	})
	if recA.Code != http.StatusOK {
		t.Fatalf("session A parse failed: %d %s", recA.Code, recA.Body.String())
	}

	recB := doReqWithSession(t, router, "reviewer-beta", http.MethodPost, "/api/profile/parse", map[string]any{
		"name":     "Beta Candidate",
		"raw_text": "Beta Candidate\nSkills: Python, FastAPI, RAG\nProjects:\n1. VoiceBot — RAG assistant in Python.",
	})
	if recB.Code != http.StatusOK {
		t.Fatalf("session B parse failed: %d %s", recB.Code, recB.Body.String())
	}

	// Verify GET /api/profile/current returns distinct profiles per session.
	curA := doReqWithSession(t, router, "reviewer-alpha", http.MethodGet, "/api/profile/current", nil)
	curB := doReqWithSession(t, router, "reviewer-beta", http.MethodGet, "/api/profile/current", nil)
	if !strings.Contains(curA.Body.String(), "Alpha Candidate") || strings.Contains(curA.Body.String(), "Beta Candidate") {
		t.Fatalf("session A leaked or lost profile: %s", curA.Body.String())
	}
	if !strings.Contains(curB.Body.String(), "Beta Candidate") || strings.Contains(curB.Body.String(), "Alpha Candidate") {
		t.Fatalf("session B leaked or lost profile: %s", curB.Body.String())
	}

	// Reviewer A generates draft & logs test send; Reviewer B's tracker must stay empty,
	// and Reviewer B cannot mutate Reviewer A's draft or outreach row.
	genA := doReqWithSession(t, router, "reviewer-alpha", http.MethodPost, "/api/drafts/generate", map[string]any{
		"founder_id": "f_signoz_pranay",
		"tone":       "direct_technical",
	})
	if genA.Code != http.StatusOK {
		t.Fatalf("session A draft generate failed: %d %s", genA.Code, genA.Body.String())
	}
	var genResp struct {
		Draft DraftRecord `json:"draft"`
	}
	_ = json.Unmarshal(genA.Body.Bytes(), &genResp)

	sendA := doReqWithSession(t, router, "reviewer-alpha", http.MethodPost, "/api/outreach/send", map[string]any{
		"draft_id":       genResp.Draft.ID,
		"test_recipient": "alpha@example.com",
	})
	if sendA.Code != http.StatusOK {
		t.Fatalf("session A send failed: %d %s", sendA.Code, sendA.Body.String())
	}

	listB := doReqWithSession(t, router, "reviewer-beta", http.MethodGet, "/api/outreach", nil)
	if strings.Contains(listB.Body.String(), "alpha@example.com") {
		t.Fatalf("session B tracker saw session A outreach row: %s", listB.Body.String())
	}
	crossEdit := doReqWithSession(t, router, "reviewer-beta", http.MethodPut, "/api/drafts/1", map[string]any{
		"subject": "hijack",
		"body":    "hijack",
	})
	if crossEdit.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when session B tries editing session A draft, got %d", crossEdit.Code)
	}
}

func TestVerifyCacheHitAndCooldownGuard(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "zero_key_test.db")
	sqlDB, err := db.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	zeroCfg := config.Load()
	zeroCfg.DBPath = dbPath
	router, err := NewRouter(NewHandlerWithVerifier(zeroCfg, sqlDB, verifier.NewWithDeps(stubResolver{}, stubProber{})))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// 1. First verify populates 24h SQLite cache.
	rec1 := doReqWithSession(t, router, "cache-sess", http.MethodPost, "/api/founders/f_signoz_pranay/verify", map[string]any{})
	if rec1.Code != http.StatusOK {
		t.Fatalf("first verify failed: %d %s", rec1.Code, rec1.Body.String())
	}
	var res1 verifier.VerifyResult
	_ = json.Unmarshal(rec1.Body.Bytes(), &res1)
	if res1.Cached {
		t.Fatalf("first verify should not be cached")
	}

	// 2. Second verify without force hits SQLite cache immediately.
	rec2 := doReqWithSession(t, router, "cache-sess", http.MethodPost, "/api/founders/f_signoz_pranay/verify", map[string]any{})
	if rec2.Code != http.StatusOK {
		t.Fatalf("cached verify failed: %d %s", rec2.Code, rec2.Body.String())
	}
	var res2 verifier.VerifyResult
	_ = json.Unmarshal(rec2.Body.Bytes(), &res2)
	if !res2.Cached || len(res2.Trace) == 0 || res2.Trace[0].Stage != "cache" || res2.Trace[0].Status != "hit" {
		t.Fatalf("expected 24h SQLite cache hit on second verify, got %+v", res2)
	}

	// 3. Forced verify triggers 5s per-session cooldown on rapid repeat.
	recF1 := doReqWithSession(t, router, "cache-sess", http.MethodPost, "/api/founders/f_signoz_pranay/verify", map[string]any{"force": true})
	if recF1.Code != http.StatusOK {
		t.Fatalf("first forced verify failed: %d %s", recF1.Code, recF1.Body.String())
	}
	recF2 := doReqWithSession(t, router, "cache-sess", http.MethodPost, "/api/founders/f_signoz_pranay/verify", map[string]any{"force": true})
	if recF2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected HTTP 429 cooldown guard on rapid force re-check, got %d: %s", recF2.Code, recF2.Body.String())
	}
}

func TestSiblingFounderPatternBackfill(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "sibling_test.db")
	sqlDB, err := db.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	// Custom HTTP mock discovers pranay@signoz.io via Gravatar -> confirms first@ for signoz.
	v := verifier.NewWithOptions(verifier.VerifierOptions{
		Resolver: stubResolver{},
		HTTPDoer: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "gravatar") && strings.Contains(req.URL.Path, verifier.GravatarSHA256("pranay@signoz.io")) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("avatar"))}, nil
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
		}),
		GravatarBase: "https://gravatar.test",
	})

	res, cached, err := verifier.VerifyAndCache(ctx, sqlDB, v, "f_signoz_pranay", false, true)
	if err != nil || cached {
		t.Fatalf("VerifyAndCache failed: err=%v cached=%v", err, cached)
	}
	if res.InferredFormat != "first@" {
		t.Fatalf("expected inferred_format=first@, got %q", res.InferredFormat)
	}

	var siblingConf, siblingFmt, siblingSrc string
	err = sqlDB.QueryRowContext(ctx, `
		SELECT email_confidence, confirmed_format, discovered_source
		FROM founders WHERE id = 'f_signoz_ankit'`).
		Scan(&siblingConf, &siblingFmt, &siblingSrc)
	if err != nil {
		t.Fatalf("query sibling f_signoz_ankit: %v", err)
	}
	if siblingConf != verifier.ConfPatternConfirmedMX || siblingFmt != "first@" || siblingSrc != "same_org_cache" {
		t.Fatalf("sibling backfill mismatch: conf=%q fmt=%q src=%q",
			siblingConf, siblingFmt, siblingSrc)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

func TestSecurityRedactionRateLimitCSRFAndTransientPreservation(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "sec_test.db")
	sqlDB, err := db.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	cfg := config.Config{
		Port:        "0",
		DBPath:      dbPath,
		OllamaURL:   "http://127.0.0.1:11434",
		OllamaModel: "qwen2.5:3b",
		SMTPHost:    "smtp.internal.secret",
		SMTPPort:    "1025",
		SMTPFrom:    "coldreach@localhost",
	}
	v := verifier.NewWithDeps(stubResolver{}, stubProber{})
	h := NewHandlerWithVerifier(cfg, sqlDB, v)
	router, err := NewRouter(h)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// 1. /api/doctor must redact ollama.url and smtp.host.
	docRec := doReq(t, router, http.MethodGet, "/api/doctor", nil)
	if docRec.Code != http.StatusOK {
		t.Fatalf("GET /api/doctor = %d", docRec.Code)
	}
	if strings.Contains(docRec.Body.String(), "11434") || strings.Contains(docRec.Body.String(), "smtp.internal.secret") {
		t.Fatalf("/api/doctor leaked internal host/URL: %s", docRec.Body.String())
	}

	// 2. Verify cooldown cannot be bypassed by rotating X-Session-ID, and 404 doesn't consume quota.
	rec404 := doReqWithSession(t, router, "sess-rot-1", http.MethodPost, "/api/founders/missing_id/verify", map[string]any{"force": true})
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown founder, got %d", rec404.Code)
	}
	recOK := doReqWithSession(t, router, "sess-rot-1", http.MethodPost, "/api/founders/f_signoz_pranay/verify", map[string]any{"force": true})
	if recOK.Code != http.StatusOK {
		t.Fatalf("first verify failed: %d %s", recOK.Code, recOK.Body.String())
	}
	recBypass := doReqWithSession(t, router, "sess-rot-2", http.MethodPost, "/api/founders/f_signoz_pranay/verify", map[string]any{"force": true})
	if recBypass.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when rotating X-Session-ID from same IP, got %d", recBypass.Code)
	}

	// 3. Cross-origin Origin mismatch on POST rejected with 403.
	reqCSRF := httptest.NewRequest(http.MethodPost, "/api/profile/sample/systems", nil)
	reqCSRF.Host = "coldreach.fly.dev"
	reqCSRF.Header.Set("Origin", "https://evil.example")
	recCSRF := httptest.NewRecorder()
	router.ServeHTTP(recCSRF, reqCSRF)
	if recCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin mutation, got %d", recCSRF.Code)
	}

	// 4. VerifyAndCache does not downgrade verified confidence or wipe cached discovery on transient DNS failure.
	liveV := verifier.NewWithOptions(verifier.VerifierOptions{
		Resolver: stubResolver{},
		HTTPDoer: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "gravatar") && strings.Contains(req.URL.Path, verifier.GravatarSHA256("vishnu@ente.io")) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("avatar"))}, nil
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
		}),
		GravatarBase: "https://gravatar.test",
	})
	firstRes, _, err := verifier.VerifyAndCache(ctx, sqlDB, liveV, "f_ente_vishnu", true, true)
	if err != nil || firstRes.Confidence != verifier.ConfVerifiedGravatarHTTP {
		t.Fatalf("expected Gravatar verified initially, got conf=%q err=%v", firstRes.Confidence, err)
	}

	// Simulate transient DNS failure on next non-deep sweep: confidence, MX, GravatarHit, and SMTPProbe must be preserved.
	emptyDNSV := verifier.NewWithOptions(verifier.VerifierOptions{Resolver: emptyMXResolver{}})
	secondRes, _, err := verifier.VerifyAndCache(ctx, sqlDB, emptyDNSV, "f_ente_vishnu", false, true)
	if err != nil || secondRes.Confidence != verifier.ConfVerifiedGravatarHTTP || secondRes.GravatarHit == "" || secondRes.MXProvider == "None" {
		t.Fatalf("transient DNS failure wiped prior verified state: %+v err=%v", secondRes, err)
	}
}

func TestProfileUploadReturnsParseModeAndCappedRawTextWithoutPersistingToSQLite(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "zero_key_test.db")
	sqlDB, err := db.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	zeroCfg := config.Load()
	zeroCfg.DBPath = dbPath
	router, err := NewRouter(NewHandlerWithVerifier(zeroCfg, sqlDB, verifier.NewWithDeps(stubResolver{}, stubProber{})))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	longResume := "VIDHAN KUMAR SINGH\nTECHNICAL SKILLS\nC++, OpenGL, Godot\nTECHNICAL PROJECTS\nAetherEngine | C++, OpenGL\nBuilt 3D PBR renderer.\n" + strings.Repeat("A", 20000)
	rec := doReqWithSession(t, router, "sess-upload-ref", http.MethodPost, "/api/profile/upload", map[string]any{
		"raw_text": longResume,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/profile/upload = %d: %s", rec.Code, rec.Body.String())
	}

	var uploaded profile.Profile
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatalf("unmarshal upload response: %v", err)
	}
	if uploaded.ParseMode != "heuristic" {
		t.Fatalf("expected parse_mode='heuristic', got %q", uploaded.ParseMode)
	}
	if len(uploaded.RawText) != 16<<10 {
		t.Fatalf("expected response raw_text capped at 16 KB (%d), got %d", 16<<10, len(uploaded.RawText))
	}

	// Ensure GET /api/profile/current returns empty raw_text (never persisted to SQLite).
	curRec := doReqWithSession(t, router, "sess-upload-ref", http.MethodGet, "/api/profile/current", nil)
	if curRec.Code != http.StatusOK {
		t.Fatalf("GET /api/profile/current = %d", curRec.Code)
	}
	var fetched profile.Profile
	if err := json.Unmarshal(curRec.Body.Bytes(), &fetched); err != nil {
		t.Fatalf("unmarshal fetched profile: %v", err)
	}
	if fetched.RawText != "" {
		t.Fatalf("expected SQLite profile raw_text to stay empty, got %d bytes", len(fetched.RawText))
	}
}

func TestEnvVarOllamaPrecedenceZeroKeyDoctorAndSessionIsolation(t *testing.T) {
	t.Setenv("OLLAMA_URL", "")
	t.Setenv("OLLAMA_BASE_URL", "")
	t.Setenv("OLLAMA_TIMEOUT_SEC", "")
	t.Setenv("SMTP_HOST", "")
	emptyCfg := config.Load()
	if emptyCfg.OllamaURL != "" || emptyCfg.SMTPHost != "" || emptyCfg.OllamaTimeoutSec != 45 {
		t.Fatalf("expected unconfigured zero-key config, got %+v", emptyCfg)
	}

	t.Setenv("OLLAMA_BASE_URL", "http://127.0.0.1:11435/")
	t.Setenv("OLLAMA_TIMEOUT_SEC", "60")
	baseCfg := config.Load()
	if baseCfg.OllamaURL != "http://127.0.0.1:11435" || baseCfg.OllamaTimeoutSec != 60 {
		t.Fatalf("expected OLLAMA_BASE_URL fallback and timeout=60, got %+v", baseCfg)
	}

	t.Setenv("OLLAMA_URL", "http://127.0.0.1:11434/")
	bothCfg := config.Load()
	if bothCfg.OllamaURL != "http://127.0.0.1:11434" {
		t.Fatalf("expected OLLAMA_URL precedence over OLLAMA_BASE_URL, got %+v", bothCfg)
	}

	t.Setenv("OLLAMA_URL", "")
	t.Setenv("OLLAMA_BASE_URL", "")

	dbPath := filepath.Join(t.TempDir(), "zero_key_test.db")
	sqlDB, err := db.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	zeroCfg := config.Load()
	zeroCfg.DBPath = dbPath
	router, err := NewRouter(NewHandlerWithVerifier(zeroCfg, sqlDB, verifier.NewWithDeps(stubResolver{}, stubProber{})))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// 1. /api/doctor in unconfigured zero-key mode
	docRec := doReq(t, router, http.MethodGet, "/api/doctor", nil)
	if docRec.Code != http.StatusOK {
		t.Fatalf("GET /api/doctor = %d", docRec.Code)
	}
	var docRep struct {
		InferenceMode string `json:"inference_mode"`
		Ollama        struct {
			Configured bool `json:"configured"`
			Reachable  bool `json:"reachable"`
		} `json:"ollama"`
		SMTP struct {
			Configured bool `json:"configured"`
		} `json:"smtp"`
	}
	if err := json.Unmarshal(docRec.Body.Bytes(), &docRep); err != nil {
		t.Fatalf("unmarshal doctor: %v", err)
	}
	if docRep.Ollama.Configured || docRep.Ollama.Reachable || docRep.SMTP.Configured || docRep.InferenceMode != "fallback" {
		t.Fatalf("expected unconfigured fallback doctor state, got %+v", docRep)
	}

	// 2. GET /api/startups returns all 30 seeded startups
	stRec := doReq(t, router, http.MethodGet, "/api/startups", nil)
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET /api/startups = %d: %s", stRec.Code, stRec.Body.String())
	}
	var stResp struct {
		Count    int               `json:"count"`
		Startups []matcher.Startup `json:"startups"`
	}
	if err := json.Unmarshal(stRec.Body.Bytes(), &stResp); err != nil {
		t.Fatalf("unmarshal startups: %v", err)
	}
	if stResp.Count != 30 || len(stResp.Startups) != 30 {
		t.Fatalf("expected 30 seeded startups, got count=%d len=%d", stResp.Count, len(stResp.Startups))
	}

	// 3. Session A uploads profile, generates draft, and logs outreach; Session B sees empty state.
	upA := doReqWithSession(t, router, "sess-a", http.MethodPost, "/api/profile/upload", map[string]any{
		"raw_text": "VIDHAN KUMAR SINGH\nTECHNICAL SKILLS\nGo, C++, Docker\nTECHNICAL PROJECTS\nAetherEngine | Go, Docker\nBuilt distributed runner.",
	})
	if upA.Code != http.StatusOK {
		t.Fatalf("Session A upload failed: %d %s", upA.Code, upA.Body.String())
	}
	genA := doReqWithSession(t, router, "sess-a", http.MethodPost, "/api/drafts/generate", map[string]any{
		"founder_id": "f_signoz_pranay",
		"tone":       "direct_technical",
	})
	if genA.Code != http.StatusOK {
		t.Fatalf("Session A draft failed: %d %s", genA.Code, genA.Body.String())
	}
	var genResp struct {
		Draft DraftRecord `json:"draft"`
	}
	_ = json.Unmarshal(genA.Body.Bytes(), &genResp)
	sendA := doReqWithSession(t, router, "sess-a", http.MethodPost, "/api/outreach/send", map[string]any{
		"draft_id":       genResp.Draft.ID,
		"test_recipient": "me@test.local",
	})
	if sendA.Code != http.StatusOK {
		t.Fatalf("Session A outreach send failed: %d %s", sendA.Code, sendA.Body.String())
	}
	var sendResp struct {
		Outreach outreach.Item `json:"outreach"`
	}
	_ = json.Unmarshal(sendA.Body.Bytes(), &sendResp)

	// Session B sees null profile, empty outreach tracker, and cannot patch Session A's row.
	profB := doReqWithSession(t, router, "sess-b", http.MethodGet, "/api/profile/current", nil)
	if profB.Code != http.StatusOK || strings.TrimSpace(profB.Body.String()) != "null" {
		t.Fatalf("Session B leaked profile: %d %s", profB.Code, profB.Body.String())
	}
	outB := doReqWithSession(t, router, "sess-b", http.MethodGet, "/api/outreach", nil)
	if outB.Code != http.StatusOK {
		t.Fatalf("Session B outreach failed: %d", outB.Code)
	}
	var listB struct {
		Items []outreach.Item `json:"items"`
	}
	_ = json.Unmarshal(outB.Body.Bytes(), &listB)
	if len(listB.Items) != 0 {
		t.Fatalf("Session B saw Session A outreach items: %+v", listB.Items)
	}
	patchB := doReqWithSession(t, router, "sess-b", http.MethodPatch, "/api/outreach/"+strconv.FormatInt(sendResp.Outreach.ID, 10), map[string]any{
		"status": "replied",
	})
	if patchB.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when Session B updates Session A outreach row, got %d", patchB.Code)
	}
}

type emptyMXResolver struct{}

func (emptyMXResolver) LookupMX(_ context.Context, _ string) ([]*net.MX, error) { return nil, nil }
func (emptyMXResolver) LookupTXT(_ context.Context, _ string) ([]string, error) {
	return nil, nil
}
