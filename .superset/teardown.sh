#!/usr/bin/env bash
set -euo pipefail

# DiffOtter workspace teardown.
# Runs when a worktree is removed. Nothing persistent to clean up here
# beyond the worktree itself, which Superset deletes automatically.

echo "[diffotter] teardown complete"
