package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"coldreach/data"
	"coldreach/internal/config"
	"coldreach/internal/doctor"
	"coldreach/internal/drafter"
	"coldreach/internal/matcher"
	"coldreach/internal/outreach"
	"coldreach/internal/profile"
	"coldreach/internal/verifier"
)

const (
	maxJSONBodyBytes = 1 << 20 // 1 MB
	maxRawTextBytes  = 512 << 10
)

var errPayloadTooLarge = errors.New("request payload exceeds maximum allowed size")

// Handler bundles dependencies for all HTTP JSON handlers.
type Handler struct {
	cfg             config.Config
	db              *sql.DB
	verifier        *verifier.Verifier
	scheduler       *verifier.Scheduler
	sender          outreach.Sender
	cooldownMu      sync.Mutex
	verifyCooldowns map[string]time.Time
}

// NewHandler constructs an API Handler with default DNS verifier, paced sweeper, and configured SMTP sender.
func NewHandler(cfg config.Config, db *sql.DB) *Handler {
	v := verifier.New()
	return &Handler{
		cfg:       cfg,
		db:        db,
		verifier:  v,
		scheduler: verifier.NewScheduler(db, v, cfg.EnableBGVerifier, cfg.BGVerifyIntervalSec),
		sender: outreach.Sender{
			SMTPHost: cfg.SMTPHost,
			SMTPPort: cfg.SMTPPort,
			SMTPFrom: cfg.SMTPFrom,
		},
		verifyCooldowns: make(map[string]time.Time),
	}
}

// NewHandlerWithVerifier allows injecting a deterministic verifier for tests.
func NewHandlerWithVerifier(cfg config.Config, db *sql.DB, v *verifier.Verifier) *Handler {
	h := NewHandler(cfg, db)
	if v != nil {
		h.verifier = v
		h.scheduler = verifier.NewScheduler(db, v, cfg.EnableBGVerifier, cfg.BGVerifyIntervalSec)
	}
	return h
}

// StartBackgroundSweeper starts the paced 1-founder-per-interval background verification loop.
func (h *Handler) StartBackgroundSweeper(ctx context.Context) {
	if h.scheduler != nil {
		h.scheduler.Start(ctx)
	}
}

// WaitBackgroundSweeper waits until the background verifier exits on shutdown.
func (h *Handler) WaitBackgroundSweeper() {
	if h.scheduler != nil {
		h.scheduler.Wait()
	}
}

// DraftRecord mirrors a row in the drafts table.
type DraftRecord struct {
	ID             int64                 `json:"id"`
	ProfileID      int64                 `json:"profile_id"`
	FounderID      string                `json:"founder_id"`
	MatchScore     int                   `json:"match_score"`
	MatchReasons   []matcher.MatchReason `json:"match_reasons"`
	Tone           string                `json:"tone"`
	Length         string                `json:"length"`
	Subject        string                `json:"subject"`
	Body           string                `json:"body"`
	GenerationMode string                `json:"generation_mode"`
	UpdatedAt      string                `json:"updated_at"`
}

func (h *Handler) Healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) Doctor(w http.ResponseWriter, r *http.Request) {
	rep := doctor.Check(r.Context(), h.cfg, h.db, false)
	if h.scheduler != nil {
		st := h.scheduler.Stats(r.Context())
		rep.BackgroundVerifier = &st
	}
	writeJSON(w, http.StatusOK, rep)
}

func (h *Handler) ParseProfile(w http.ResponseWriter, r *http.Request) {
	ct := strings.ToLower(r.Header.Get("Content-Type"))

	var (
		rawText   string
		overrides profile.ParseOverrides
	)

	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, profile.MaxPDFBytes+(1<<20))
		if err := r.ParseMultipartForm(profile.MaxPDFBytes); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "upload exceeds 5 MB limit")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid multipart form payload")
			return
		}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
		}

		overrides.Name = strings.TrimSpace(r.FormValue("name"))
		overrides.Email = strings.TrimSpace(r.FormValue("email"))
		overrides.ProudestProject = strings.TrimSpace(r.FormValue("proudest_project"))
		overrides.TargetRoles = splitCommaList(r.FormValue("target_roles"))

		file, _, err := r.FormFile("file")
		if err == nil {
			defer file.Close()
			dataBytes, readErr := io.ReadAll(io.LimitReader(file, profile.MaxPDFBytes+1))
			if readErr != nil {
				writeError(w, http.StatusBadRequest, "failed to read uploaded file")
				return
			}
			extracted, extErr := profile.ExtractPDFText(r.Context(), dataBytes)
			if extErr != nil {
				switch {
				case errors.Is(extErr, profile.ErrPDFTooLarge):
					writeError(w, http.StatusRequestEntityTooLarge, extErr.Error())
				case errors.Is(extErr, profile.ErrInvalidPDFMagic):
					writeError(w, http.StatusBadRequest, extErr.Error())
				case errors.Is(extErr, profile.ErrPDFTooShort), errors.Is(extErr, profile.ErrPDFExtractorUnavailable):
					writeError(w, http.StatusUnprocessableEntity, extErr.Error())
				default:
					writeError(w, http.StatusUnprocessableEntity, "could not extract PDF text; please paste plain text instead")
				}
				return
			}
			rawText = extracted
		} else if errors.Is(err, http.ErrMissingFile) {
			rawText = strings.TrimSpace(r.FormValue("raw_text"))
			if len(rawText) > maxRawTextBytes {
				writeError(w, http.StatusRequestEntityTooLarge, "resume text exceeds 512 KB limit")
				return
			}
		} else {
			writeError(w, http.StatusBadRequest, "failed to parse uploaded file field")
			return
		}
	} else {
		var body struct {
			RawText         string   `json:"raw_text"`
			Name            string   `json:"name"`
			Email           string   `json:"email"`
			TargetRoles     []string `json:"target_roles"`
			ProudestProject string   `json:"proudest_project"`
		}
		if err := decodeJSONBody(w, r, &body); err != nil {
			writeJSONDecodeError(w, err)
			return
		}
		rawText = strings.TrimSpace(body.RawText)
		if len(rawText) > maxRawTextBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "resume text exceeds 512 KB limit")
			return
		}
		overrides = profile.ParseOverrides{
			Name:            strings.TrimSpace(body.Name),
			Email:           strings.TrimSpace(body.Email),
			TargetRoles:     body.TargetRoles,
			ProudestProject: strings.TrimSpace(body.ProudestProject),
		}
	}

	if len(rawText) < 20 {
		writeError(w, http.StatusBadRequest, "provide a valid PDF or at least 20 characters of resume text")
		return
	}

	ollamaURL := ""
	if doctor.CheckOllama(r.Context(), h.cfg.OllamaURL) {
		ollamaURL = h.cfg.OllamaURL
	}
	sessID := sessionIDFromRequest(r)
	parsed, parseMode := profile.ParseProfile(r.Context(), rawText, overrides, ollamaURL, h.cfg.OllamaModel)

	// Return raw_text (capped at 16 KB) in memory only; never persist uploaded CV raw text to SQLite.
	parsedForDB := parsed
	parsedForDB.RawText = ""
	saved, err := h.insertProfile(r.Context(), sessID, parsedForDB)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save parsed profile")
		return
	}
	saved.RawText = capUTF8Bytes(strings.TrimSpace(rawText), 16<<10)
	saved.ParseMode = parseMode
	writeJSON(w, http.StatusOK, saved)
}

func capUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	b := []byte(s)[:maxBytes]
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b)
}

func (h *Handler) LoadSampleProfile(w http.ResponseWriter, r *http.Request) {
	key := strings.ToLower(strings.TrimSpace(r.PathValue("key")))
	var samples map[string]profile.Profile
	if err := json.Unmarshal(data.SampleProfilesJSON, &samples); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load sample profiles")
		return
	}
	sample, ok := samples[key]
	if !ok {
		writeError(w, http.StatusNotFound, "unknown sample profile key; expected 'systems' or 'fullstack'")
		return
	}

	sessID := sessionIDFromRequest(r)
	saved, err := h.insertProfile(r.Context(), sessID, sample)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save sample profile")
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (h *Handler) GetCurrentProfile(w http.ResponseWriter, r *http.Request) {
	sessID := sessionIDFromRequest(r)
	prof, found, err := h.fetchLatestProfile(r.Context(), sessID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch profile")
		return
	}
	if !found {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	writeJSON(w, http.StatusOK, prof)
}

func (h *Handler) UpdateCurrentProfile(w http.ResponseWriter, r *http.Request) {
	sessID := sessionIDFromRequest(r)
	var payload profile.Profile
	if err := decodeJSONBody(w, r, &payload); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(payload.Name) == "" {
		payload.Name = "Engineering Candidate"
	}
	normalizeProfileSlices(&payload)

	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to open profile transaction")
		return
	}
	defer func() { _ = tx.Rollback() }()

	existing, found, err := h.scanSingleProfile(tx.QueryRowContext(r.Context(), `
		SELECT id, name, email, headline, education_json, companies_json, skills_json, projects_json, interests_json, target_roles_json, raw_text, updated_at
		FROM profiles WHERE session_id = ? ORDER BY id DESC LIMIT 1
	`, sessID))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load active profile")
		return
	}

	var savedID int64
	if !found {
		if strings.TrimSpace(payload.RawText) == "" {
			payload.RawText = synthesizeProfileText(payload)
		}
		eduJ, _ := json.Marshal(payload.Education)
		compJ, _ := json.Marshal(payload.Companies)
		skillJ, _ := json.Marshal(payload.Skills)
		projJ, _ := json.Marshal(payload.Projects)
		intJ, _ := json.Marshal(payload.Interests)
		roleJ, _ := json.Marshal(payload.TargetRoles)
		res, insErr := tx.ExecContext(r.Context(), `
			INSERT INTO profiles (session_id, name, email, headline, education_json, companies_json, skills_json, projects_json, interests_json, target_roles_json, raw_text, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		`, sessID, payload.Name, payload.Email, payload.Headline, string(eduJ), string(compJ), string(skillJ), string(projJ), string(intJ), string(roleJ), payload.RawText)
		if insErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to save profile")
			return
		}
		savedID, _ = res.LastInsertId()
	} else {
		payload.ID = existing.ID
		if strings.TrimSpace(payload.Headline) == "" {
			payload.Headline = existing.Headline
		}
		if strings.TrimSpace(payload.RawText) == "" {
			payload.RawText = existing.RawText
		}
		eduJ, _ := json.Marshal(payload.Education)
		compJ, _ := json.Marshal(payload.Companies)
		skillJ, _ := json.Marshal(payload.Skills)
		projJ, _ := json.Marshal(payload.Projects)
		intJ, _ := json.Marshal(payload.Interests)
		roleJ, _ := json.Marshal(payload.TargetRoles)
		if _, updErr := tx.ExecContext(r.Context(), `
			UPDATE profiles
			SET name = ?, email = ?, headline = ?, education_json = ?, companies_json = ?,
			    skills_json = ?, projects_json = ?, interests_json = ?, target_roles_json = ?,
			    raw_text = ?, updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND session_id = ?
		`, payload.Name, payload.Email, payload.Headline, string(eduJ), string(compJ), string(skillJ), string(projJ), string(intJ), string(roleJ), payload.RawText, payload.ID, sessID); updErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to update profile")
			return
		}
		savedID = payload.ID
	}

	updated, ok, err := h.scanSingleProfile(tx.QueryRowContext(r.Context(), `
		SELECT id, name, email, headline, education_json, companies_json, skills_json, projects_json, interests_json, target_roles_json, raw_text, updated_at
		FROM profiles WHERE id = ? AND session_id = ?
	`, savedID, sessID))
	if err != nil || !ok {
		writeError(w, http.StatusInternalServerError, "failed to reload profile")
		return
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to commit profile update")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) ListMatches(w http.ResponseWriter, r *http.Request) {
	sessID := sessionIDFromRequest(r)
	prof, found, err := h.fetchLatestProfile(r.Context(), sessID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch active profile")
		return
	}
	if !found {
		writeError(w, http.StatusBadRequest, "no active profile found; load a sample or parse your resume first")
		return
	}

	candidates, err := h.loadAllCandidates(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load startups and founders")
		return
	}

	ranked := matcher.Rank(prof, candidates)
	sectorFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sector")))
	if sectorFilter == "all" {
		sectorFilter = ""
	}
	queryFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	filtered := make([]matcher.MatchResult, 0, len(ranked))
	for _, m := range ranked {
		if sectorFilter != "" && !strings.EqualFold(m.Startup.Sector, sectorFilter) &&
			!strings.Contains(strings.ToLower(m.Startup.Sector), sectorFilter) {
			continue
		}
		if queryFilter != "" && !matchesQuery(m, queryFilter) {
			continue
		}
		filtered = append(filtered, m)
	}

	resp := map[string]any{
		"profile_id": prof.ID,
		"matches":    filtered,
	}
	if h.scheduler != nil {
		resp["verifier_stats"] = h.scheduler.Stats(r.Context())
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) ListStartups(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.QueryContext(r.Context(), `
		SELECT id, name, domain, website_url, stage, city, sector, stack_json, summary, source_url
		FROM startups
		ORDER BY name ASC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load startups")
		return
	}
	defer rows.Close()

	startups := make([]matcher.Startup, 0, 32)
	for rows.Next() {
		var (
			st     matcher.Startup
			stackJ string
		)
		if scanErr := rows.Scan(
			&st.ID, &st.Name, &st.Domain, &st.WebsiteURL, &st.Stage,
			&st.City, &st.Sector, &stackJ, &st.Summary, &st.SourceURL,
		); scanErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to scan startup row")
			return
		}
		_ = json.Unmarshal([]byte(stackJ), &st.Stack)
		if st.Stack == nil {
			st.Stack = []string{}
		}
		startups = append(startups, st)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "failed reading startups")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"startups": startups,
		"count":    len(startups),
	})
}

func (h *Handler) GetFounder(w http.ResponseWriter, r *http.Request) {
	founderID := strings.TrimSpace(r.PathValue("id"))
	cand, found, err := h.loadCandidateByFounderID(r.Context(), founderID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load founder")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "founder not found")
		return
	}

	var matchRes *matcher.MatchResult
	var existingDraft *DraftRecord
	var existingDraftLint *drafter.LintResult
	var sharedFacts []string

	sessID := sessionIDFromRequest(r)
	prof, hasProfile, err := h.fetchLatestProfile(r.Context(), sessID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch active profile")
		return
	}
	if hasProfile {
		all, err := h.loadAllCandidates(r.Context())
		if err == nil {
			for _, m := range matcher.Rank(prof, all) {
				if m.Founder.ID == founderID {
					copyM := m
					matchRes = &copyM
					break
				}
			}
		}
		d, hasDraft, err := h.fetchDraftByProfileAndFounder(r.Context(), prof.ID, founderID)
		if err == nil && hasDraft {
			existingDraft = &d
			req := drafter.DraftRequest{
				Profile: prof,
				Founder: cand.Founder,
				Startup: cand.Startup,
			}
			sharedFacts = drafter.CollectSharedFacts(req)
			l := drafter.Lint(d.Subject, d.Body, drafter.ExpectedGroundingTerms(req))
			existingDraftLint = &l
		}
	}
	if sharedFacts == nil {
		sharedFacts = []string{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"founder":             cand.Founder,
		"startup":             cand.Startup,
		"match":               matchRes,
		"existing_draft":      existingDraft,
		"existing_draft_lint": existingDraftLint,
		"shared_facts":        sharedFacts,
	})
}

func (h *Handler) VerifyFounder(w http.ResponseWriter, r *http.Request) {
	founderID := strings.TrimSpace(r.PathValue("id"))
	sessID := sessionIDFromRequest(r)

	var body struct {
		DeepProbe bool `json:"deep_probe"`
		Force     bool `json:"force"`
	}
	if r.Body != nil {
		if err := decodeOptionalJSONBody(w, r, &body); err != nil {
			writeJSONDecodeError(w, err)
			return
		}
	}

	// Confirm founder exists BEFORE consuming any forced-verify cooldown token.
	var exists int
	if err := h.db.QueryRowContext(r.Context(), `SELECT 1 FROM founders WHERE id = ?`, founderID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "founder not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify founder")
		return
	}

	if body.Force || body.DeepProbe {
		ipKey := clientIPFromRequest(r) + "|" + founderID
		if !h.allowForcedVerify(sessID, ipKey) {
			writeError(w, http.StatusTooManyRequests, "Paced at 1 live probe per 5s to protect upstream IP reputation. Try again in a moment.")
			return
		}
	}

	res, _, err := verifier.VerifyAndCache(r.Context(), h.db, h.verifier, founderID, body.DeepProbe, body.Force)
	if err != nil {
		if errors.Is(err, verifier.ErrFounderNotFound) {
			writeError(w, http.StatusNotFound, "founder not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to verify founder")
		return
	}

	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) allowForcedVerify(keys ...string) bool {
	h.cooldownMu.Lock()
	defer h.cooldownMu.Unlock()
	if h.verifyCooldowns == nil {
		h.verifyCooldowns = make(map[string]time.Time)
	}
	now := time.Now()
	// Lazily evict expired entries to prevent unbounded memory growth.
	for k, ts := range h.verifyCooldowns {
		if now.Sub(ts) >= 5*time.Second {
			delete(h.verifyCooldowns, k)
		}
	}
	for _, k := range keys {
		if k == "" {
			continue
		}
		if last, ok := h.verifyCooldowns[k]; ok && now.Sub(last) < 5*time.Second {
			return false
		}
	}
	for _, k := range keys {
		if k != "" {
			h.verifyCooldowns[k] = now
		}
	}
	return true
}

func (h *Handler) GenerateDraft(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FounderID string `json:"founder_id"`
		Tone      string `json:"tone"`
		Length    string `json:"length"`
		Variant   int    `json:"variant"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	founderID := strings.TrimSpace(body.FounderID)
	if founderID == "" {
		writeError(w, http.StatusBadRequest, "founder_id is required")
		return
	}

	sessID := sessionIDFromRequest(r)
	prof, hasProfile, err := h.fetchLatestProfile(r.Context(), sessID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch active profile")
		return
	}
	if !hasProfile {
		writeError(w, http.StatusBadRequest, "no active profile found; complete onboarding first")
		return
	}

	cand, found, err := h.loadCandidateByFounderID(r.Context(), founderID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load founder")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "founder not found")
		return
	}

	all, err := h.loadAllCandidates(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load match candidates")
		return
	}
	var matchRes matcher.MatchResult
	for _, m := range matcher.Rank(prof, all) {
		if m.Founder.ID == founderID {
			matchRes = m
			break
		}
	}

	tone := drafter.NormalizeTone(body.Tone)
	length := drafter.NormalizeLength(body.Length)
	req := drafter.DraftRequest{
		Profile:     prof,
		Founder:     cand.Founder,
		Startup:     cand.Startup,
		MatchResult: matchRes,
		Tone:        tone,
		Length:      length,
		Variant:     body.Variant,
	}

	ollamaReady := doctor.CheckOllama(r.Context(), h.cfg.OllamaURL)
	out := drafter.GenerateWithAutoFallback(r.Context(), req, h.cfg.OllamaURL, h.cfg.OllamaModel, ollamaReady)

	reasonsJSON, err := json.Marshal(nonNilReasons(matchRes.Reasons))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to marshal match reasons")
		return
	}

	if _, err := h.db.ExecContext(r.Context(), `
		INSERT INTO drafts (session_id, profile_id, founder_id, match_score, match_reasons_json, tone, subject, body, generation_mode, length, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(profile_id, founder_id) DO UPDATE SET
			session_id = excluded.session_id,
			match_score = excluded.match_score,
			match_reasons_json = excluded.match_reasons_json,
			tone = excluded.tone,
			subject = excluded.subject,
			body = excluded.body,
			generation_mode = excluded.generation_mode,
			length = excluded.length,
			updated_at = CURRENT_TIMESTAMP
	`, sessID, prof.ID, founderID, matchRes.Score, string(reasonsJSON), tone, out.Subject, out.Body, out.GenerationMode, out.Length); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save generated draft")
		return
	}

	savedDraft, ok, err := h.fetchDraftByProfileAndFounder(r.Context(), prof.ID, founderID)
	if err != nil || !ok {
		writeError(w, http.StatusInternalServerError, "failed to reload generated draft")
		return
	}

	lint := drafter.Lint(savedDraft.Subject, savedDraft.Body, drafter.ExpectedGroundingTerms(req))
	writeJSON(w, http.StatusOK, map[string]any{
		"draft":          savedDraft,
		"shared_facts":   out.SharedFacts,
		"lint":           lint,
		"length":         out.Length,
		"template_index": out.TemplateIndex,
		"template_count": out.TemplateCount,
	})
}

