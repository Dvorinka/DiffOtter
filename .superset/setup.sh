#!/usr/bin/env bash
set -euo pipefail

# DiffOtter workspace setup.
# Runs inside each new T3 Code worktree so the project boots ready to build.

echo "[diffotter] checking Go toolchain"
if ! command -v go >/dev/null 2>&1; then
  echo "[diffotter] ERROR: go is not installed" >&2
  exit 1
fi
go version

echo "[diffotter] initializing Go module"
if [ ! -f go.mod ]; then
  go mod init github.com/Dvorinka/DiffOtter
fi
go mod tidy

echo "[diffotter] preparing project directories"
mkdir -p cmd/diffotter internal/review internal/github internal/snapshot

echo "[diffotter] setup complete"
