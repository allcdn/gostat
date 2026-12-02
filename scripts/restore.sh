#!/usr/bin/env sh
set -eu

[ "$#" -eq 1 ] || { echo "usage: scripts/restore.sh path/to/backup.sql.gz" >&2; exit 1; }
file="$1"
[ -s "$file" ] || { echo "backup file not found: $file" >&2; exit 1; }
cd "$(dirname "$0")/.."
[ -f .env ] || { echo ".env is required" >&2; exit 1; }
set -a
. ./.env
set +a

echo "Restore replaces existing tables and can overwrite data. Set CONFIRM_RESTORE=yes to continue." >&2
[ "${CONFIRM_RESTORE:-}" = "yes" ] || exit 1
case "$file" in
  *.gz) gzip -dc "$file" ;;
  *) cat "$file" ;;
esac | docker compose --env-file .env -f deploy/docker-compose.yml exec -T db mariadb -u"${MARIADB_USER}" -p"${MARIADB_PASSWORD}" "${MARIADB_DATABASE:-gostat}"
printf 'restore completed: %s\n' "$file"
