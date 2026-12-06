#!/usr/bin/env bash
# VPanel installer.
#
# One line, straight from GitHub (downloads the latest released binary):
#
#   curl -fsSL https://raw.githubusercontent.com/dinhtrongdatdev/BUILD-PANEL-VPS/main/deploy/install.sh | sudo bash
#
# With options, or a specific version:
#
#   curl -fsSL .../install.sh | sudo bash -s -- --port 23456
#   curl -fsSL .../install.sh | sudo VPANEL_VERSION=v0.1.1 bash
#
# Or from an unpacked release bundle (no download; the binary next to this
# script is used):
#
#   sudo bash install.sh [--port N] [--entrance S] [--user S] [--no-firewall] [--no-tune]
#
# This script only does what has to happen before the binary can run: check
# the machine, get the binary and verify its checksum, install a handful of
# packages. All real setup logic lives in `vpanel setup`, which it hands
# over to.
set -euo pipefail

REPO="dinhtrongdatdev/BUILD-PANEL-VPS"

# Everything lives in main() and main is called on the last line, so a script
# cut short in transit (curl | bash) runs nothing at all.
main() {
  if [[ ${EUID} -ne 0 ]]; then
    echo "Hãy chạy bằng root (thêm sudo)." >&2
    exit 1
  fi

  local bin
  case "$(uname -m)" in
    x86_64)        bin="vpanel-linux-amd64" ;;
    aarch64|arm64) bin="vpanel-linux-arm64" ;;
    *) echo "Kiến trúc CPU không được hỗ trợ: $(uname -m)" >&2; exit 1 ;;
  esac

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
  apt-get update -qq </dev/null
  apt-get install -y -qq --no-install-recommends \
    nftables ca-certificates curl unattended-upgrades iproute2 util-linux </dev/null >/dev/null

  # Where is the binary? Next to this script (release bundle), or to be
  # downloaded (run through a pipe, or the script alone was copied over).
  local src="" tmp="" here=""
  if [[ -n "${BASH_SOURCE[0]:-}" && -f "${BASH_SOURCE[0]}" ]]; then
    here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  fi
  if [[ -n "${here}" && -f "${here}/${bin}" ]]; then
    src="${here}"
    # A bundle ships its checksums; a copy cut short must not be installed.
    if [[ -f "${src}/SHA256SUMS" ]]; then
      verify "${src}" "${bin}"
    fi
  else
    local ver="${VPANEL_VERSION:-latest}" base
    if [[ "${ver}" == "latest" ]]; then
      base="https://github.com/${REPO}/releases/latest/download"
    elif [[ "${ver}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+([-.][A-Za-z0-9.]+)?$ ]]; then
      base="https://github.com/${REPO}/releases/download/${ver}"
    else
      echo "VPANEL_VERSION không hợp lệ: ${ver} (ví dụ đúng: v0.1.1)" >&2
      exit 1
    fi
    echo "==> Tải VPanel (${ver}) từ github.com/${REPO}"
    tmp="$(mktemp -d)"
    fetch "${base}/${bin}" "${tmp}/${bin}"
    fetch "${base}/SHA256SUMS" "${tmp}/SHA256SUMS"
    src="${tmp}"
    # Downloaded files are always checked.
    verify "${src}" "${bin}"
  fi

  echo "==> Cài binary"
  install -o root -g root -m 0755 "${src}/${bin}" /usr/local/bin/vpanel.new
  mv -f /usr/local/bin/vpanel.new /usr/local/bin/vpanel
  if [[ -n "${tmp}" ]]; then rm -rf "${tmp}"; fi

  echo "==> Thiết lập"
  exec /usr/local/bin/vpanel setup "$@"
}

# fetch URL DEST: HTTPS only, fail on HTTP errors, a few retries.
fetch() {
  if ! curl -fsSL --proto '=https' --tlsv1.2 --retry 3 --retry-delay 2 -o "$2" "$1" </dev/null; then
    echo "Không tải được $1" >&2
    echo "Kiểm tra kết nối mạng, hoặc xem đã có bản phát hành tại https://github.com/${REPO}/releases chưa." >&2
    exit 1
  fi
}

# verify DIR FILE: FILE in DIR must match its line in DIR/SHA256SUMS.
verify() {
  if ! (cd "$1" && grep " $2\$" SHA256SUMS | sha256sum --check --status); then
    echo "File $2 sai mã SHA-256 (tải hỏng hoặc bị thay đổi). Không cài." >&2
    exit 1
  fi
}

main "$@"
