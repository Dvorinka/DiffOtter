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

test-db:
    GOTMPDIR="$HOME/.cache/gotmp" DIFFOTTER_TEST_DSN="${DIFFOTTER_TEST_DSN:-host=127.0.0.1 port=5434 user=diffotter password=diffotter dbname=diffotter sslmode=disable}" go test -race -count=1 ./internal/store/postgres ./internal/cli

qa-browser:
    bash web/scripts/qa_browser.sh

qa-local:
    bash web/scripts/qa_local_mode.sh

backup-drill:
    bash scripts/backup_restore_drill.sh

offline-install-test:
    bash scripts/offline_install_test.sh

test-airgap:
    GOTMPDIR="$HOME/.cache/gotmp" go test ./internal/cli -run 'TestAirgap' -count=1 -v

release-check:
    bash scripts/release_tag_test.sh

bench:
    GOTMPDIR="$HOME/.cache/gotmp" go test -bench=. -benchtime=200ms ./internal/patch ./internal/engine

scale-bench:
    bash scripts/scale_bench.sh --keep --output-dir docs/bench/run

k8s-test:
    bash scripts/k8s_kind_test.sh

sbom:
    python3 scripts/generate_sbom.py .cache/diffotter-sbom.cdx.json 2.0.0
