package db

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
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

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single persistent open connection keeps session PRAGMAs (foreign_keys, busy_timeout) active
	// and avoids SQLITE_BUSY contention with WAL writes.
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
	if err := seedStartupsIfEmpty(ctx, db, data.StartupsJSON); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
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
	return nil
}

func seedStartupsIfEmpty(ctx context.Context, db *sql.DB, rawJSON []byte) error {
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM startups").Scan(&count); err != nil {
		return fmt.Errorf("count startups: %w", err)
	}
	if count > 0 {
		return nil
	}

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
	`)
	if err != nil {
		return fmt.Errorf("prepare startup insert: %w", err)
	}
	defer startupStmt.Close()

	founderStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO founders (id, startup_id, name, role, linkedin_url, github_handle, education, past_companies_json, hooks_json, email_pattern)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare founder insert: %w", err)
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
