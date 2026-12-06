package db

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"coldreach/data"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

type startupSeed struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Domain     string        `json:"domain"`
	WebsiteURL string        `json:"website_url"`
	Stage      string        `json:"stage"`
	City       string        `json:"city"`
	Sector     string        `json:"sector"`
	Stack      []string      `json:"stack"`
	Summary    string        `json:"summary"`
	SourceURL  string        `json:"source_url"`
	Founders   []founderSeed `json:"founders"`
}

type founderSeed struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Role          string   `json:"role"`
	LinkedInURL   string   `json:"linkedin_url"`
	GitHubHandle  string   `json:"github_handle"`
	Education     string   `json:"education"`
	PastCompanies []string `json:"past_companies"`
	Hooks         []string `json:"hooks"`
	EmailPattern  string   `json:"email_pattern"`
}

// Open initializes a pure-Go SQLite connection with WAL mode, foreign keys,
// single writer connection pooling, idempotent migrations, and seed data.
func Open(ctx context.Context, dbPath string) (*sql.DB, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("db path cannot be empty")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if dir := filepath.Dir(dbPath); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create db dir: %w", err)
			}
		}
	}

	dsn := buildSQLiteDSN(dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single persistent open connection keeps session PRAGMAs (foreign_keys, busy_timeout) active
	// and avoids SQLITE_BUSY contention between the background sweeper and HTTP requests.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	if err := configurePragmas(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := upsertSeedStartups(ctx, db, data.StartupsJSON); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func buildSQLiteDSN(dbPath string) string {
	if dbPath == ":memory:" || strings.HasPrefix(dbPath, "file:") {
		return dbPath
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		absPath = dbPath
	}
	u := url.URL{
		Scheme:   "file",
		Path:     absPath,
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)",
	}
	return u.String()
}

func configurePragmas(ctx context.Context, db *sql.DB) error {
	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA foreign_keys = ON;",
	}
	for _, p := range pragmas {
		if _, err := db.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("exec %q: %w", p, err)
		}
	}
	return nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("run schema migration: %w", err)
	}
	// Idempotently add session_id, drafts.length, and verifier cache columns to pre-existing SQLite files.
	for _, table := range []string{"profiles", "drafts", "outreach"} {
		if err := ensureColumn(ctx, db, table, "session_id", "TEXT NOT NULL DEFAULT 'default'"); err != nil {
			return err
		}
	}
	if err := ensureColumn(ctx, db, "drafts", "length", "TEXT NOT NULL DEFAULT 'standard'"); err != nil {
		return err
	}
	founderCols := []struct {
		name string
		ddl  string
	}{
		{"discovered_email", "TEXT NOT NULL DEFAULT ''"},
		{"discovered_source", "TEXT NOT NULL DEFAULT ''"},
		{"verified_at", "DATETIME"},
		{"confirmed_format", "TEXT NOT NULL DEFAULT ''"},
		{"verify_cache_json", "TEXT NOT NULL DEFAULT ''"},
		{"last_trace_json", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, col := range founderCols {
		if err := ensureColumn(ctx, db, "founders", col.name, col.ddl); err != nil {
			return err
		}
	}
	indexes := []string{
		"CREATE INDEX IF NOT EXISTS idx_profiles_session ON profiles(session_id, id DESC);",
		"CREATE INDEX IF NOT EXISTS idx_drafts_session ON drafts(session_id);",
		"CREATE INDEX IF NOT EXISTS idx_outreach_session ON outreach(session_id, id DESC);",
	}
	for _, idxSQL := range indexes {
		if _, err := db.ExecContext(ctx, idxSQL); err != nil {
			return fmt.Errorf("create session index: %w", err)
		}
	}
	return nil
}

func ensureColumn(ctx context.Context, db *sql.DB, table, column, ddlType string) error {
	rows, err := db.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s);", table))
	if err != nil {
		return fmt.Errorf("inspect %s schema: %w", table, err)
	}
	found := false
	for rows.Next() {
		var (
			cid        int
			name, ctype string
			notnull    int
			dflt       any
			pk         int
		)
		if scanErr := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); scanErr != nil {
			_ = rows.Close()
			return fmt.Errorf("scan table_info(%s): %w", table, scanErr)
		}
		if strings.EqualFold(name, column) {
			found = true
			break
		}
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close table_info(%s): %w", table, err)
	}
	if found {
		return nil
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s;", table, column, ddlType)); err != nil {
		return fmt.Errorf("add %s.%s column: %w", table, column, err)
	}
	return nil
}

