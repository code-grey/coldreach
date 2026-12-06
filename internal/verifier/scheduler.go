package verifier

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	CacheTTL            = 24 * time.Hour
	IdleRecheckInterval = 10 * time.Minute
	BootSweepDelay      = 3 * time.Second
)

// Stats summarizes live runtime status of the paced background verification sweeper.
type Stats struct {
	Enabled          bool   `json:"enabled"`
	Status           string `json:"status"` // "sweeping" | "idle_fresh" | "disabled"
	VerifiedCount    int    `json:"verified_count"`
	TotalCount       int    `json:"total_count"`
	PacingSec        int    `json:"pacing_sec"`
	LastSweptFounder string `json:"last_swept_founder,omitempty"`
	LastRunAt        string `json:"last_run_at,omitempty"`
}

// ErrFounderNotFound is returned when VerifyAndCache cannot locate the founder row.
var ErrFounderNotFound = errors.New("founder not found")

// VerifyAndCache executes 24h SQLite TTL caching, sibling-founder pattern reuse,
// live verification via v.Verify, and monotonic confidence persistence.
func VerifyAndCache(ctx context.Context, db *sql.DB, v *Verifier, founderID string, deepProbe, force bool) (VerifyResult, bool, error) {
	if db == nil || v == nil {
		return VerifyResult{}, false, errors.New("db and verifier are required")
	}

	unlock := v.lockFounder(founderID)
	defer unlock()

	var (
		startupID, name, handle, stage, domain, sourceURL string
		prevConf, prevMX                                  string
		prevSPF, prevDMARC                                int
		verifiedAtStr, confirmedFmt, cacheJSON            string
	)
	err := db.QueryRowContext(ctx, `
		SELECT f.startup_id, f.name, f.github_handle, s.stage, s.domain, s.source_url,
		       f.email_confidence, f.mx_provider, f.spf_present, f.dmarc_present,
		       COALESCE(f.verified_at, ''), COALESCE(f.confirmed_format, ''), COALESCE(f.verify_cache_json, '')
		FROM founders f
		JOIN startups s ON s.id = f.startup_id
		WHERE f.id = ?
	`, founderID).Scan(
		&startupID, &name, &handle, &stage, &domain, &sourceURL,
		&prevConf, &prevMX, &prevSPF, &prevDMARC,
		&verifiedAtStr, &confirmedFmt, &cacheJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return VerifyResult{}, false, ErrFounderNotFound
	}
	if err != nil {
		return VerifyResult{}, false, fmt.Errorf("load founder for verify: %w", err)
	}

	// 1. Return SQLite 24h TTL cache cleanly when !force and !deepProbe.
	if !force && !deepProbe && verifiedAtStr != "" && cacheJSON != "" {
		if parsedTS, ok := parseSQLiteTime(verifiedAtStr); ok && time.Since(parsedTS) < CacheTTL {
			var cached VerifyResult
			if json.Unmarshal([]byte(cacheJSON), &cached) == nil && cached.Domain != "" {
				cached.Cached = true
				cached.VerifiedAt = parsedTS.UTC().Format(time.RFC3339)
				cacheTrace := TraceStep{
					Stage:      "cache",
					Status:     "hit",
					Detail:     fmt.Sprintf("Returned 24h SQLite cache (verified %s ago)", formatDurationShort(time.Since(parsedTS))),
					DurationMs: 0,
				}
				cached.Trace = append([]TraceStep{cacheTrace}, cached.Trace...)
				return cached, true, nil
			}
		}
	}

	// 2. Seed free same_org_cache pattern from any already-confirmed sibling founder.
	var siblingFmt string
	if err := db.QueryRowContext(ctx, `
		SELECT confirmed_format FROM founders
		WHERE startup_id = ? AND id != ? AND confirmed_format != ''
		LIMIT 1
	`, startupID, founderID).Scan(&siblingFmt); err != nil && !errors.Is(err, sql.ErrNoRows) {
		siblingFmt = ""
	}

	// 3. Execute 4-stage DNS-first, circuit-broken, fail-open verification pipeline.
	res := v.Verify(ctx, VerifyRequest{
		FounderID:     founderID,
		FounderName:   name,
		GitHubHandle:  handle,
		StartupStage:  stage,
		SourceURL:     sourceURL,
		Domain:        domain,
		SiblingFormat: siblingFmt,
		DeepProbe:     deepProbe,
		Force:         force,
	})

	// 4. Merge previous verified signals & enforce monotonic confidence lattice.
	var prevRes VerifyResult
	hasPrevRes := cacheJSON != "" && json.Unmarshal([]byte(cacheJSON), &prevRes) == nil && prevRes.Domain != ""

	transientDNSLoss := res.Confidence == ConfUnverifiedNoMX && prevConf != "" && prevConf != "mx_unverified" && prevConf != ConfUnverifiedNoMX
	if transientDNSLoss && hasPrevRes {
		res.MXProvider = prevRes.MXProvider
		res.MXHosts = prevRes.MXHosts
		res.SPF = prevRes.SPF
		res.DMARC = prevRes.DMARC
		res.TLSRPT = prevRes.TLSRPT
	} else if transientDNSLoss {
		res.MXProvider = prevMX
		res.SPF = prevSPF == 1
		res.DMARC = prevDMARC == 1
	}

	if hasPrevRes {
		if res.DiscoveredEmail == "" && prevRes.DiscoveredEmail != "" {
			res.DiscoveredEmail = prevRes.DiscoveredEmail
		}
		if res.PatternSource == "" && prevRes.PatternSource != "" {
			res.PatternSource = prevRes.PatternSource
		}
		if res.GravatarHit == "" && prevRes.GravatarHit != "" {
			res.GravatarHit = prevRes.GravatarHit
		}
		if res.WKDHit == "" && prevRes.WKDHit != "" {
			res.WKDHit = prevRes.WKDHit
		}
		if res.ProtonHit == "" && prevRes.ProtonHit != "" {
			res.ProtonHit = prevRes.ProtonHit
		}
		if res.OpenPGPHit == "" && prevRes.OpenPGPHit != "" {
			res.OpenPGPHit = prevRes.OpenPGPHit
		}
		res.HNEmails = appendUniqueEmails(res.HNEmails, prevRes.HNEmails)
		res.MetadataEmails = appendUniqueEmails(res.MetadataEmails, prevRes.MetadataEmails)
		if !deepProbe && res.SMTPProbe == "skipped" && prevRes.SMTPProbe != "" && prevRes.SMTPProbe != "skipped" {
			res.SMTPProbe = prevRes.SMTPProbe
		}
	}

	if prevConf != "" && prevConf != "mx_unverified" {
		res.Confidence = ElevateConfidence(prevConf, res.Confidence)
	}
	if res.InferredFormat == "" && confirmedFmt != "" {
		res.InferredFormat = confirmedFmt
	}
	res.Patterns = maskPatterns(res.Patterns)

	nowUTC := time.Now().UTC()
	res.VerifiedAt = nowUTC.Format(time.RFC3339)
	res.Cached = false

	rawCache, err := json.Marshal(res)
	if err != nil {
		rawCache = []byte("{}")
	}
	traceJSON, err := json.Marshal(res.Trace)
	if err != nil {
		traceJSON = []byte("[]")
	}

	spfInt := 0
	if res.SPF {
		spfInt = 1
	}
	dmarcInt := 0
	if res.DMARC {
		dmarcInt = 1
	}
	persistedFmt := res.InferredFormat
	if persistedFmt == "" {
		persistedFmt = confirmedFmt
	}
	discoveredSrc := res.PatternSource
	if res.DiscoveredEmail == "" {
		if res.WKDHit != "" {
			discoveredSrc = "wkd"
		} else if res.ProtonHit != "" {
			discoveredSrc = "proton_pks"
		} else if res.OpenPGPHit != "" {
			discoveredSrc = "openpgp_vks"
		} else if res.GravatarHit != "" {
			discoveredSrc = "gravatar_https"
		}
	}

	if _, err := db.ExecContext(ctx, `
		UPDATE founders
		SET email_confidence = ?,
		    mx_provider = ?,
		    spf_present = ?,
		    dmarc_present = ?,
		    discovered_email = CASE WHEN ? != '' THEN ? ELSE discovered_email END,
		    discovered_source = CASE WHEN ? != '' THEN ? ELSE discovered_source END,
		    verified_at = CURRENT_TIMESTAMP,
		    confirmed_format = ?,
		    verify_cache_json = ?,
		    last_trace_json = ?
		WHERE id = ?
	`, res.Confidence, res.MXProvider, spfInt, dmarcInt,
		res.DiscoveredEmail, res.DiscoveredEmail,
		discoveredSrc, discoveredSrc,
		persistedFmt, string(rawCache), string(traceJSON), founderID); err != nil {
		return VerifyResult{}, false, fmt.Errorf("persist verification cache: %w", err)
	}

	// Immediate Sibling-Founder Pattern Backfill:
	// Upgrade sibling founders at the same startup whose confidence tier is lower than pattern_confirmed_mx.
	if persistedFmt != "" && ConfidenceRank(res.Confidence) >= ConfidenceRank(ConfPatternConfirmedMX) {
		backfillSiblingFounders(ctx, db, startupID, founderID, stage, domain, persistedFmt, res.MXProvider, spfInt, dmarcInt)
	}

	return res, false, nil
}

