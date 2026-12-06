package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"coldreach/data"
)

func TestOpenWALAndIdempotentSeeding(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "coldreach_test.db")

	conn, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open() first call failed: %v", err)
	}

	var journalMode string
	if err := conn.QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		t.Fatalf("read journal_mode: %v", err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Fatalf("expected WAL journal_mode, got %q", journalMode)
	}

	var foreignKeys int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys;").Scan(&foreignKeys); err != nil {
		t.Fatalf("read foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("expected foreign_keys=1, got %d", foreignKeys)
	}

	var startupCount, founderCount int
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM startups").Scan(&startupCount); err != nil {
		t.Fatalf("count startups: %v", err)
	}
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM founders").Scan(&founderCount); err != nil {
		t.Fatalf("count founders: %v", err)
	}
	if startupCount < 25 || startupCount > 30 {
		t.Fatalf("expected 25-30 seeded startups, got %d", startupCount)
	}
	if founderCount < startupCount {
		t.Fatalf("expected at least 1 founder per startup (%d < %d)", founderCount, startupCount)
	}

	if err := conn.Close(); err != nil {
		t.Fatalf("close first connection: %v", err)
	}

	// Re-open same DB path and confirm idempotency (no duplicates, no errors).
	conn2, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open() second call failed: %v", err)
	}
	defer conn2.Close()

	var startupCount2, founderCount2 int
	if err := conn2.QueryRowContext(ctx, "SELECT COUNT(*) FROM startups").Scan(&startupCount2); err != nil {
		t.Fatalf("re-count startups: %v", err)
	}
	if err := conn2.QueryRowContext(ctx, "SELECT COUNT(*) FROM founders").Scan(&founderCount2); err != nil {
		t.Fatalf("re-count founders: %v", err)
	}
	if startupCount2 != startupCount || founderCount2 != founderCount {
		t.Fatalf("seeding not idempotent: got (%d, %d), want (%d, %d)",
			startupCount2, founderCount2, startupCount, founderCount)
	}
}

func TestSeedDatasetInvariants(t *testing.T) {
	var seeds []startupSeed
	if err := json.Unmarshal(data.StartupsJSON, &seeds); err != nil {
		t.Fatalf("unmarshal StartupsJSON: %v", err)
	}
	if len(seeds) < 25 || len(seeds) > 30 {
		t.Fatalf("expected 25-30 startups, got %d", len(seeds))
	}

	seenDomains := make(map[string]bool)
	for _, st := range seeds {
		if st.ID == "" || st.Name == "" || st.Domain == "" || st.SourceURL == "" || st.Sector == "" {
			t.Fatalf("startup missing required field: %+v", st)
		}
		if seenDomains[st.Domain] {
			t.Fatalf("duplicate domain %q", st.Domain)
		}
		seenDomains[st.Domain] = true

		if len(st.Stack) == 0 {
			t.Fatalf("startup %s has empty stack", st.ID)
		}
		if len(st.Founders) == 0 {
			t.Fatalf("startup %s has no founders", st.ID)
		}
		for _, f := range st.Founders {
			if f.ID == "" || f.Name == "" || f.Role == "" || f.EmailPattern == "" {
				t.Fatalf("founder missing required field in %s: %+v", st.ID, f)
			}
			if len(f.Hooks) < 2 {
				t.Fatalf("founder %s must have at least 2 concrete hooks, got %d", f.ID, len(f.Hooks))
			}
		}
	}

	var profiles map[string]json.RawMessage
	if err := json.Unmarshal(data.SampleProfilesJSON, &profiles); err != nil {
		t.Fatalf("unmarshal SampleProfilesJSON: %v", err)
	}
	if _, ok := profiles["systems"]; !ok {
		t.Fatalf("sample_profiles.json missing 'systems' persona")
	}
	if _, ok := profiles["fullstack"]; !ok {
		t.Fatalf("sample_profiles.json missing 'fullstack' persona")
	}
}

func TestLegacySQLiteMigrationAddsSessionIDColumnsSafely(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	legacySchema := `
	CREATE TABLE profiles (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL);
	CREATE TABLE drafts (id INTEGER PRIMARY KEY AUTOINCREMENT, profile_id INTEGER NOT NULL, founder_id TEXT NOT NULL, match_score INTEGER NOT NULL, subject TEXT NOT NULL, body TEXT NOT NULL, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
	CREATE TABLE outreach (id INTEGER PRIMARY KEY AUTOINCREMENT, draft_id INTEGER NOT NULL, founder_id TEXT NOT NULL, test_recipient TEXT NOT NULL, delivery_mode TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'test_sent', sent_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, notes TEXT NOT NULL DEFAULT '');
	`
	if _, err := rawDB.ExecContext(ctx, legacySchema); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy tables: %v", err)
	}
	_ = rawDB.Close()

	migrated, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("db.Open on legacy schema failed: %v", err)
	}
	defer func() { _ = migrated.Close() }()

	if _, err := migrated.ExecContext(ctx, `INSERT INTO profiles (session_id, name) VALUES ('sess-1', 'Test User')`); err != nil {
		t.Fatalf("expected session_id column migrated cleanly: %v", err)
	}
}

func TestSeedUpsertPreservesVerificationColumnsAndRefreshesMetadata(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "seed_preserve.db")

	sqlDB, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}

	_, err = sqlDB.ExecContext(ctx, `
		UPDATE founders
		SET verified_at = '2026-12-06T09:00:00Z',
		    email_confidence = 'discovered_direct',
		    discovered_email = 'de***@simplismart.ai',
		    discovered_source = 'github_atom_patch',
		    mx_provider = 'Google Workspace',
		    spf_present = 1,
		    dmarc_present = 1,
		    confirmed_format = 'first@',
		    email_pattern = 'devansh@simplismart.ai',
		    github_handle = 'stale_handle'
		WHERE id = 'f_simplismart_devansh'`)
	if err != nil {
		_ = sqlDB.Close()
		t.Fatalf("update live verification cols: %v", err)
	}
	_ = sqlDB.Close()

	// Re-opening runs upsertSeedStartups: static metadata (github_handle) refreshes,
	// while verified_at / discovered_email / confidence / confirmed_format MUST stay preserved.
	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("re-Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	var verAt, conf, discEmail, discSrc, fmtPat, ghHandle, mxProv string
	var spf, dmarc int
	err = reopened.QueryRowContext(ctx, `
		SELECT verified_at, email_confidence, discovered_email, discovered_source, confirmed_format, github_handle, mx_provider, spf_present, dmarc_present
		FROM founders WHERE id = 'f_simplismart_devansh'`).
		Scan(&verAt, &conf, &discEmail, &discSrc, &fmtPat, &ghHandle, &mxProv, &spf, &dmarc)
	if err != nil {
		t.Fatalf("select preserved row: %v", err)
	}
	if verAt != "2026-12-06T09:00:00Z" || conf != "discovered_direct" || discEmail != "de***@simplismart.ai" || discSrc != "github_atom_patch" || fmtPat != "first@" || mxProv != "Google Workspace" || spf != 1 || dmarc != 1 {
		t.Fatalf("verification columns clobbered on restart: verAt=%q conf=%q email=%q src=%q fmt=%q mx=%q spf=%d dmarc=%d",
			verAt, conf, discEmail, discSrc, fmtPat, mxProv, spf, dmarc)
	}
	if ghHandle != "ghatakdevansh" {
		t.Fatalf("expected static github_handle refreshed to 'ghatakdevansh', got %q", ghHandle)
	}
}
