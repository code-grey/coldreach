# Project Specification: ColdReach — Cold-Emailing Tool for Indian Startups

Build a complete, working, end-to-end cold-outreach web application for candidates applying to Indian tech startups (inspired by mpped.com's 5-screen flow), engineered as a frugal, zero-API-key, single-binary **Go + SQLite + embedded Svelte 5** application with Docker Compose support.

---

## 1. Role & Non-Negotiable Engineering Rules

Act as a pragmatic founding systems & full-stack engineer. Prioritize working end-to-end flows, zero-dependency reliability, low memory footprint (<50 MB RAM), and clean, readable code over over-abstraction.

1. **Stack:**
   - **Backend:** Go 1.23+ using standard library `net/http` (Go 1.22+ method/path routing — no Gin/Echo/Fiber).
   - **Database:** Pure-Go SQLite via `modernc.org/sqlite` (`CGO_ENABLED=0`, NO CGO, NO ORMs — write raw parameterized SQL).
   - **Frontend:** Svelte 5 + Vite SPA built statically to `frontend/dist` and embedded directly into the Go binary via `//go:embed` (same origin, zero CORS).
2. **Zero API Keys (Strict):**
   - Never add OpenAI, Anthropic, Gemini, Hunter, or Apollo API keys or paid SDKs. Never commit `.env` files.
   - All AI extraction and drafting MUST sit behind `internal/drafter.LLMProvider` with two implementations:
     - `OllamaProvider`: calls local `OLLAMA_URL` (default `http://localhost:11434`, model `OLLAMA_MODEL` default `qwen2.5:3b`, 15s timeout).
     - `GroundedFallbackProvider`: deterministic zero-key parser + fact-grounded email synthesizer so a public 512 MB RAM hosted container works instantly at $0/month with zero external keys.
   - Auto-detect Ollama availability at startup and via `/api/doctor`; seamlessly fall back to `GroundedFallbackProvider` if unreachable, surfacing the active mode in the UI header.
3. **Hard Email Safety Lock (Strict):**
   - Real founders MUST NEVER be emailed during assignment mode.
   - `POST /api/outreach/send` MUST parse the recipient email domain and reject (`400 Bad Request`) if it matches ANY `domain` in the `startups` table, or if the email is empty/invalid.
   - If `SMTP_HOST` is configured (e.g., Mailpit in Docker Compose), send a real RFC-5322 email via `net/smtp` to `test_recipient`.
   - If `SMTP_HOST` is unset (hosted demo mode), do not fail: log the outreach as `test_sent` with `delivery_mode: "preview_only"` and return both `mime_preview` and a prefilled `mailto:` URL.
4. **PDF Parsing Safety:**
   - Cap uploads at 5 MB. Validate `%PDF-` magic bytes (do not trust file extensions).
   - Extract text using `pdftotext -layout - -` via `os/exec` with a strict 5-second `context.WithTimeout`.
   - If extracted text is `< 100` characters, return `422 Unprocessable Entity` with a clear JSON message prompting the user to paste plain text.
5. **SQLite Discipline:**
   - Open with `WAL` journal mode, `busy_timeout=5000`, `synchronous=NORMAL`, `foreign_keys=ON`, and `db.SetMaxOpenConns(1)`.
   - Run idempotent `CREATE TABLE IF NOT EXISTS` migrations and idempotently seed `data/startups.json` on startup if `startups` is empty, so ephemeral free-tier restarts never boot blank.
6. **Live Domain & Email Verifier (`internal/verifier`):**
   - Bounded worker pool (max 5 workers) with 3-second per-domain context timeouts.
   - **Fast mode (default):** Generates top 4 founder email permutations (`first@`, `first.last@`, `f.last@`, `firstl@`), runs `net.LookupMX` (classifies Google Workspace / Microsoft 365 / Zoho / Proton / Custom) and `net.LookupTXT` (parses SPF + DMARC presence).
   - **Optional Deep probe:** If `deep_probe: true`, attempt a port-25 SMTP handshake with a strict 1.5-second timeout. If blocked or timed out, cleanly return `smtp_probe: "port_25_blocked"` — never return HTTP 500.
7. **Opt-In Self-Pinger:**
   - Only launch a background `/healthz` pinger goroutine if `KEEPALIVE_URL` is non-empty (using `KEEPALIVE_INTERVAL_MIN`, default `14`). Disabled completely when unset.
8. **Minimalist UI/UX:**
   - Crisp, high-contrast light theme inspired by Mapped (neutral grays, 1px borders, clean typography, monospace pills for stack/MX/match score). Use clean Tailwind CSS or scoped CSS — no heavy UI frameworks.

---

## 2. Directory Structure

```text
coldreach/
├── Makefile                      # dev, build, docker-up, test, doctor
├── Dockerfile                    # Multi-stage: Node (Svelte build) -> Go (CGO_ENABLED=0 embed) -> Alpine + poppler-utils
├── docker-compose.yml            # app + mailpit (SMTP :1025, UI :8025) + optional ollama profile
├── .env.example                  # Documented env vars (NO real secrets)
├── .gitignore                    # .env, *.db, *.db-wal, *.db-shm, frontend/node_modules, frontend/dist, bin/
├── README.md                     # Clear local, Docker, Ollama, and architecture docs
├── go.mod / go.sum
├── cmd/server/
│   └── main.go                   # --doctor CLI flag, server startup, graceful shutdown, optional KEEPALIVE_URL pinger
├── data/
│   ├── embed.go                  # //go:embed startups.json sample_profiles.json
│   ├── startups.json             # 25-30 curated real Indian tech startups + founders + hooks + source_urls
│   └── sample_profiles.json      # 2 one-click demo personas: "systems" and "fullstack"
├── internal/
│   ├── config/config.go          # PORT, DB_PATH, OLLAMA_URL, OLLAMA_MODEL, SMTP_HOST, SMTP_PORT, SMTP_FROM, KEEPALIVE_URL, KEEPALIVE_INTERVAL_MIN
│   ├── db/
│   │   ├── sqlite.go             # Connection setup, PRAGMAs, migrations, idempotent JSON seeding
│   │   └── schema.sql            # Embedded SQLite schema
│   ├── profile/
│   │   ├── pdf.go                # %PDF- magic bytes, 5MB limit, pdftotext subprocess
│   │   └── parser.go             # Ollama structured JSON extraction + deterministic fallback parser
│   ├── matcher/
│   │   └── ranker.go             # Hybrid ranker: 65% weighted tag/stack/domain overlap + 35% TF-IDF cosine similarity
│   ├── verifier/
│   │   └── dns.go                # Bounded goroutine worker pool: permutations + MX/SPF/DMARC + optional 1.5s SMTP probe
│   ├── drafter/
│   │   ├── provider.go           # LLMProvider interface, OllamaProvider, GroundedFallbackProvider
│   │   └── linter.go             # Word count check (<120 words), banned buzzword scanner, matched-hook presence check
│   ├── outreach/
│   │   └── sender.go             # Hard domain safety lock + Mailpit/SMTP sender + MIME preview/mailto generator
│   ├── doctor/
│   │   └── check.go              # Checks pdftotext, sqlite_wal, ollama reachability, smtp config, port 25
│   └── api/
│       ├── router.go             # net/http routes + embedded SPA fallback handler
│       └── handlers.go           # JSON handlers + consistent {"error": "..."} responses
└── frontend/
    ├── embed.go                  # //go:embed dist/*
    ├── package.json
    ├── vite.config.ts
    └── src/
        ├── App.svelte
        ├── lib/api.ts
        └── components/
            ├── TopNav.svelte         # 5-step navigation + inference mode pill + Doctor status modal
            ├── Onboarding.svelte     # Screen 1: 1-click sample personas, PDF upload, paste text, editable Fact Chips
            ├── MatchList.svelte      # Screen 2: Ranked founders, sector/search filters, "Why You Match" pills
            ├── FounderDrawer.svelte  # Screen 3: Detailed profile view, hooks, source link, live DNS/MX Verify button
            ├── DraftStudio.svelte    # Screen 4: Split view (Shared Facts + Draft Linter | Editable Email + Tone + Test Send)
            └── Tracker.svelte        # Screen 5: Outreach pipeline table, status dropdown, follow-up date, notes
```

---

## 3. SQLite Schema (`internal/db/schema.sql`)

```sql
CREATE TABLE IF NOT EXISTS profiles (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    headline TEXT NOT NULL DEFAULT '',
    education_json TEXT NOT NULL DEFAULT '[]',
    companies_json TEXT NOT NULL DEFAULT '[]',
    skills_json TEXT NOT NULL DEFAULT '[]',
    projects_json TEXT NOT NULL DEFAULT '[]',
    interests_json TEXT NOT NULL DEFAULT '[]',
    target_roles_json TEXT NOT NULL DEFAULT '[]',
    raw_text TEXT NOT NULL DEFAULT '',
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS startups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    domain TEXT NOT NULL UNIQUE,
    website_url TEXT NOT NULL,
    stage TEXT NOT NULL,
    city TEXT NOT NULL,
    sector TEXT NOT NULL,
    stack_json TEXT NOT NULL,
    summary TEXT NOT NULL,
    source_url TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS founders (
    id TEXT PRIMARY KEY,
    startup_id TEXT NOT NULL REFERENCES startups(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    role TEXT NOT NULL,
    linkedin_url TEXT NOT NULL DEFAULT '',
    github_handle TEXT NOT NULL DEFAULT '',
    education TEXT NOT NULL DEFAULT '',
    past_companies_json TEXT NOT NULL DEFAULT '[]',
    hooks_json TEXT NOT NULL DEFAULT '[]',
    email_pattern TEXT NOT NULL DEFAULT '',
    email_confidence TEXT NOT NULL DEFAULT 'mx_unverified',
    mx_provider TEXT NOT NULL DEFAULT '',
    spf_present INTEGER NOT NULL DEFAULT 0,
    dmarc_present INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS drafts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    founder_id TEXT NOT NULL REFERENCES founders(id) ON DELETE CASCADE,
    match_score INTEGER NOT NULL,
    match_reasons_json TEXT NOT NULL DEFAULT '[]',
    tone TEXT NOT NULL DEFAULT 'direct_technical',
    subject TEXT NOT NULL,
    body TEXT NOT NULL,
    generation_mode TEXT NOT NULL DEFAULT 'fallback',
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(profile_id, founder_id)
);

CREATE TABLE IF NOT EXISTS outreach (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    draft_id INTEGER NOT NULL REFERENCES drafts(id) ON DELETE CASCADE,
    founder_id TEXT NOT NULL REFERENCES founders(id) ON DELETE CASCADE,
    test_recipient TEXT NOT NULL,
    delivery_mode TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'test_sent',
    sent_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    followup_due_at DATETIME,
    notes TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_founders_startup ON founders(startup_id);
CREATE INDEX IF NOT EXISTS idx_outreach_status ON outreach(status);
```

---

## 4. Exact API Contracts

All API responses are JSON (`Content-Type: application/json`), errors return `{"error": "message"}`.

| Method & Path | Purpose | Request | Response (`200 OK`) |
| :--- | :--- | :--- | :--- |
| `GET /healthz` | Liveness / self-ping | — | `{"status":"ok"}` |
| `GET /api/doctor` | Runtime capability diagnostics | — | `{"pdftotext":true,"sqlite_wal":true,"ollama":{"reachable":false,"url":"...","model":"qwen2.5:3b"},"smtp":{"configured":true,"host":"mailpit"},"inference_mode":"fallback"}` |
| `POST /api/profile/parse` | Parse PDF or pasted CV text | `multipart/form-data` (`file`, `name`, `email`, `target_roles`, `proudest_project`) OR JSON `{"raw_text":"...","name":"...","email":"...","target_roles":[...],"proudest_project":"..."}` | `Profile` JSON with extracted facts |
| `POST /api/profile/sample/{key}` | Load demo persona (`systems` or `fullstack`) | — | `Profile` JSON |
| `GET /api/profile/current` | Fetch active profile | — | `Profile` JSON or `null` |
| `PUT /api/profile/current` | Save edits to Fact Chips | `Profile` JSON | Updated `Profile` JSON |
| `GET /api/matches` | Ranked founders for active profile | `?sector=&q=` | `{"profile_id":1,"matches":[{"founder":{...},"startup":{...},"score":88,"reasons":[{"category":"stack","label":"Go + SQLite overlap","weight":30}]}]}` |
| `GET /api/founders/{id}` | Detailed Profile View | — | `{"founder":{...},"startup":{...},"match":{...},"existing_draft":{...}|null}` |
| `POST /api/founders/{id}/verify` | Live MX/SPF/DMARC + pattern check | `{"deep_probe":false}` | `{"domain":"signoz.io","mx_provider":"Google Workspace","mx_hosts":[...],"spf":true,"dmarc":true,"patterns":["pranay@signoz.io",...],"smtp_probe":"skipped","confidence":"mx_verified_pattern"}` (also persists MX/SPF/DMARC onto the founder row) |
| `POST /api/drafts/generate` | Generate grounded cold email | `{"founder_id":"f_signoz_pranay","tone":"direct_technical"}` | `{"draft":{...},"shared_facts":[...],"lint":{"word_count":94,"ok":true,"warnings":[],"banned_hits":[]}}` |
| `PUT /api/drafts/{id}` | Save edited draft + re-lint | `{"subject":"...","body":"..."}` | `{"draft":{...},"lint":{...}}` |
| `POST /api/outreach/send` | Safety-locked test send | `{"draft_id":1,"test_recipient":"you@example.com"}` | `{"outreach":{...},"mime_preview":"...","mailto_url":"mailto:..."}` |
| `GET /api/outreach` | List outreach tracker items | `?status=` | `{"items":[...]}` |
| `PATCH /api/outreach/{id}` | Update status / notes / follow-up | `{"status":"replied","notes":"...","followup_due_at":"2026-12-11"}` | Updated `OutreachItem` |

---

## 5. Seed Dataset Requirements (`data/startups.json` & `data/sample_profiles.json`)

1. **`data/startups.json`**: Curate **25–30 real Indian tech startups** across **DevTools & Infra**, **Cybersecurity**, **AI Systems**, and **DeepTech/Data** (e.g., SigNoz, Last9, Devtron, Ente, Keploy, Hasura, TrueFoundry, Portkey, Composio, Sarvam AI, Bolna, CloudSEK, Sprinto, Scrut Automation, AccuKnox, Atlan, Appsmith, Hoppscotch, ToolJet, Dub/Novu-style India OSS teams, NewSpace Research, Ather/Raphe-adjacent robotics, etc.).
   - Use ONLY real public data (official sites, public YC directory, public GitHub orgs) and include a real `source_url` on every startup.
   - Each founder MUST have 2 concrete technical/product `hooks` (never generic fluff) and an inferred `email_pattern` (e.g., `first@domain.com`).
   - Schema per startup:
     ```json
     {
       "id": "st_signoz",
       "name": "SigNoz",
       "domain": "signoz.io",
       "website_url": "[https://signoz.io](https://signoz.io)",
       "stage": "Series A",
       "city": "Bengaluru / Remote",
       "sector": "DevTools & Infra",
       "stack": ["Go", "ClickHouse", "OpenTelemetry", "React", "TypeScript", "Docker", "Kubernetes"],
       "summary": "Open-source Datadog alternative built natively on OpenTelemetry and ClickHouse.",
       "source_url": "[https://github.com/SigNoz/signoz](https://github.com/SigNoz/signoz)",
       "founders": [
         {
           "id": "f_signoz_pranay",
           "name": "Pranay Prateek",
           "role": "Co-Founder & CEO",
           "linkedin_url": "[https://www.linkedin.com/in/pranay01/](https://www.linkedin.com/in/pranay01/)",
           "github_handle": "pranay01",
           "education": "IIT Madras",
           "past_companies": ["McKinsey", "Microsoft"],
           "hooks": [
             "Built SigNoz open-source observability in Go and ClickHouse as a lightweight Datadog alternative",
             "Strong developer-first open-source community with active GitHub contributors"
           ],
           "email_pattern": "first@signoz.io"
         }
       ]
     }
     ```
2. **`data/sample_profiles.json`**: Provide 2 realistic, distinctly different personas so switching between them visibly re-ranks the founder list:
   - `systems`: Backend / Systems / Security intern (Go, C, Linux namespaces/cgroups, SQLite WAL, MQTT, Docker, Kubernetes, cybersecurity tooling).
   - `fullstack`: Full-Stack / AI Product intern (TypeScript, React/SvelteKit, Python, FastAPI, Postgres, RAG, LLM agents, developer tools).

---

## 6. Matching Engine, Prompts & Anti-Slop Linter

1. **Hybrid Matcher (`internal/matcher/ranker.go`):**
   - **65% Deterministic Weighted Overlap:** Exact & normalized skill/stack matches (highest weight), sector/interest matches, target-role alignment, and open-source/builder signals. Every positive match appends a human-readable `MatchReason{Category, Label, Weight}`.
   - **35% Text Similarity:** Clean pure-Go TF-IDF cosine similarity between the candidate's projects/skills/raw profile and the startup's summary + founder hooks (works with zero external models).
   - Normalize final score to `0–100` and sort descending. Never return unexplained scores.
2. **Ollama CV Extraction Prompt:**
   - System: *"You are a strict resume parser. Extract ONLY facts explicitly stated in the provided text. Return raw JSON matching `{\"name\":string,\"education\":string[],\"companies\":string[],\"skills\":string[],\"projects\":[{\"name\":string,\"summary\":string,\"tech\":string[]}],\"interests\":string[]}`. Never invent facts. Output raw JSON only."*
3. **Ollama Email Generation Prompt:**
   - System: *"Write a concise, peer-level cold email from an engineering candidate to an Indian startup founder. Use ONLY facts present in the provided `user_facts`, `founder_facts`, and `matched_hooks` JSON. Max 110 words. Open directly with ONE concrete technical/product hook about their startup (no 'I hope this finds you well' or 'My name is...'). Connect 1–2 concrete things the candidate built directly to their stack. End with a single low-friction ask (10–15 min chat or sharing a repo). Banned words: passionate, innovative, synergy, delve, thrilled, excited to apply, cutting-edge, game-changing, rockstar, leverage. Support tones: `direct_technical`, `warm_peer`, `short_3liner`. Return raw JSON only: `{\"subject\":string,\"body\":string}`."*
4. **GroundedFallbackProvider:**
   - Produces genuinely sharp, tone-aware drafts (`direct_technical`, `warm_peer`, `short_3liner`) dynamically composed strictly from the candidate's top matched project + matched stack + the founder's real `hooks[0]`—keeping length under 110 words with zero banned buzzwords.
5. **Draft Linter (`internal/drafter/linter.go`):**
   - Runs on every generate and edit save. Flags `word_count > 120`, detects any banned buzzwords (case-insensitive), and warns if zero matched stack/hook terms appear in the body.

---

## 7. Frontend Requirements (5 Screens)

Implement a clean, fast Svelte 5 SPA with a persistent top stepper and an inference-mode pill (`Local Ollama` vs `Hosted Zero-Key Mode` + clickable Doctor modal):

1. **Screen 1 — Add Your Background:** Two 1-click Sample Persona buttons (`Systems/Backend Intern`, `Full-Stack/AI Intern`), PDF drag-and-drop upload, Paste Plain Text tab, plus optional target roles & proudest project inputs. Once parsed, render editable **Fact Chips** (Education, Companies, Skills, Projects, Interests) with a Save & Find Matches CTA.
2. **Screen 2 — Find the Right People:** Ranked list of Indian startup founders showing Match Score badge, Founder Name + Role, Startup Name + Stage + City + Sector, Stack tags, and explicit **"Why You Match"** pills. Include sector filter chips and search input.
3. **Screen 3 — Profile View (Drawer or Route):** Full founder & company card: summary, education, past companies, tech stack, public hooks, public `source_url` link, email pattern + MX/SPF/DMARC status, a live **"Verify Domain & MX"** button (calls `POST /api/founders/{id}/verify`), and **"Draft Cold Email"** CTA.
4. **Screen 4 — Review & Send Emails:** Split layout. Left panel: **Shared Facts Used** + live **Draft Quality Linter** (word count meter, buzzword check, grounding badge) + Tone selector (`Direct Technical`, `Warm Peer`, `Short 3-Liner`) + Regenerate button. Right panel: Editable Subject & Body, Test Recipient email input (with visible banner stating real founder emails are safety-locked), **"Send Test Email"** button, and Preview Modal showing rendered MIME output + `mailto:` button (or Mailpit confirmation link when SMTP is active).
5. **Screen 5 — Track Outreach:** Clean pipeline table listing every contacted founder, startup, test recipient, delivery mode, sent timestamp, editable Status selector (`Draft`, `Test Sent`, `Replied`, `Coffee Chat`, `No Response`), editable Follow-Up Date (default `+4 days`), and inline Notes save.

---

## 8. Execution & Verification Order

Execute strictly in these phases and verify each phase before moving to the next:

1. **Phase 1 — Data & DB:** Initialize `go.mod`, create `data/startups.json` (25–30 real Indian tech startups), `data/sample_profiles.json`, `internal/db/schema.sql`, `internal/db/sqlite.go`, and write unit tests verifying WAL mode + idempotent seeding.
2. **Phase 2 — Core Packages:** Implement `internal/config`, `internal/profile`, `internal/matcher`, `internal/verifier`, `internal/drafter`, `internal/outreach`, and `internal/doctor`. Write unit tests covering:
   - `%PDF-` magic-byte rejection on non-PDF input
   - Hybrid matcher re-ranking differently for `systems` vs `fullstack` personas
   - Draft linter flagging buzzwords and >120 words
   - Hard email safety lock rejecting any startup domain in `startups`
3. **Phase 3 — HTTP API & Server:** Implement `internal/api` and `cmd/server/main.go` (including `--doctor` flag, `/healthz`, and optional `KEEPALIVE_URL` pinger). Run `go test ./...`.
4. **Phase 4 — Svelte 5 Frontend:** Scaffold `frontend/` with Vite + Svelte 5, build all 5 screens wired to `/api/*`, run `npm run build`, embed `frontend/dist` in Go, and verify the single binary serves both UI and API cleanly.
5. **Phase 5 — Docker & Smoke Test:** Write multi-stage `Dockerfile` (Node build -> Go static build -> Alpine + `poppler-utils` + `ca-certificates`), `docker-compose.yml` (app + Mailpit + optional `ollama` profile), `.env.example`, `Makefile`, and concise `README.md`. Run `go test ./...`, build the binary, and run an end-to-end `curl` smoke test across `/healthz`, `/api/doctor`, `/api/profile/sample/systems`, `/api/matches`, `/api/founders/{id}/verify`, `/api/drafts/generate`, `/api/outreach/send` (both blocked founder domain and allowed test email), and `/api/outreach`.