func (h *Handler) UpdateDraft(w http.ResponseWriter, r *http.Request) {
	sessID := sessionIDFromRequest(r)
	draftID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || draftID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid draft id")
		return
	}

	var body struct {
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeJSONDecodeError(w, err)
		return
	}

	existing, found, err := h.fetchDraftByID(r.Context(), draftID, sessID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load draft")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "draft not found")
		return
	}

	subject := strings.TrimSpace(body.Subject)
	draftBody := strings.TrimSpace(body.Body)
	if _, err := h.db.ExecContext(r.Context(), `
		UPDATE drafts SET subject = ?, body = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND session_id = ?
	`, subject, draftBody, draftID, sessID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update draft")
		return
	}

	updated, ok, err := h.fetchDraftByID(r.Context(), draftID, sessID)
	if err != nil || !ok {
		writeError(w, http.StatusInternalServerError, "failed to reload draft")
		return
	}

	var expectedTerms []string
	prof, hasProf, pErr := h.fetchProfileByID(r.Context(), existing.ProfileID)
	if pErr != nil {
		writeError(w, http.StatusInternalServerError, "failed to load draft profile")
		return
	}
	cand, hasCand, cErr := h.loadCandidateByFounderID(r.Context(), existing.FounderID)
	if cErr != nil {
		writeError(w, http.StatusInternalServerError, "failed to load draft founder")
		return
	}
	if hasProf && hasCand {
		expectedTerms = drafter.ExpectedGroundingTerms(drafter.DraftRequest{
			Profile: prof,
			Founder: cand.Founder,
			Startup: cand.Startup,
		})
	} else if hasCand {
		expectedTerms = append(expectedTerms, cand.Startup.Name)
		expectedTerms = append(expectedTerms, cand.Startup.Stack...)
	}

	lint := drafter.Lint(updated.Subject, updated.Body, expectedTerms)
	writeJSON(w, http.StatusOK, map[string]any{
		"draft": updated,
		"lint":  lint,
	})
}

