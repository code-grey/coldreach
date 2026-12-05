.PHONY: dev build frontend test doctor docker-up docker-down

frontend:
	@if command -v npm >/dev/null 2>&1; then \
		cd frontend && npm install --no-audit --no-fund && npm run check && npm run build; \
	else \
		docker run --rm -v "$(CURDIR)/frontend:/app" -w /app node:22-alpine sh -c "npm install --no-audit --no-fund && npm run check && npm run build"; \
	fi

build: frontend
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/coldreach ./cmd/server

dev:
	CGO_ENABLED=0 go run ./cmd/server

test:
	CGO_ENABLED=0 go vet ./...
	CGO_ENABLED=0 go test -count=1 -v ./...

doctor:
	CGO_ENABLED=0 go run ./cmd/server --doctor

docker-up:
	docker compose up --build

docker-down:
	docker compose down
