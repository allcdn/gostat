#!/usr/bin/env bash
set -euo pipefail
umask 077

native=$(cd -- "$(dirname -- "$0")/../deploy/native" && pwd)
work=$(mktemp -d)
work=$(realpath -- "$work")
trap 'rm -rf -- "$work"' EXIT
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }
reject() { if "$@" >"$work/out" 2>"$work/err"; then fail "unexpected success: $*"; fi; }

bin="$work/bin"
mkdir "$bin"
# 将客户端命令的查找范围限制在测试夹具内，即使主机已安装 MariaDB 也如此。
for tool in bash cat date gzip ln mkdir mktemp realpath rm stat; do
    ln -s "$(type -P "$tool")" "$bin/$tool"
done
export TEST_CNF="$work/client options.cnf" TEST_LOG="$work/calls" TEST_IMPORT="$work/import"
cat >"$TEST_CNF" <<'CNF'
[client]
protocol=socket
socket=/nonexistent/gostat-native-test.sock
password=fixture-only-$(: > "$TEST_CNF.sourced")
CNF
chmod 600 "$TEST_CNF"
cat >"$work/client-stub" <<'STUB'
#!/usr/bin/env bash
set -eu
printf '%s\n' "${0##*/}" >>"$TEST_LOG"
[[ $1 == "--defaults-file=$TEST_CNF" && ${!#} == "$TEST_DB" ]]
for arg in "$@"; do
    case $arg in -p*|--password*|*fixture-only*) exit 91 ;; esac
done
case ${0##*/} in
    *dump*)
        printf '%s\n' "${TEST_SQL:-SELECT 1;}"
        if [[ ${TEST_PAUSE:-} == yes ]]; then
            printf 'ready\n' >&8
            read -rt 10 <&9
        fi
        exit "${TEST_DUMP_STATUS:-0}" ;;
    *)
        cat >"$TEST_IMPORT"
        exit "${TEST_CLIENT_STATUS:-0}" ;;
esac
STUB
chmod 700 "$work/client-stub"
for name in mariadb-dump mysqldump mariadb mysql 'custom dump' 'custom client'; do
    ln -s "$work/client-stub" "$bin/$name"
done
backup()  { PATH="$bin" TEST_DB=gostat bash "$native/backup.sh" "$TEST_CNF" gostat "$1"; }
restore() { PATH="$bin" TEST_DB=gostat_restore bash "$native/restore.sh" "$TEST_CNF" gostat_restore "$1"; }
unset CONFIRM_RESTORE
export MARIADB_DUMP_BIN="$bin/custom dump" MARIADB_BIN="$bin/custom client"

archive=$(backup "$work/backup dir")
[[ $(stat -c %a -- "$archive") == 600 ]] || fail 'backup mode'
reject restore "$archive"
CONFIRM_RESTORE=YES reject restore "$archive"
export CONFIRM_RESTORE=yes
cp -- "$archive" "$work/truncated.gz"
truncate -s -1 "$work/truncated.gz"
reject restore "$work/truncated.gz"
[[ $(cat "$TEST_LOG") == 'custom dump' ]] || fail 'client started before confirmation or CRC check'
restore "$archive" >/dev/null
[[ $(cat "$TEST_IMPORT") == 'SELECT 1;' ]] || fail 'imported SQL'
[[ $(cat "$TEST_LOG") == $'custom dump\ncustom client' && ! -e $TEST_CNF.sourced ]] || fail 'client/options contract'
TEST_CLIENT_STATUS=5 reject restore "$archive"

: >"$TEST_LOG"
chmod 640 "$TEST_CNF"
reject backup "$work/unsafe"
reject restore "$archive"
[[ ! -s $TEST_LOG ]] || fail 'accepted group-readable credentials'
chmod 400 "$TEST_CNF"
MARIADB_DUMP_BIN=missing-dump reject backup "$work/unused"
MARIADB_BIN=missing-client reject restore "$archive"
[[ ! -s $TEST_LOG ]] || fail 'ignored invalid client override'

TEST_DUMP_STATUS=3 reject backup "$work/failed"
real_gzip=$(type -P gzip)
export TEST_REAL_GZIP="$real_gzip"
rm -- "$bin/gzip"
cat >"$bin/gzip" <<'STUB'
#!/usr/bin/env bash
if [[ $1 == -c ]]; then
    cat >/dev/null
    printf 'damaged stream'
    exit "$TEST_GZIP_STATUS"
fi
exec "$TEST_REAL_GZIP" "$@"
STUB
chmod 700 "$bin/gzip"
TEST_GZIP_STATUS=1 reject backup "$work/failed"
TEST_GZIP_STATUS=0 reject backup "$work/failed"
[[ -z $(find "$work/failed" -mindepth 1 -print -quit) ]] || fail 'partial dump survived'
rm -- "$bin/gzip"
ln -s "$real_gzip" "$bin/gzip"

unset MARIADB_DUMP_BIN MARIADB_BIN
for pair in 'mariadb-dump mariadb' 'mysqldump mysql'; do
    read -r dump_name client_name <<<"$pair"
    : >"$TEST_LOG"
    path=$(backup "$work/path")
    restore "$path" >/dev/null
    expected=$(printf '%s\n' "$dump_name" "$client_name")
    [[ $(cat "$TEST_LOG") == "$expected" ]] || fail "PATH discovery: $pair"
    rm -- "$bin/$dump_name" "$bin/$client_name"
done

# 在 gzip 完成前暂停一个写入进程；两个写入进程会处于同一 UTC 秒内。
export MARIADB_DUMP_BIN='custom dump'
rm -- "$bin/date"
printf '#!/bin/sh\necho 20000101T000000Z\n' >"$bin/date"
chmod 700 "$bin/date"
mkfifo "$work/ready" "$work/resume"
exec 8<>"$work/ready" 9<>"$work/resume"
TEST_SQL=first TEST_PAUSE=yes backup "$work/simultaneous" >"$work/first.path" &
writer=$!
read -rt 10 <&8 || fail 'writer did not reach the dump'
shopt -s nullglob
visible=("$work/simultaneous"/*.sql.gz)
second=$(TEST_SQL=second backup "$work/simultaneous")
printf 'resume\n' >&9
wait "$writer"
first=$(cat "$work/first.path")
[[ ${#visible[@]} == 0 && $first != "$second" ]] || fail 'early publication or name collision'
[[ $(gzip -dc -- "$first") == first && $(gzip -dc -- "$second") == second ]] || fail 'backup overwritten'

printf 'Native backup/restore tests passed\n'
