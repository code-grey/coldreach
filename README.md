# ColdReach — Grounded Cold-Emailing for Indian Startups

A frugal, zero-API-key, single-binary **Go + SQLite + embedded Svelte 5** cold-outreach workspace tailored for engineering candidates targeting Indian tech startups.

## Architecture

- **Backend:** Go standard library `net/http` (Go 1.22+ method/path routing), pure-Go SQLite via `modernc.org/sqlite` (`CGO_ENABLED=0`, WAL mode, `MaxOpenConns(1)`).
- **Seed Database:** 30 curated real Indian tech startups across **DevTools & Infra**, **Cybersecurity**, **AI Systems**, and **DeepTech/Data**, embedded in `data/startups.json` and seeded idempotently on startup.
- **PDF & Resume Parser:** Validates `%PDF-` magic bytes (5 MB limit), extracts layout coordinates via `pdftotext -bbox-layout` with geometric two-column de-interleaving (and `-layout` fallback), plus editable Fact Chips.
- **Zero-Key AI & Auto-Fallback:** Uses local Ollama (`OLLAMA_URL`, default `qwen2.5:3b`) when reachable, and seamlessly switches to `GroundedFallbackProvider` when offline.
- **Hybrid Matcher:** 65% deterministic weighted overlap (stack, sector, target role, open-source signals) + 35% pure-Go TF-IDF cosine similarity.
- **Live Domain & Email Verifier:** Bounded 5-worker DNS pool checking MX provider, SPF, DMARC, top-4 email permutations, and optional 1.5s port-25 SMTP probe (`port_25_blocked` safe fallback).
- **Hard Email Safety Lock:** `POST /api/outreach/send` rejects (`400`) any recipient matching a real domain in `startups`. Sends to `test_recipient` via SMTP when `SMTP_HOST` is set, or logs `preview_only` with RFC-5322 MIME preview + `mailto:` link when unset.

## Quick Start (Docker Compose)

```bash
docker compose up --build
```

- **App UI & API:** `http://localhost:8080`
- **Mailpit Web Inbox:** `http://localhost:8025` (captures all test emails sent over `mailpit:1025`)
- **Optional Local Ollama:** `docker compose --profile ollama up --build`

## Local Go Development

```bash
make test     # Run go vet + full unit & API integration suite
make doctor   # Print runtime capability report JSON
make build    # Build Svelte 5 frontend (local npm or node:22-alpine) + static Go binary
./bin/coldreach
```

## Single-Container Deployment (Render / Koyeb / Railway)

Deploy directly from `Dockerfile`:
- Runs as a single Alpine container (`<50 MB` RAM) with `poppler-utils` and embedded frontend assets.
- Leave `SMTP_HOST` blank for zero-dependency `preview_only` mode (`mime_preview` + `mailto:`).
- Optionally set `KEEPALIVE_URL` to enable the `/healthz` self-pinger.
