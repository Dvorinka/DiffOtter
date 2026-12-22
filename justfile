default:
    @just --list

build:
    GOTMPDIR="$HOME/.cache/gotmp" go build -o bin/diffotter ./cmd/diffotter

test:
    GOTMPDIR="$HOME/.cache/gotmp" go test ./...

test-race:
    GOTMPDIR="$HOME/.cache/gotmp" go test -race ./...

vet:
    GOTMPDIR="$HOME/.cache/gotmp" go vet ./...

lint:
    GOTMPDIR="$HOME/.cache/gotmp" golangci-lint run ./...

vuln:
    GOTMPDIR="$HOME/.cache/gotmp" govulncheck ./...

fmt:
    gofmt -w cmd internal

check:
    test -z "$(gofmt -l cmd internal)"
    GOTMPDIR="$HOME/.cache/gotmp" go vet ./...
    GOTMPDIR="$HOME/.cache/gotmp" golangci-lint run ./...
    GOTMPDIR="$HOME/.cache/gotmp" go test ./...
    GOTMPDIR="$HOME/.cache/gotmp" go build ./...

web-gen:
    pnpm --dir web run gen:api

web-lint:
    pnpm --dir web run typecheck
    pnpm --dir web run lint

web-build:
    pnpm --dir web run build
    rm -rf internal/webui/dist/*
    cp -r web/dist/* internal/webui/dist/

web-check: web-gen web-lint web-build

build-all: web-build build

check-all: check web-check

ui-demo:
    bin/diffotter ui --demo --listen 127.0.0.1:8080

ui-local:
    bin/diffotter ui --local --listen 127.0.0.1:8080

sbom:
    python3 scripts/generate_sbom.py .cache/diffotter-sbom.cdx.json 0.8.0