func backfillSiblingFounders(ctx context.Context, db *sql.DB, startupID, verifiedFounderID, stage, domain, confirmedFmt, mxProvider string, spfInt, dmarcInt int) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, name, github_handle, email_confidence, COALESCE(verify_cache_json, '')
		FROM founders
		WHERE startup_id = ? AND id != ?
	`, startupID, verifiedFounderID)
	if err != nil {
		return
	}

	type siblingRec struct {
		id, name, handle, conf, cacheJSON string
	}
	var siblings []siblingRec
	for rows.Next() {
		var s siblingRec
		if scanErr := rows.Scan(&s.id, &s.name, &s.handle, &s.conf, &s.cacheJSON); scanErr == nil {
			siblings = append(siblings, s)
		}
	}
	rowsErr := rows.Err()
	// Must close rows before executing follow-up UPDATEs under MaxOpenConns(1)!
	_ = rows.Close()
	if rowsErr != nil {
		return
	}

	for _, sib := range siblings {
		if ConfidenceRank(sib.conf) >= ConfidenceRank(ConfPatternConfirmedMX) {
			continue
		}
		rankedPats := maskPatterns(prioritizePatterns(
			GenerateStageAwarePatterns(sib.name, domain, sib.handle, stage),
			sib.name, domain, confirmedFmt, "",
		))
		newConf := ElevateConfidence(sib.conf, ConfPatternConfirmedMX)
		updatedCacheJSON := sib.cacheJSON
		updatedTraceJSON := ""
		if sib.cacheJSON != "" {
			var prev VerifyResult
			if json.Unmarshal([]byte(sib.cacheJSON), &prev) == nil {
				prev.Patterns = rankedPats
				prev.InferredFormat = confirmedFmt
				if prev.PatternSource == "" {
					prev.PatternSource = "same_org_cache"
				}
				if prev.MXProvider == "" || prev.MXProvider == "None" {
					prev.MXProvider = mxProvider
				}
				prev.SPF = prev.SPF || spfInt == 1
				prev.DMARC = prev.DMARC || dmarcInt == 1
				prev.Confidence = newConf
				if raw, mErr := json.Marshal(prev); mErr == nil {
					updatedCacheJSON = string(raw)
				}
				if tr, tErr := json.Marshal(prev.Trace); tErr == nil {
					updatedTraceJSON = string(tr)
				}
			}
		}
		if updatedTraceJSON != "" {
			_, _ = db.ExecContext(ctx, `
				UPDATE founders
				SET email_confidence = ?,
				    confirmed_format = ?,
				    discovered_source = CASE WHEN discovered_source = '' THEN 'same_org_cache' ELSE discovered_source END,
				    mx_provider = CASE WHEN mx_provider = '' OR mx_provider = 'None' THEN ? ELSE mx_provider END,
				    spf_present = CASE WHEN spf_present = 0 THEN ? ELSE spf_present END,
				    dmarc_present = CASE WHEN dmarc_present = 0 THEN ? ELSE dmarc_present END,
				    verify_cache_json = ?,
				    last_trace_json = ?
				WHERE id = ?
			`, newConf, confirmedFmt, mxProvider, spfInt, dmarcInt, updatedCacheJSON, updatedTraceJSON, sib.id)
		} else {
			_, _ = db.ExecContext(ctx, `
				UPDATE founders
				SET email_confidence = ?,
				    confirmed_format = ?,
				    discovered_source = CASE WHEN discovered_source = '' THEN 'same_org_cache' ELSE discovered_source END,
				    mx_provider = CASE WHEN mx_provider = '' OR mx_provider = 'None' THEN ? ELSE mx_provider END,
				    spf_present = CASE WHEN spf_present = 0 THEN ? ELSE spf_present END,
				    dmarc_present = CASE WHEN dmarc_present = 0 THEN ? ELSE dmarc_present END,
				    verify_cache_json = ?
				WHERE id = ?
			`, newConf, confirmedFmt, mxProvider, spfInt, dmarcInt, updatedCacheJSON, sib.id)
		}
	}
}

// Scheduler runs a gentle 1-founder-per-interval background verification loop.
type Scheduler struct {
	db        *sql.DB
	verifier  *Verifier
	enabled   bool
	pacingSec int

	mu               sync.RWMutex
	status           string
	verifiedCount    int
	totalCount       int
	lastSweptFounder string
	lastRunAt        string
	failSkipUntil    map[string]time.Time
	wg               sync.WaitGroup
}

// NewScheduler constructs a paced background verifier scheduler.
func NewScheduler(db *sql.DB, v *Verifier, enabled bool, pacingSec int) *Scheduler {
	if pacingSec <= 0 {
		pacingSec = 15
	}
	status := "disabled"
	if enabled {
		status = "sweeping"
	}
	s := &Scheduler{
		db:        db,
		verifier:  v,
		enabled:   enabled,
		pacingSec: pacingSec,
		status:    status,
	}
	s.refreshCounts(context.Background())
	return s
}

// Start launches the paced background sweeper 3s after server boot and stops on ctx cancellation.
func (s *Scheduler) Start(ctx context.Context) {
	if !s.enabled || s.db == nil || s.verifier == nil {
		return
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		select {
		case <-ctx.Done():
			return
		case <-time.After(BootSweepDelay):
		}

		for {
			if ctx.Err() != nil {
				return
			}

			founderID, founderName, hasStale := s.nextStaleFounder(ctx)
			if !hasStale {
				s.refreshCounts(ctx)
				s.mu.Lock()
				s.status = "idle_fresh"
				s.mu.Unlock()

				select {
				case <-ctx.Done():
					return
				case <-time.After(IdleRecheckInterval):
				}
				continue
			}

			s.mu.Lock()
			s.status = "sweeping"
			s.mu.Unlock()

			sweepCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			_, _, err := VerifyAndCache(sweepCtx, s.db, s.verifier, founderID, false, false)
			cancel()

			s.refreshCounts(ctx)
			s.mu.Lock()
			if err == nil {
				s.lastSweptFounder = founderName
				s.lastRunAt = time.Now().UTC().Format(time.RFC3339)
			} else {
				if s.failSkipUntil == nil {
					s.failSkipUntil = make(map[string]time.Time)
				}
				s.failSkipUntil[founderID] = time.Now().Add(2 * time.Minute)
			}
			s.mu.Unlock()

			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(s.pacingSec) * time.Second):
			}
		}
	}()
}

// Wait blocks until the background sweeper goroutine has exited cleanly on shutdown.
func (s *Scheduler) Wait() {
	if s != nil {
		s.wg.Wait()
	}
}

// Stats returns a thread-safe snapshot of background verification freshness & pacing.
func (s *Scheduler) Stats(ctx context.Context) Stats {
	if s == nil {
		return Stats{Enabled: false, Status: "disabled", PacingSec: 15}
	}
	s.refreshCounts(ctx)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Stats{
		Enabled:          s.enabled,
		Status:           s.status,
		VerifiedCount:    s.verifiedCount,
		TotalCount:       s.totalCount,
		PacingSec:        s.pacingSec,
		LastSweptFounder: s.lastSweptFounder,
		LastRunAt:        s.lastRunAt,
	}
}

func (s *Scheduler) nextStaleFounder(ctx context.Context) (id, name string, ok bool) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name FROM founders
		WHERE verified_at IS NULL OR datetime(verified_at) < datetime('now', '-24 hours')
		ORDER BY CASE WHEN verified_at IS NULL THEN 0 ELSE 1 END, datetime(verified_at) ASC, id ASC
		LIMIT 12
	`)
	if err != nil {
		return "", "", false
	}
	defer rows.Close()

	now := time.Now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	var fallbackID, fallbackName string
	for rows.Next() {
		var candID, candName string
		if scanErr := rows.Scan(&candID, &candName); scanErr != nil {
			continue
		}
		if fallbackID == "" {
			fallbackID, fallbackName = candID, candName
		}
		if until, skipped := s.failSkipUntil[candID]; !skipped || now.After(until) {
			return candID, candName, true
		}
	}
	if fallbackID != "" {
		return fallbackID, fallbackName, true
	}
	return "", "", false
}

func (s *Scheduler) refreshCounts(ctx context.Context) {
	if s.db == nil {
		return
	}
	var verified, total int
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN verified_at IS NOT NULL AND datetime(verified_at) >= datetime('now', '-24 hours') THEN 1 ELSE 0 END), 0),
			COUNT(*)
		FROM founders
	`).Scan(&verified, &total)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.verifiedCount = verified
	s.totalCount = total
	if s.enabled && total > 0 && verified >= total {
		s.status = "idle_fresh"
	} else if s.enabled && verified < total {
		s.status = "sweeping"
	}
	s.mu.Unlock()
}

func parseSQLiteTime(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, trimmed); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func formatDurationShort(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%.1fh", d.Hours())
}
