#!/usr/bin/env bash
set -euo pipefail
umask 077

cd "$(dirname "$0")/.."
[ -f .env ] || { echo ".env is required" >&2; exit 1; }

mkdir -p backups
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
target="backups/gostat-${stamp}.sql.gz"
tmp=$(mktemp "backups/.gostat-${stamp}.XXXXXX")
trap 'rm -f "$tmp"' EXIT
docker compose --env-file .env -f deploy/docker-compose.yml exec -T db \
  sh -c 'exec mariadb-dump -u"$MARIADB_USER" -p"$MARIADB_PASSWORD" --single-transaction --quick --routines --events "$MARIADB_DATABASE"' \
  | gzip > "$tmp"
gzip -t "$tmp"
mv "$tmp" "$target"
printf '%s\n' "$target"
