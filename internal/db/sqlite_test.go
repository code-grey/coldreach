package db

import (
	"context"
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