func (h *Handler) SendOutreach(w http.ResponseWriter, r *http.Request) {
	sessID := sessionIDFromRequest(r)
	var body struct {
		DraftID       int64  `json:"draft_id"`
		TestRecipient string `json:"test_recipient"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if body.DraftID <= 0 {
		writeError(w, http.StatusBadRequest, "draft_id is required")
		return
	}

	draft, found, err := h.fetchDraftByID(r.Context(), body.DraftID, sessID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch draft")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "draft not found")
		return
	}
	if strings.TrimSpace(draft.Subject) == "" || strings.TrimSpace(draft.Body) == "" {
		writeError(w, http.StatusBadRequest, "draft subject and body cannot be empty")
		return
	}

	blockedDomains, err := h.loadAllStartupDomains(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify startup safety list")
		return
	}

	sendRes, err := h.sender.Send(r.Context(), outreach.SendRequest{
		Recipient:      body.TestRecipient,
		Subject:        draft.Subject,
		Body:           draft.Body,
		BlockedDomains: blockedDomains,
	})
	if err != nil {
		if errors.Is(err, outreach.ErrInvalidRecipient) || errors.Is(err, outreach.ErrDomainSafetyLocked) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, "smtp relay delivery failed; check SMTP configuration")
		return
	}

	res, err := h.db.ExecContext(r.Context(), `
		INSERT INTO outreach (session_id, draft_id, founder_id, test_recipient, delivery_mode, status, sent_at, followup_due_at, notes)
		VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, date('now', '+4 days'), '')
	`, sessID, draft.ID, draft.FounderID, sendRes.Recipient, sendRes.DeliveryMode, sendRes.Status)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to record outreach log")
		return
	}
	outreachID, err := res.LastInsertId()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read outreach id")
		return
	}

	item, ok, err := h.fetchOutreachByID(r.Context(), outreachID, sessID)
	if err != nil || !ok {
		writeError(w, http.StatusInternalServerError, "failed to reload outreach item")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"outreach":     item,
		"mime_preview": sendRes.MIMEPreview,
		"mailto_url":   sendRes.MailtoURL,
	})
}

func (h *Handler) ListOutreach(w http.ResponseWriter, r *http.Request) {
	sessID := sessionIDFromRequest(r)
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))

	query := `
		SELECT o.id, o.draft_id, o.founder_id, f.name, f.role, s.name, s.domain,
		       o.test_recipient, o.delivery_mode, o.status, o.sent_at,
		       COALESCE(o.followup_due_at, ''), o.notes, d.subject, d.body
		FROM outreach o
		JOIN founders f ON f.id = o.founder_id
		JOIN startups s ON s.id = f.startup_id
		JOIN drafts d ON d.id = o.draft_id
		WHERE o.session_id = ?
	`
	args := []any{sessID}
	if statusFilter != "" {
		query += " AND o.status = ?"
		args = append(args, statusFilter)
	}
	query += " ORDER BY o.id DESC"

	rows, err := h.db.QueryContext(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load outreach tracker")
		return
	}
	defer rows.Close()

	items := make([]outreach.Item, 0)
	for rows.Next() {
		var item outreach.Item
		if err := rows.Scan(
			&item.ID, &item.DraftID, &item.FounderID, &item.FounderName, &item.FounderRole,
			&item.StartupName, &item.StartupDomain, &item.TestRecipient, &item.DeliveryMode,
			&item.Status, &item.SentAt, &item.FollowupDueAt, &item.Notes, &item.Subject, &item.Body,
		); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to scan outreach item")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "failed reading outreach items")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) UpdateOutreach(w http.ResponseWriter, r *http.Request) {
	sessID := sessionIDFromRequest(r)
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid outreach id")
		return
	}

	var body struct {
		Status        *string `json:"status"`
		Notes         *string `json:"notes"`
		FollowupDueAt *string `json:"followup_due_at"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeJSONDecodeError(w, err)
		return
	}

	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to start outreach update transaction")
		return
	}
	defer func() { _ = tx.Rollback() }()

	var existingStatus, existingNotes, existingFollowup string
	err = tx.QueryRowContext(r.Context(), `
		SELECT status, notes, COALESCE(followup_due_at, '')
		FROM outreach WHERE id = ? AND session_id = ?
	`, id, sessID).Scan(&existingStatus, &existingNotes, &existingFollowup)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "outreach item not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load outreach item")
		return
	}

	newStatus := existingStatus
	if body.Status != nil {
		s := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(*body.Status)), " ", "_")
		if !isAllowedOutreachStatus(s) {
			writeError(w, http.StatusBadRequest, "invalid status; allowed: draft, test_sent, replied, coffee_chat, no_response")
			return
		}
		newStatus = s
	}
	newNotes := existingNotes
	if body.Notes != nil {
		newNotes = *body.Notes
	}
	newFollowup := existingFollowup
	if body.FollowupDueAt != nil {
		v := strings.TrimSpace(*body.FollowupDueAt)
		if v != "" {
			if _, parseErr := time.Parse("2006-01-02", v); parseErr != nil {
				writeError(w, http.StatusBadRequest, "followup_due_at must be YYYY-MM-DD")
				return
			}
		}
		newFollowup = v
	}

	if _, err := tx.ExecContext(r.Context(), `
		UPDATE outreach SET status = ?, notes = ?, followup_due_at = ? WHERE id = ? AND session_id = ?
	`, newStatus, newNotes, newFollowup, id, sessID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update outreach item")
		return
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to commit outreach update")
		return
	}

	updated, ok, err := h.fetchOutreachByID(r.Context(), id, sessID)
	if err != nil || !ok {
		writeError(w, http.StatusInternalServerError, "failed to reload outreach item")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// --- DB helpers (always close rows before issuing subsequent queries) ---

func sessionIDFromRequest(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("X-Session-ID"))
	if raw == "" || len(raw) > 64 {
		return "default"
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		isValid := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if !isValid {
			return "default"
		}
	}
	return raw
}

