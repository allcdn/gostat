#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

arch=${GOARCH:-$(go env GOHOSTARCH)}
case "$arch" in
    amd64|arm64) ;;
    *) echo "Supported Linux package architectures: amd64, arm64" >&2; exit 1 ;;
esac

name="gostat-linux-$arch"
mkdir -p dist
stage=$(mktemp -d "dist/.build-$arch.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
bundle="$stage/$name"
mkdir "$bundle"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -mod=readonly -trimpath -tags timetzdata \
    -ldflags="-s -w" -o "$bundle/gostat" ./cmd/gostat
install -m 0644 deploy/native/{gostat.env.example,nginx-gostat.conf} \
    deploy/bind-legacy-admin.sql "$bundle/"
install -m 0644 docs/baota-install.md "$bundle/INSTALL.md"
tar -C "$stage" -czf "$stage/$name.tar.gz" "$name"
(cd "$stage" && sha256sum "$name.tar.gz" > "$name.tar.gz.sha256")
mv -f -- "$stage/$name.tar.gz" "$stage/$name.tar.gz.sha256" dist/
printf 'dist/%s.tar.gz\ndist/%s.tar.gz.sha256\n' "$name" "$name"
