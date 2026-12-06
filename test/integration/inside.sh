#!/usr/bin/env bash
# Runs inside the test VPS. Signs in to the panel over HTTPS the way a
# browser would (entrance -> password -> 2FA) and prints the dashboard JSON.
# Leaves the session cookies in /root/panel.jar for later API calls.
#
#   inside.sh <port> <entrance> <password>
set -euo pipefail

PORT="$1"; ENTRANCE="$2"; PASSWORD="$3"
B="https://127.0.0.1:${PORT}"
J="$(mktemp)"
H=(-H 'Content-Type: application/json' -H 'X-Requested-With: vpanel')

req()   { curl -sk -m 15 -b "$J" -c "$J" "$@"; }
field() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }
die()   { echo "inside.sh: $*" >&2; exit 1; }

[[ "$(req -o /dev/null -w '%{http_code}' "$B/")" == 404 ]]          || die "/ without the entrance is not 404"
[[ "$(req -o /dev/null -w '%{http_code}' "$B/$ENTRANCE")" == 303 ]] || die "the entrance did not redirect"

out="$(req "${H[@]}" -d "{\"username\":\"admin\",\"password\":\"$PASSWORD\"}" "$B/api/auth/login")"
case "$(echo "$out" | field stage)" in
  enroll)
    secret="$(req "${H[@]}" -d '{}' "$B/api/auth/enroll/start" | field secret)"
    [[ -n "$secret" ]] || die "no TOTP secret returned"
    echo "$secret" > /root/totp.secret
    out="$(req "${H[@]}" -d "{\"code\":\"$(oathtool --totp -b "$secret")\"}" "$B/api/auth/enroll/confirm")"
    ;;
  totp)
    secret="$(cat /root/totp.secret)"
    # A code is single-use: wait for the next 30 s step.
    sleep $(( 31 - $(date +%s) % 30 ))
    out="$(req "${H[@]}" -d "{\"code\":\"$(oathtool --totp -b "$secret")\"}" "$B/api/auth/totp")"
    ;;
  *) die "password step failed: $out" ;;
esac
[[ "$(echo "$out" | field stage)" == full ]] || die "2FA step failed: $out"
echo "$out" | grep -q ticket && die "session ticket leaked into a response body"

cp "$J" /root/panel.jar
req "$B/api/system/overview"