func (h *Handler) insertProfile(ctx context.Context, sessID string, p profile.Profile) (profile.Profile, error) {
	normalizeProfileSlices(&p)
	eduJ, _ := json.Marshal(p.Education)
	compJ, _ := json.Marshal(p.Companies)
	skillJ, _ := json.Marshal(p.Skills)
	projJ, _ := json.Marshal(p.Projects)
	intJ, _ := json.Marshal(p.Interests)
	roleJ, _ := json.Marshal(p.TargetRoles)

	res, err := h.db.ExecContext(ctx, `
		INSERT INTO profiles (session_id, name, email, headline, education_json, companies_json, skills_json, projects_json, interests_json, target_roles_json, raw_text, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
	`, sessID, p.Name, p.Email, p.Headline, string(eduJ), string(compJ), string(skillJ), string(projJ), string(intJ), string(roleJ), p.RawText)
	if err != nil {
		return profile.Profile{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return profile.Profile{}, err
	}
	saved, _, err := h.fetchProfileByID(ctx, id)
	return saved, err
}

func (h *Handler) updateProfile(ctx context.Context, sessID string, p profile.Profile) error {
	normalizeProfileSlices(&p)
	eduJ, _ := json.Marshal(p.Education)
	compJ, _ := json.Marshal(p.Companies)
	skillJ, _ := json.Marshal(p.Skills)
	projJ, _ := json.Marshal(p.Projects)
	intJ, _ := json.Marshal(p.Interests)
	roleJ, _ := json.Marshal(p.TargetRoles)

	_, err := h.db.ExecContext(ctx, `
		UPDATE profiles
		SET name = ?, email = ?, headline = ?, education_json = ?, companies_json = ?,
		    skills_json = ?, projects_json = ?, interests_json = ?, target_roles_json = ?,
		    raw_text = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND session_id = ?
	`, p.Name, p.Email, p.Headline, string(eduJ), string(compJ), string(skillJ), string(projJ), string(intJ), string(roleJ), p.RawText, p.ID, sessID)
	return err
}

func (h *Handler) fetchLatestProfile(ctx context.Context, sessID string) (profile.Profile, bool, error) {
	return h.scanSingleProfile(h.db.QueryRowContext(ctx, `
		SELECT id, name, email, headline, education_json, companies_json, skills_json, projects_json, interests_json, target_roles_json, raw_text, updated_at
		FROM profiles WHERE session_id = ? ORDER BY id DESC LIMIT 1
	`, sessID))
}

func (h *Handler) fetchProfileByID(ctx context.Context, id int64) (profile.Profile, bool, error) {
	return h.scanSingleProfile(h.db.QueryRowContext(ctx, `
		SELECT id, name, email, headline, education_json, companies_json, skills_json, projects_json, interests_json, target_roles_json, raw_text, updated_at
		FROM profiles WHERE id = ?
	`, id))
}

func (h *Handler) scanSingleProfile(row *sql.Row) (profile.Profile, bool, error) {
	var (
		p                                             profile.Profile
		eduJ, compJ, skillJ, projJ, intJ, roleJ       string
	)
	err := row.Scan(
		&p.ID, &p.Name, &p.Email, &p.Headline,
		&eduJ, &compJ, &skillJ, &projJ, &intJ, &roleJ,
		&p.RawText, &p.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return profile.Profile{}, false, nil
	}
	if err != nil {
		return profile.Profile{}, false, err
	}
	_ = json.Unmarshal([]byte(eduJ), &p.Education)
	_ = json.Unmarshal([]byte(compJ), &p.Companies)
	_ = json.Unmarshal([]byte(skillJ), &p.Skills)
	_ = json.Unmarshal([]byte(projJ), &p.Projects)
	_ = json.Unmarshal([]byte(intJ), &p.Interests)
	_ = json.Unmarshal([]byte(roleJ), &p.TargetRoles)
	normalizeProfileSlices(&p)
	return p, true, nil
}

func (h *Handler) loadAllCandidates(ctx context.Context) ([]matcher.Candidate, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT f.id, f.startup_id, f.name, f.role, f.linkedin_url, f.github_handle,
		       f.education, f.past_companies_json, f.hooks_json, f.email_pattern,
		       f.email_confidence, f.mx_provider, f.spf_present, f.dmarc_present,
		       COALESCE(f.discovered_email, ''), COALESCE(f.discovered_source, ''), COALESCE(f.confirmed_format, ''), COALESCE(f.verified_at, ''),
		       s.id, s.name, s.domain, s.website_url, s.stage, s.city, s.sector,
		       s.stack_json, s.summary, s.source_url
		FROM founders f
		JOIN startups s ON s.id = f.startup_id
		ORDER BY s.name ASC, f.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	candidates := make([]matcher.Candidate, 0, 35)
	for rows.Next() {
		c, err := scanCandidate(rows)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}

func (h *Handler) loadCandidateByFounderID(ctx context.Context, founderID string) (matcher.Candidate, bool, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT f.id, f.startup_id, f.name, f.role, f.linkedin_url, f.github_handle,
		       f.education, f.past_companies_json, f.hooks_json, f.email_pattern,
		       f.email_confidence, f.mx_provider, f.spf_present, f.dmarc_present,
		       COALESCE(f.discovered_email, ''), COALESCE(f.discovered_source, ''), COALESCE(f.confirmed_format, ''), COALESCE(f.verified_at, ''),
		       s.id, s.name, s.domain, s.website_url, s.stage, s.city, s.sector,
		       s.stack_json, s.summary, s.source_url
		FROM founders f
		JOIN startups s ON s.id = f.startup_id
		WHERE f.id = ?
	`, founderID)
	if err != nil {
		return matcher.Candidate{}, false, err
	}
	defer rows.Close()

	if !rows.Next() {
		return matcher.Candidate{}, false, rows.Err()
	}
	c, err := scanCandidate(rows)
	if err != nil {
		return matcher.Candidate{}, false, err
	}
	return c, true, rows.Err()
}

func scanCandidate(rows *sql.Rows) (matcher.Candidate, error) {
	var (
		c                     matcher.Candidate
		pastJ, hooksJ, stackJ string
		spfInt, dmarcInt      int
	)
	if err := rows.Scan(
		&c.Founder.ID, &c.Founder.StartupID, &c.Founder.Name, &c.Founder.Role,
		&c.Founder.LinkedInURL, &c.Founder.GitHubHandle, &c.Founder.Education,
		&pastJ, &hooksJ, &c.Founder.EmailPattern, &c.Founder.EmailConfidence,
		&c.Founder.MXProvider, &spfInt, &dmarcInt,
		&c.Founder.DiscoveredEmail, &c.Founder.DiscoveredSource, &c.Founder.ConfirmedFormat, &c.Founder.VerifiedAt,
		&c.Startup.ID, &c.Startup.Name, &c.Startup.Domain, &c.Startup.WebsiteURL,
		&c.Startup.Stage, &c.Startup.City, &c.Startup.Sector, &stackJ,
		&c.Startup.Summary, &c.Startup.SourceURL,
	); err != nil {
		return matcher.Candidate{}, err
	}
	c.Founder.SPFPresent = spfInt == 1
	c.Founder.DMARCPresent = dmarcInt == 1
	_ = json.Unmarshal([]byte(pastJ), &c.Founder.PastCompanies)
	_ = json.Unmarshal([]byte(hooksJ), &c.Founder.Hooks)
	_ = json.Unmarshal([]byte(stackJ), &c.Startup.Stack)
	if c.Founder.PastCompanies == nil {
		c.Founder.PastCompanies = []string{}
	}
	if c.Founder.Hooks == nil {
		c.Founder.Hooks = []string{}
	}
	if c.Startup.Stack == nil {
		c.Startup.Stack = []string{}
	}
	return c, nil
}

func (h *Handler) fetchDraftByProfileAndFounder(ctx context.Context, profileID int64, founderID string) (DraftRecord, bool, error) {
	return scanSingleDraft(h.db.QueryRowContext(ctx, `
		SELECT id, profile_id, founder_id, match_score, match_reasons_json, tone, subject, body, generation_mode, COALESCE(length, 'standard'), updated_at
		FROM drafts WHERE profile_id = ? AND founder_id = ?
	`, profileID, founderID))
}

func (h *Handler) fetchDraftByID(ctx context.Context, draftID int64, sessID string) (DraftRecord, bool, error) {
	return scanSingleDraft(h.db.QueryRowContext(ctx, `
		SELECT id, profile_id, founder_id, match_score, match_reasons_json, tone, subject, body, generation_mode, COALESCE(length, 'standard'), updated_at
		FROM drafts WHERE id = ? AND session_id = ?
	`, draftID, sessID))
}

func scanSingleDraft(row *sql.Row) (DraftRecord, bool, error) {
	var (
		d           DraftRecord
		reasonsJSON string
	)
	err := row.Scan(
		&d.ID, &d.ProfileID, &d.FounderID, &d.MatchScore, &reasonsJSON,
		&d.Tone, &d.Subject, &d.Body, &d.GenerationMode, &d.Length, &d.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return DraftRecord{}, false, nil
	}
	if err != nil {
		return DraftRecord{}, false, err
	}
	_ = json.Unmarshal([]byte(reasonsJSON), &d.MatchReasons)
	if d.MatchReasons == nil {
		d.MatchReasons = []matcher.MatchReason{}
	}
	return d, true, nil
}

func (h *Handler) loadAllStartupDomains(ctx context.Context) ([]string, error) {
	rows, err := h.db.QueryContext(ctx, "SELECT domain FROM startups")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var domains []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		domains = append(domains, d)
	}
	return domains, rows.Err()
}

func (h *Handler) fetchOutreachByID(ctx context.Context, id int64, sessID string) (outreach.Item, bool, error) {
	var item outreach.Item
	err := h.db.QueryRowContext(ctx, `
		SELECT o.id, o.draft_id, o.founder_id, f.name, f.role, s.name, s.domain,
		       o.test_recipient, o.delivery_mode, o.status, o.sent_at,
		       COALESCE(o.followup_due_at, ''), o.notes, d.subject, d.body
		FROM outreach o
		JOIN founders f ON f.id = o.founder_id
		JOIN startups s ON s.id = f.startup_id
		JOIN drafts d ON d.id = o.draft_id
		WHERE o.id = ? AND o.session_id = ?
	`, id, sessID).Scan(
		&item.ID, &item.DraftID, &item.FounderID, &item.FounderName, &item.FounderRole,
		&item.StartupName, &item.StartupDomain, &item.TestRecipient, &item.DeliveryMode,
		&item.Status, &item.SentAt, &item.FollowupDueAt, &item.Notes, &item.Subject, &item.Body,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return outreach.Item{}, false, nil
	}
	if err != nil {
		return outreach.Item{}, false, err
	}
	return item, true, nil
}

// --- JSON & Validation Helpers ---

func clientIPFromRequest(r *http.Request) string {
	if flyIP := strings.TrimSpace(r.Header.Get("Fly-Client-IP")); flyIP != "" {
		return flyIP
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if comma := strings.IndexByte(xff, ','); comma > 0 {
			return strings.TrimSpace(xff[:comma])
		}
		return xff
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func synthesizeProfileText(p profile.Profile) string {
	var parts []string
	if p.Headline != "" {
		parts = append(parts, p.Headline)
	}
	if len(p.Skills) > 0 {
		parts = append(parts, "Skills: "+strings.Join(p.Skills, ", "))
	}
	for _, pr := range p.Projects {
		parts = append(parts, pr.Name+" "+strings.Join(pr.Tech, " ")+" "+pr.Summary)
	}
	if len(p.Companies) > 0 {
		parts = append(parts, "Experience: "+strings.Join(p.Companies, ", "))
	}
	if len(p.Education) > 0 {
		parts = append(parts, "Education: "+strings.Join(p.Education, ", "))
	}
	if len(p.Interests) > 0 {
		parts = append(parts, strings.Join(p.Interests, " "))
	}
	if len(p.TargetRoles) > 0 {
		parts = append(parts, strings.Join(p.TargetRoles, " "))
	}
	return strings.Join(parts, "\n")
}

func writeJSONDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, errPayloadTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body exceeds 1 MB limit")
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return errPayloadTooLarge
		}
		return fmt.Errorf("invalid JSON request body")
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("invalid JSON request body")
	}
	return nil
}

func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dataBytes, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return errPayloadTooLarge
		}
		return fmt.Errorf("failed to read request body")
	}
	if len(strings.TrimSpace(string(dataBytes))) == 0 {
		return nil
	}
	if err := json.Unmarshal(dataBytes, dst); err != nil {
		return fmt.Errorf("invalid JSON request body")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func splitCommaList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func normalizeProfileSlices(p *profile.Profile) {
	if p.Education == nil {
		p.Education = []string{}
	}
	if p.Companies == nil {
		p.Companies = []string{}
	}
	if p.Skills == nil {
		p.Skills = []string{}
	}
	if p.Projects == nil {
		p.Projects = []profile.Project{}
	}
	for i := range p.Projects {
		if p.Projects[i].Tech == nil {
			p.Projects[i].Tech = []string{}
		}
	}
	if p.Interests == nil {
		p.Interests = []string{}
	}
	if p.TargetRoles == nil {
		p.TargetRoles = []string{}
	}
}

func nonNilReasons(r []matcher.MatchReason) []matcher.MatchReason {
	if r == nil {
		return []matcher.MatchReason{}
	}
	return r
}

func matchesQuery(m matcher.MatchResult, q string) bool {
	fields := []string{
		m.Founder.Name,
		m.Founder.Role,
		m.Startup.Name,
		m.Startup.Sector,
		m.Startup.City,
		m.Startup.Stage,
		m.Startup.Summary,
		strings.Join(m.Startup.Stack, " "),
		strings.Join(m.Founder.Hooks, " "),
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

func isAllowedOutreachStatus(status string) bool {
	switch status {
	case "draft", "test_sent", "replied", "coffee_chat", "no_response":
		return true
	default:
		return false
	}
}
