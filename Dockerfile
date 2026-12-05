# Stage 1: Build Svelte 5 SPA
FROM node:22-alpine AS frontend-builder
WORKDIR /src/frontend
COPY frontend/package.json ./
RUN npm install --no-audit --no-fund
COPY frontend/ ./
RUN npm run check && npm run build

# Stage 2: Build static Go binary with embedded frontend + seed data
FROM golang:alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend-builder /src/frontend/dist ./frontend/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/coldreach ./cmd/server

# Stage 3: Minimal runtime image with poppler-utils (pdftotext)
FROM alpine:3.21
RUN apk add --no-cache poppler-utils ca-certificates tzdata \
    && adduser -D -u 10001 coldreach \
    && mkdir -p /data \
    && chown -R coldreach:coldreach /data

COPY --from=go-builder /out/coldreach /usr/local/bin/coldreach

USER coldreach
WORKDIR /data

ENV PORT=8080 \
    DB_PATH=/data/coldreach.db \
    OLLAMA_URL=http://localhost:11434 \
    OLLAMA_MODEL=qwen2.5:3b \
    SMTP_PORT=1025 \
    SMTP_FROM=coldreach@localhost \
    KEEPALIVE_INTERVAL_MIN=14

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/coldreach"]
