#!/usr/bin/env bash
# Runs inside the test VPS: one authenticated call to the panel API, using
# the session left in /root/panel.jar by inside.sh.
#
#   papi.sh <port> <METHOD> <path> [json | @file]
#   papi.sh <port> elevate          re-enter 2FA (needed for sensitive calls)
#   papi.sh <port> stepup true      turn the 2FA re-check of sensitive actions on
set -euo pipefail

PORT="$1"; METHOD="$2"; PATHQ="${3:-}"; BODY="${4:-}"
B="https://127.0.0.1:${PORT}"
args=(-sk -m 120 -b /root/panel.jar -H 'X-Requested-With: vpanel')

if [[ "${METHOD}" == "elevate" ]]; then
  # A TOTP code is single-use: wait for a step that has not been used yet.
  sleep $(( 31 - $(date +%s) % 30 ))
  code="$(oathtool --totp -b "$(cat /root/totp.secret)")"
  exec curl "${args[@]}" -H 'Content-Type: application/json' -d "{\"code\":\"${code}\"}" "${B}/api/auth/elevate"
fi

if [[ "${METHOD}" == "stepup" ]]; then
  # papi.sh <port> stepup true|false: the 2FA re-check of sensitive actions.
  sleep $(( 31 - $(date +%s) % 30 ))
  code="$(oathtool --totp -b "$(cat /root/totp.secret)")"
  exec curl "${args[@]}" -H 'Content-Type: application/json' -d "{\"enabled\":${PATHQ},\"code\":\"${code}\"}" "${B}/api/auth/step-up"
fi

args+=(-X "${METHOD}")
if [[ "${BODY}" == @* ]]; then
  args+=(-H 'Content-Type: application/octet-stream' --data-binary "${BODY}")
elif [[ -n "${BODY}" ]]; then
  args+=(-H 'Content-Type: application/json' -d "${BODY}")
elif [[ "${METHOD}" != "GET" ]]; then
  args+=(-H 'Content-Type: application/json' -d '{}')
fi
exec curl "${args[@]}" "${B}${PATHQ}"
