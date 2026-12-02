#!/usr/bin/env sh
set -eu

cd "$(dirname "$0")/.."
[ -f .env ] || { echo ".env is required" >&2; exit 1; }
set -a
. ./.env
set +a

mkdir -p backups
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
target="backups/gostat-${stamp}.sql.gz"
docker compose --env-file .env -f deploy/docker-compose.yml exec -T db \
  mariadb-dump -u"${MARIADB_USER}" -p"${MARIADB_PASSWORD}" \
  --single-transaction --quick --routines --events "${MARIADB_DATABASE:-gostat}" \
  | gzip -9 > "$target"
test -s "$target"
printf '%s\n' "$target"
