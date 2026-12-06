#!/usr/bin/env bash
# Builds the release bundle on Linux/macOS (CI uses this; on Windows use
# scripts\build.ps1). Expects the frontend to be built already
# (cd web && npm ci && npm run build).
#
#   bash scripts/build.sh 0.1.1
#
# Output in dist/: vpanel-linux-amd64, vpanel-linux-arm64, install.sh,
# SHA256SUMS, vpanel-<version>-linux.tar.gz
set -euo pipefail

version="${1:-0.0.0-dev}"
root="$(cd "$(dirname "$0")/.." && pwd)"
dist="${root}/dist"

if [[ ! -f "${root}/internal/webui/dist/index.html" ]]; then
  echo "internal/webui/dist/index.html is missing: build the frontend first (cd web && npm ci && npm run build)" >&2
  exit 1
fi

mkdir -p "${dist}"
find "${dist}" -maxdepth 1 -type f -delete

cd "${root}"
for arch in amd64 arm64; do
  echo "==> Compiling linux/${arch}"
  CGO_ENABLED=0 GOOS=linux GOARCH="${arch}" go build -trimpath \
    -ldflags "-s -w -X vpanel/internal/version.Version=${version}" \
    -o "${dist}/vpanel-linux-${arch}" ./cmd/vpanel
done

cp "${root}/deploy/install.sh" "${dist}/install.sh"
( cd "${dist}" && sha256sum vpanel-linux-amd64 vpanel-linux-arm64 install.sh > SHA256SUMS )
tar -czf "${dist}/vpanel-${version}-linux.tar.gz" -C "${dist}" vpanel-linux-amd64 vpanel-linux-arm64 install.sh SHA256SUMS

echo
ls -lh "${dist}"
