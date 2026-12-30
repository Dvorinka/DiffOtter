#!/usr/bin/env bash
# DiffOtter self-hosted app installer (Docker Compose, PostgreSQL included).
#
#   curl -fsSL https://raw.githubusercontent.com/Dvorinka/DiffOtter/main/scripts/install-app.sh | bash
#
# Downloads the source release, generates local secrets in .env, and builds and
# starts the API plus the embedded Review Desk. Add --with-webhook to also run
# the signed webhook ingress and review worker (compose profile "shadow").
# Options:
#   --version vX.Y.Z     install a pinned release tag (default: latest release)
#   --dir DIR            target directory (default: ./diffotter)
#   --no-start           prepare the checkout and .env, do not run Docker Compose
#   --with-webhook       start the shadow profile (webhook + worker) too
#   --dry-run            print the plan; write and start nothing
#   --force              extract over an existing non-empty target directory
#   -h, --help           show this help
# Environment overrides: DIFFOTTER_VERSION, DIFFOTTER_DIR, DIFFOTTER_API_PORT,
# DIFFOTTER_WEBHOOK_PORT, DIFFOTTER_RELEASE_BASE_URL
set -euo pipefail

REPO="Dvorinka/DiffOtter"
VERSION="${DIFFOTTER_VERSION:-}"
DIR="${DIFFOTTER_DIR:-./diffotter}"
NO_START=0
WITH_WEBHOOK=0
DRY_RUN=0
FORCE=0
RELEASE_BASE="${DIFFOTTER_RELEASE_BASE_URL:-}"
PORT="${DIFFOTTER_API_PORT:-8080}"
WEBHOOK_PORT="${DIFFOTTER_WEBHOOK_PORT:-8787}"

say()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
info() { printf '    %s\n' "$*"; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "required tool not found: $1"; }

usage() {
  sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'
  exit 0
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) [[ $# -ge 2 ]] || die "--version needs a value, e.g. --version v3.2.0"; VERSION="$2"; shift ;;
    --version=*) VERSION="${1#--version=}" ;;
    --dir) [[ $# -ge 2 ]] || die "--dir needs a directory"; DIR="$2"; shift ;;
    --dir=*) DIR="${1#--dir=}" ;;
    --port) [[ $# -ge 2 ]] || die "--port needs a value"; PORT="$2"; shift ;;
    --port=*) PORT="${1#--port=}" ;;
    --no-start) NO_START=1 ;;
    --with-webhook) WITH_WEBHOOK=1 ;;
    --dry-run) DRY_RUN=1 ;;
    --force) FORCE=1 ;;
    -h|--help) usage ;;
    *) die "unknown argument: $1 (try --help)" ;;
  esac
  shift
done

case "$PORT" in ''|*[!0-9]*) die "--port must be a number" ;; esac
case "$WEBHOOK_PORT" in ''|*[!0-9]*) die "DIFFOTTER_WEBHOOK_PORT must be a number" ;; esac

need curl
need tar
if [[ $DRY_RUN -eq 0 && $NO_START -eq 0 ]]; then
  need docker
  docker compose version >/dev/null 2>&1 || die "docker compose v2 is required"
fi

if [[ -z "$VERSION" ]]; then
  if [[ $DRY_RUN -eq 1 ]]; then
    say "dry-run: no version pinned (set DIFFOTTER_VERSION or --version vX.Y.Z); skipping latest lookup"
    VERSION="vX.Y.Z"
  else
    loc=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" 2>/dev/null) ||
      die "could not resolve the latest DiffOtter release - pin one with --version v3.2.0"
    VERSION=${loc##*/tag/}
    [[ -n "$VERSION" && "$VERSION" != "$loc" ]] || die "could not read version from '$loc'"
  fi
fi
case "$VERSION" in v*) ;; *) VERSION="v$VERSION" ;; esac
if [[ -n "$RELEASE_BASE" ]]; then
  src_url="${RELEASE_BASE%/}/$VERSION.tar.gz"
