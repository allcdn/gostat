#!/usr/bin/env bash
set -euo pipefail

[ "$#" -eq 1 ] || { echo "usage: scripts/restore.sh path/to/backup.sql.gz" >&2; exit 1; }
file=$(realpath -- "$1")
[ -s "$file" ] || { echo "backup file not found: $file" >&2; exit 1; }
cd "$(dirname "$0")/.."
[ -f .env ] || { echo ".env is required" >&2; exit 1; }

echo "Restore replaces existing tables and can overwrite data. Set CONFIRM_RESTORE=yes to continue." >&2
[ "${CONFIRM_RESTORE:-}" = "yes" ] || exit 1
case "$file" in
  *.gz) gzip -t "$file" && gzip -dc "$file" ;;
  *) cat "$file" ;;
esac | docker compose --env-file .env -f deploy/docker-compose.yml exec -T db sh -c 'exec mariadb -u"$MARIADB_USER" -p"$MARIADB_PASSWORD" "$MARIADB_DATABASE"'
printf 'restore completed: %s\n' "$file"
