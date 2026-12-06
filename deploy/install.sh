#!/usr/bin/env bash
# VPanel installer.
#
#   sudo bash install.sh [--port N] [--entrance S] [--user S] [--no-firewall] [--no-tune]
#
# This script only does what has to happen before the binary can run: check
# the machine, install a handful of packages, put the binary in place. All
# real setup logic lives in `vpanel setup`, which this hands over to.
set -euo pipefail

if [[ ${EUID} -ne 0 ]]; then
  echo "Hãy chạy bằng root: sudo bash install.sh" >&2
  exit 1
fi

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

case "$(uname -m)" in
  x86_64)        bin="vpanel-linux-amd64" ;;
  aarch64|arm64) bin="vpanel-linux-arm64" ;;
  *) echo "Kiến trúc CPU không được hỗ trợ: $(uname -m)" >&2; exit 1 ;;
esac

if [[ ! -f "${here}/${bin}" ]]; then
  echo "Không thấy ${bin} cạnh install.sh" >&2
  exit 1
fi

# Catch a download or copy that was cut short.
if [[ -f "${here}/SHA256SUMS" ]]; then
  (cd "${here}" && grep " ${bin}\$" SHA256SUMS | sha256sum --check --status) || {
    echo "File ${bin} bị hỏng (sai mã SHA-256). Hãy tải lại." >&2
    exit 1
  }
fi

if [[ ! -d /run/systemd/system ]]; then
  echo "Máy này không chạy systemd nên không cài được VPanel." >&2
  exit 1
fi

# shellcheck disable=SC1091
. /etc/os-release
if [[ "${ID:-}" != "ubuntu" || ( "${VERSION_ID:-}" != "24.04" && "${VERSION_ID:-}" != "26.04" ) ]]; then
  echo "Cảnh báo: VPanel được kiểm thử trên Ubuntu 24.04 / 26.04, máy này là ${PRETTY_NAME:-không rõ}." >&2
fi

echo "==> Cài các gói hệ thống cần thiết"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends \
  nftables ca-certificates unattended-upgrades iproute2 util-linux >/dev/null

echo "==> Cài binary"
install -o root -g root -m 0755 "${here}/${bin}" /usr/local/bin/vpanel.new
mv -f /usr/local/bin/vpanel.new /usr/local/bin/vpanel

echo "==> Thiết lập"
exec /usr/local/bin/vpanel setup "$@"
