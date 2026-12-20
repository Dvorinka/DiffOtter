default:
    @just --list

build:
    go build -o bin/diffotter ./cmd/diffotter

test:
    go test ./...

test-race:
    go test -race ./...

vet:
    go vet ./...

lint:
    golangci-lint run ./...

vuln:
    govulncheck ./...

fmt:
    gofmt -w cmd internal

check:
    test -z "$(gofmt -l cmd internal)"
    go vet ./...
    golangci-lint run ./...
    go test ./...
    go build ./...
