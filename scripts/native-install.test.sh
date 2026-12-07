#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
name="gostat-linux-${GOARCH:-$(go env GOHOSTARCH)}"
(cd dist && sha256sum -c "$name.tar.gz.sha256")
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
tar -xzf "dist/$name.tar.gz" -C "$work"
pkg="$work/$name"
cmp "$pkg/INSTALL.md" docs/baota-install.md
for asset in gostat.env.example nginx-gostat.conf; do
    cmp "$pkg/$asset" "deploy/native/$asset"
done
cmp "$pkg/bind-legacy-admin.sql" deploy/bind-legacy-admin.sql
[[ -x $pkg/gostat ]]
if [[ ${GOARCH:-$(go env GOHOSTARCH)} == "$(go env GOHOSTARCH)" ]]; then
    "$pkg/gostat" --version
fi

grep -Fxq 'GOSTAT_RUNTIME_CONFIG_PATH=./data/runtime-config.json' "$pkg/gostat.env.example"
grep -Fxq 'GOSTAT_GEO_IPDB_PATH=./data/qqwry.ipdb' "$pkg/gostat.env.example"
grep -Fq '程序启动时自动读取当前应用目录的 `gostat.env`' "$pkg/INSTALL.md"
grep -Fq 'Redis 8' "$pkg/INSTALL.md"
grep -Fq '正式切流前至少确认' "$pkg/INSTALL.md"
! grep -Fq 'production-readiness.md' "$pkg/INSTALL.md"
! grep -Fq '## 备份与恢复' "$pkg/INSTALL.md"
! grep -Fq 'mariadb-dump' "$pkg/INSTALL.md"
! grep -Fq '. ./gostat.env' "$pkg/INSTALL.md"
! grep -Fq 'set -a' "$pkg/INSTALL.md"
! grep -Eq '/(etc|opt|var)/gostat' "$pkg/gostat.env.example"
! find "$pkg" -maxdepth 1 -type f -name '*.sh' | grep -q .

printf 'Native package contents and local configuration defaults passed.\n'