else
  src_url="https://github.com/$REPO/archive/refs/tags/$VERSION.tar.gz"
fi

if [[ -e "$DIR" && ! -d "$DIR" ]]; then
  die "$DIR exists and is not a directory"
fi
if [[ -d "$DIR" ]] && [[ -n "$(ls -A "$DIR" 2>/dev/null)" ]] && [[ $FORCE -eq 0 ]]; then
  die "$DIR is not empty (use --dir elsewhere or --force to extract over it; an existing .env is preserved)"
fi

if [[ $DRY_RUN -eq 1 ]]; then
  say "dry-run: source $src_url"
  say "dry-run: target $DIR"
  info "writes .env with generated POSTGRES_PASSWORD and DIFFOTTER_API_TOKEN (keeps an existing .env)"
  info "starts: docker compose up -d --build$([[ $WITH_WEBHOOK -eq 1 ]] && printf ' --profile shadow')"
  info "dashboard: http://127.0.0.1:${PORT}/"
  exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
say "Downloading DiffOtter $VERSION"
curl -fsSL -o "$tmp/source.tar.gz" "$src_url" || die "download failed: $src_url"
while IFS= read -r member; do
  [[ -n "$member" ]] || continue
  case "$member" in /*) die "unsafe archive member: $member" ;; esac
  case "/$member/" in */../*) die "unsafe archive member: $member" ;; esac
done < <(tar -tzf "$tmp/source.tar.gz")
mkdir -p "$DIR"
tar -xzf "$tmp/source.tar.gz" -C "$DIR" --strip-components=1 || die "could not extract source archive"
[[ -f "$DIR/docker-compose.yml" ]] || die "extracted source is missing docker-compose.yml"

rand_hex() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex 16
  else
    od -An -N16 -tx1 /dev/urandom | tr -d ' \n'
  fi
}
if [[ ! -f "$DIR/.env" ]]; then
  [[ -f "$DIR/.env.example" ]] || die "missing .env.example in source release"
  cp "$DIR/.env.example" "$DIR/.env"
  chmod 600 "$DIR/.env"
  pg_pass=$(rand_hex)
  api_token=$(rand_hex)
  sed -i.bak \
    -e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=${pg_pass}|" \
    -e "s|^DIFFOTTER_API_TOKEN=.*|DIFFOTTER_API_TOKEN=${api_token}|" \
    -e "s|^DIFFOTTER_API_URL=.*|DIFFOTTER_API_URL=http://127.0.0.1:${PORT}|" \
    -e "s|^DIFFOTTER_API_PORT=.*|DIFFOTTER_API_PORT=${PORT}|" \
    -e "s|^DIFFOTTER_WEBHOOK_PORT=.*|DIFFOTTER_WEBHOOK_PORT=${WEBHOOK_PORT}|" \
    "$DIR/.env"
  rm -f "$DIR/.env.bak"
  info "wrote $DIR/.env with generated secrets (mode 0600)"
else
  info "kept existing $DIR/.env"
fi

if [[ $NO_START -eq 1 ]]; then
  say "Prepared $DIR. Start it with: cd $DIR && docker compose up -d --build"
  exit 0
fi

compose=(docker compose --env-file "$DIR/.env" -f "$DIR/docker-compose.yml")
if [[ $WITH_WEBHOOK -eq 1 ]]; then
  compose+=(--profile shadow)
fi
if [[ $WITH_WEBHOOK -eq 1 ]]; then
  say "Starting DiffOtter (API, web UI, shadow webhook and worker)"
else
  say "Starting DiffOtter (API and web UI)"
fi
(cd "$DIR" && "${compose[@]}" up -d --build) || die "docker compose failed"
say "DiffOtter is starting at http://127.0.0.1:${PORT}/"
info "API token is stored in $DIR/.env; sign in on the landing page with it when requested."
info "Check readiness: curl -fsS http://127.0.0.1:${PORT}/v1/readyz"
