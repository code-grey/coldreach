# Engineering Devlog — ColdReach

A concise, candid record of production failures encountered while building ColdReach, why naive approaches broke, and the architectural fixes verified by tests and live audits.

---

## 1. Email Discovery Under Rate Limits & Port-25 Blocks

- **Failure:**
  - Cloud PaaS hosts block outbound TCP Port 25 by default, making blanket SMTP probing unusable in hosted deployments.
  - Unauthenticated GitHub REST API calls hit the `60 req/hr` ceiling quickly when resolving bare `github.com/{org}` URLs, while naive commit scraping misattributed coworker/contributor commits or forked upstream commits (`tensorrt_llm`) to founders.
  - Unauthenticated Gravatar v3 profile lookups cap strictly at `100 req/hr`.
- **Fix:**
  - Built a 5-stage Port-443/DNS verification funnel using REST -> `commits.atom` / `.patch` / HTML non-fork org-repo circuit breakers so discovery degrades gracefully without losing leads.
  - Added a pure-Go OpenPGP Tag-13 User ID packet extractor covering `github.com/{handle}.gpg` (zero REST quota), WKD, and Proton PKS.
  - Gated Gravatar v3 profile lookups strictly behind uncapped `?d=404` avatar hits (`200 OK` only), enforced monotonic confidence promotion so transient DNS/HTTP failures never downgrade cached verified hits, and made single-socket SMTP `RSET` probing strictly opt-in via `deep_probe=true` (explicitly excluding M365 `GetCredentialType` auth enumeration).

---

## 2. SQLite Concurrency & Race Hardening

- **Failure:**
  - Concurrent browser requests alongside the background verification sweeper risked `SQLITE_BUSY` errors and duplicate upstream probes for the same founder.
- **Fix:**
  - Configured pure-Go SQLite (`modernc.org/sqlite`) with WAL mode, `busy_timeout=5000`, `MaxOpenConns(1)`, and `url.URL`-escaped `file:` DSN parameters.
  - Added an indexed `verified_at` 24-hour TTL cache, per-founder verification mutex (`lockFounder`), a 15-second background pacer, and full `go test -race ./...` verification across all packages.

---

## 3. Resume Parsing Edge Cases (Layer 1 vs. Layer 2)

- **Failure:**
  - Real-world student resumes frequently use ALL-CAPS header names, prefixed section titles (`TECHNICAL SKILLS`, `TECHNICAL PROJECTS`), wrapped GitHub URLs across lines, bulletless `Title | Stack` blocks, `C++`/`C#` tokens, and zero prior internships (`companies: []`), causing brittle regexes to fragment projects or leak awkward `"Previously at ."` clauses.
  - Scanned or vector-outlined PDFs yielded `< 100` extracted characters under `pdftotext`.
- **Fix:**
  - Separated Layer 1 (`pdftotext -bbox-layout` + `-layout`, concurrency-bounded at 4, deliberately rejecting heavy Python `MarkItDown`/`Docling` containers) from Layer 2 (optional strict-JSON Ollama extractor with a generalized Go heuristic fallback and an exhaustive 96-template zero-experience drafter test suite).
  - Kept raw uploaded resume text ephemeral (`16 KB` response-only cap, never persisted in SQLite) and added a client-side `URL.createObjectURL` Side-by-Side PDF Preview + Extracted Text reference panel—preserved even on `< 100`-char failed PDF uploads alongside one-click manual Fact-Chip entry.

---

## 4. Local Ollama Cold-Load Timeouts, VRAM Pressure & Container Networking

- **Failure:**
  - Local 7B models (`qwen2.5-coder:7b`) timed out at `15s` on cold VRAM load and failed with HTTP 500 OOM errors inside 8 GB laptop GPUs at default context sizes.
  - Docker `--add-host` / network combinations prevented Mailpit hostname resolution when paired with host Ollama, and defaulting `OLLAMA_URL` to `localhost:11434` caused wasted timeout waits in hosted zero-key deployments.
- **Fix:**
  - Increased drafter timeout to `45s` (configurable via `OLLAMA_TIMEOUT_SEC`), enabled `keep_alive: "10m"`, capped context with `num_ctx: 2048`, surfaced the first `200` chars of non-2xx Ollama error bodies in fallback logs, moved Mailpit onto a shared Docker bridge network (`coldreach-net`), and made Ollama strictly opt-in via `OLLAMA_URL` / `OLLAMA_BASE_URL` (zero HTTP calls when unset).

---

## 5. Security, Safety Lock & Draft Hygiene

- **Failure:**
  - Naive substring matching produced false positives (`"go"` inside `"MongoDB"`, `"ai"` inside `"container"`), while long parenthetical chips or hooks could truncate mid-clause.
- **Fix:**
  - Implemented tokenized bigram matching, balanced parenthetical and dangling-modifier truncation guards with a deterministic `Lint` gate, same-origin CSRF checks, redacted `/api/doctor` diagnostics, strict `X-Session-ID` query scoping across profiles/drafts/outreach rows, and a fail-closed email domain safety lock (`HTTP 400`) hardened against subdomains, quoted local-part `mailto:` injection, non-ASCII homographs, CRLF headers, and IPv6 literals.