func upsertSeedStartups(ctx context.Context, db *sql.DB, rawJSON []byte) error {
	var seeds []startupSeed
	if err := json.Unmarshal(rawJSON, &seeds); err != nil {
		return fmt.Errorf("unmarshal startups seed: %w", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin seed tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	startupStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO startups (id, name, domain, website_url, stage, city, sector, stack_json, summary, source_url)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			domain = excluded.domain,
			website_url = excluded.website_url,
			stage = excluded.stage,
			city = excluded.city,
			sector = excluded.sector,
			stack_json = excluded.stack_json,
			summary = excluded.summary,
			source_url = excluded.source_url
	`)
	if err != nil {
		return fmt.Errorf("prepare startup upsert: %w", err)
	}
	defer startupStmt.Close()

	// ON CONFLICT(id) DO UPDATE updates static seed metadata ONLY, preserving all live verification
	// state (verified_at, email_confidence, discovered_email, discovered_source, mx_provider, spf_present, dmarc_present, verify_cache_json, last_trace_json).
	founderStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO founders (id, startup_id, name, role, linkedin_url, github_handle, education, past_companies_json, hooks_json, email_pattern)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			startup_id = excluded.startup_id,
			name = excluded.name,
			role = excluded.role,
			linkedin_url = excluded.linkedin_url,
			github_handle = excluded.github_handle,
			education = excluded.education,
			past_companies_json = excluded.past_companies_json,
			hooks_json = excluded.hooks_json,
			email_pattern = excluded.email_pattern
	`)
	if err != nil {
		return fmt.Errorf("prepare founder upsert: %w", err)
	}
	defer founderStmt.Close()

	for _, st := range seeds {
		stackJSON, err := json.Marshal(nonNilSlice(st.Stack))
		if err != nil {
			return fmt.Errorf("marshal stack for %s: %w", st.ID, err)
		}
		if _, err := startupStmt.ExecContext(ctx,
			st.ID, st.Name, st.Domain, st.WebsiteURL, st.Stage, st.City, st.Sector,
			string(stackJSON), st.Summary, st.SourceURL,
		); err != nil {
			return fmt.Errorf("insert startup %s: %w", st.ID, err)
		}

		for _, f := range st.Founders {
			pastJSON, err := json.Marshal(nonNilSlice(f.PastCompanies))
			if err != nil {
				return fmt.Errorf("marshal past_companies for %s: %w", f.ID, err)
			}
			hooksJSON, err := json.Marshal(nonNilSlice(f.Hooks))
			if err != nil {
				return fmt.Errorf("marshal hooks for %s: %w", f.ID, err)
			}
			if _, err := founderStmt.ExecContext(ctx,
				f.ID, st.ID, f.Name, f.Role, f.LinkedInURL, f.GitHubHandle,
				f.Education, string(pastJSON), string(hooksJSON), f.EmailPattern,
			); err != nil {
				return fmt.Errorf("insert founder %s: %w", f.ID, err)
			}
		}
	}

	if err := startupStmt.Close(); err != nil {
		return fmt.Errorf("close startup stmt: %w", err)
	}
	if err := founderStmt.Close(); err != nil {
		return fmt.Errorf("close founder stmt: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit seed tx: %w", err)
	}
	return nil
}

func nonNilSlice(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
