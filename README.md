# ColdReach — Grounded Cold-Emailing for Indian Startups

**Check out** [ColdReach](https://coldreach-production-ad749e44.up.railway.app) · 
**Methodology Doc:** [Read my design decisions here](https://docs.google.com/document/d/1WB8F7YXyJMXNd3nXyhhvXUpSU_w26WCGZ063poYvXwo/edit?usp=sharing) · 
**Engineering Log:** [DEVLOG.md](./DEVLOG.md)

A frugal, zero-API-key, single-binary **Go + SQLite + embedded Svelte 5** cold-outreach workspace tailored for engineering candidates targeting Indian tech startups.

## Architecture

- **Backend:** Go standard library `net/http` (Go 1.22+ method/path routing), pure-Go SQLite via `modernc.org/sqlite` (`CGO_ENABLED=0`, WAL mode, `MaxOpenConns(1)`).
- **Seed Database:** 30 curated real Indian tech startups (`34` founders) across **DevTools & Infra**, **Cybersecurity**, **AI Systems**, and **DeepTech/Data**, embedded in `data/startups.json` and upserted idempotently without overwriting live verification state.
- **Hybrid Resume Parser:** Layer 1 validates `%PDF-` magic bytes (5 MB limit) and extracts layout coordinates via bounded `pdftotext -bbox-layout` (with `-layout` fallback). Layer 2 extracts candidate facts via optional local Ollama JSON extraction (`OLLAMA_URL` / `OLLAMA_BASE_URL`) or a generalized Go heuristic fallback (`parse_mode: "ollama" | "heuristic"`), paired with an in-memory-only side-by-side PDF / Extracted Text reference panel.
- **Zero-Key AI & Auto-Fallback:** Connects to local Ollama when `OLLAMA_URL` or `OLLAMA_BASE_URL` is configured and reachable, caps VRAM pressure (`num_ctx: 2048`), enforces grounding via `Lint`, and seamlessly falls back to the 96-template `GroundedFallbackProvider`.
- **Hybrid Matcher:** 65% deterministic weighted overlap (stack, sector, target role, open-source signals) + 35% pure-Go TF-IDF cosine similarity (full support for project-only / zero-experience profiles).
- **4-Stage Email & Domain Verifier (`internal/verifier`):**
  1. **DNS Gatekeeper:** MX provider detection, RFC 7505 Null MX (`0 .`), SPF, DMARC, RFC 8460 TLSRPT, and same-org SQLite cache seeding (`same_org_cache`).
  2. **Concurrent Port-443 Discovery:** GitHub REST + zero-quota `github.com/{handle}.gpg` OpenPGP Tag-13 extraction + HTML non-fork org repo fallback (`commits.atom` + `.patch`), HN Algolia search, and `security.txt` / `humans.txt`.
  3. **Existence & Cryptographic Oracles:** Gravatar SHA-256 (`?d=404`) + conditional Gravatar v3 confirmation, OpenPGP WKD, and Proton Mail PKS.
  4. **Opt-In Deep Probe (`deep_probe=true`):** OpenPGP VKS + single-socket port-25 SMTP catch-all check with `RSET` Top-3 verification (`verified_smtp_deliverable`) and graceful `port_25_blocked` fallback.
- **Hard Email Safety Lock:** `POST /api/outreach/send` strictly rejects (`HTTP 400`) any recipient domain (exact or subdomain) belonging to a startup in the database, blocks quoted local-part `mailto:` injection, CRLF headers, IPv6 literals, and non-ASCII homographs, and isolates sessions via `X-Session-ID`.

## Audited Benchmark Metrics (`$0` API Cost)

- **Seed Dataset (`data/startups.json`):** `30` startups / `34` founders — `30/30` source URLs live, `34/34` live MX resolved, `11` direct discovered + `2` pattern-confirmed = **`13/34` (`38.2%`)** verified/confirmed at **`$0`**.
- **Out-of-Sample Benchmark (`data/unseen_eval.json`):** `5` unseen Indian tech startups (`Plane`, `Frappe`, `Dodo Payments`, `Kombai`, `Neysa`) — `5/5` live MX resolved, **`4/5` (`80%`)** verified or pattern-confirmed at **`$0`** (`Frappe`, `Kombai`, `Dodo Payments`, `Neysa`).

## Complete Cross-Platform Docker Quickstart

### 1. Build & Doctor Check
```bash
docker build -t coldreach:prod .
docker run --rm coldreach:prod --doctor
```

### 2. Zero-Key Mode (macOS / Windows / Linux — No Ollama Needed)
```bash
docker run --rm -p 8080:8080 -v coldreach_data:/data coldreach:prod
```
Open `http://localhost:8080`. Runs in deterministic zero-key fallback mode (`ollama.configured: false`, `smtp.configured: false`, `preview_only` + escaped `mailto:`).

### 3. With Local Host Ollama (`OLLAMA_HOST=0.0.0.0:11434`)
First bind host Ollama so containers can reach port `11434`, and pull a model:
- **macOS:** `launchctl setenv OLLAMA_HOST "0.0.0.0:11434"` (then restart the Ollama desktop app)
- **Windows (PowerShell):** `$env:OLLAMA_HOST="0.0.0.0:11434"; ollama serve` (or set User Environment Variable `OLLAMA_HOST=0.0.0.0:11434` in Windows Settings and restart Ollama)
- **Linux (`systemd` + `ufw`):** add `Environment="OLLAMA_HOST=0.0.0.0:11434"` via `sudo systemctl edit ollama`, reload/restart `ollama`, and allow container bridge access if UFW is active (`sudo ufw allow in on docker0 to any port 11434 proto tcp`)

Pull a local model:
```bash
ollama pull qwen2.5-coder:7b   # 8 GB+ VRAM
# or lighter alternative:
ollama pull qwen2.5:3b         # lighter RAM / CPU
```

Run ColdReach connected to host Ollama:
- **macOS & Windows (Docker Desktop):**
  ```bash
  docker run --rm -p 8080:8080 -v coldreach_data:/data \
    -e OLLAMA_URL="http://host.docker.internal:11434" \
    -e OLLAMA_MODEL="qwen2.5-coder:7b" \
    coldreach:prod
  ```
- **Linux (Docker Engine):**
  ```bash
  docker run --rm --add-host=host.docker.internal:host-gateway -p 8080:8080 -v coldreach_data:/data \
    -e OLLAMA_URL="http://host.docker.internal:11434" \
    -e OLLAMA_MODEL="qwen2.5-coder:7b" \
    coldreach:prod
  ```

### 4. Full Local Sandbox (ColdReach + Host Ollama + Mailpit SMTP Capture)
Use a shared Docker bridge network (`coldreach-net`) so ColdReach can resolve `mailpit` by hostname while reaching host Ollama via `host.docker.internal` (add `--add-host=host.docker.internal:host-gateway` on Linux Docker Engine):
```bash
docker network create coldreach-net 2>/dev/null || true
docker run -d --name mailpit --network coldreach-net -p 1025:1025 -p 8025:8025 axllent/mailpit
docker run --rm --network coldreach-net -p 8080:8080 -v coldreach_data:/data \
  -e OLLAMA_URL="http://host.docker.internal:11434" \
  -e OLLAMA_MODEL="qwen2.5-coder:7b" \
  -e SMTP_HOST="mailpit" \
  -e SMTP_PORT="1025" \
  coldreach:prod
```
- **ColdReach UI:** `http://localhost:8080`
- **Mailpit Web Inbox:** `http://localhost:8025`
- **Diagnostics (`/api/doctor`):** `http://localhost:8080/api/doctor`

### 5. Reproducible CLI Audits Inside Docker
```bash
docker run --rm coldreach:prod --audit-data
docker run --rm coldreach:prod --audit-data --audit-file data/unseen_eval.json
```

## Environment Variables

| Variable | Default | Purpose |
| :--- | :--- | :--- |
| `PORT` | `8080` | HTTP listen port (`0.0.0.0:$PORT`) |
| `DB_PATH` | `./coldreach.db` (`/data/coldreach.db` in Docker) | SQLite database file path (WAL mode) |
| `OLLAMA_URL` / `OLLAMA_BASE_URL` | `""` (unconfigured) | Optional Ollama server URL (`OLLAMA_URL` takes precedence) |
| `OLLAMA_MODEL` | `qwen2.5:3b` | Ollama model tag (`qwen2.5-coder:7b`, `qwen2.5:3b`, etc.) |
| `OLLAMA_TIMEOUT_SEC` | `45` | Timeout in seconds for Ollama `/api/chat` requests |
| `SMTP_HOST` | `""` (preview-only) | Optional SMTP relay host (e.g. `mailpit` or `127.0.0.1`) |
| `SMTP_PORT` | `1025` | SMTP relay port |
| `ENABLE_BG_VERIFIER` | `true` | Toggle background 15s-paced Port-443 founder verifier |

## Local Development

```bash
cd frontend && npm run check && npm run build
cd ..
CGO_ENABLED=0 go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 go build -o bin/coldreach ./cmd/server
```
