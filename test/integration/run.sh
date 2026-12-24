#!/usr/bin/env bash
# End-to-end test of a real installation.
#
# Builds the Linux binary, boots a throwaway Ubuntu "VPS" with systemd, runs
# the real installer in it, then checks it from the inside (privileges,
# firewall, login) and from two other machines on the same network (an
# observer and an attacker), and finally reboots it.
#
#   bash test/integration/run.sh                 # Ubuntu 24.04
#   UBUNTU=26.04 bash test/integration/run.sh
#   KEEP=1 bash test/integration/run.sh          # leave the containers running
#
# Needs Docker. Run from Git Bash on Windows or any Linux shell.
set -uo pipefail
export MSYS_NO_PATHCONV=1

UBUNTU="${UBUNTU:-24.04}"
TAG="vpanel-it:${UBUNTU}"
VPS="vpanel-it-vps"
OBS="vpanel-it-observer"
ATT="vpanel-it-attacker"
NET="vpanel-it-net"
PORT=38443
ENTRANCE="itEntrance2026"
root="$(cd "$(dirname "$0")/../.." && (pwd -W 2>/dev/null || pwd))"
work="$root/dist/it"
FAILED=0

step()   { printf '\n== %s\n' "$*"; }
ok()     { printf '   ok    %s\n' "$*"; }
FAILS=""
bad()    { printf '   FAIL  %s\n' "$*"; FAILED=$((FAILED + 1)); FAILS="${FAILS}- $*%0A"; }
# annot: turn multi-line text into one GitHub annotation line (%0A = newline),
# keeping the end of it, and never the line that shows the admin password.
annot()  { grep -av 'khẩu:' | sed -e 's/%/%25/g' | tr -d '\r' | awk '{printf "%s%%0A", $0}' | tail -c 3500; }
# die "why" [details]: stop the run; on CI, say why in an annotation.
die() {
  printf '   FATAL %s\n' "$1"
  [[ -n "${2:-}" ]] && printf '%s\n' "$2" | sed 's/^/   | /'
  if [[ "${GITHUB_ACTIONS:-}" == "true" ]]; then
    echo "::error title=Integration on Ubuntu ${UBUNTU} - $1::$(printf '%s' "${2:-}" | annot)"
  fi
  exit 1
}
# check  "what" cmd...   passes when cmd succeeds
check()  { local d="$1"; shift; if "$@" >/dev/null 2>&1; then ok "$d"; else bad "$d"; fi; }
# refute "what" cmd...   passes when cmd fails
refute() { local d="$1"; shift; if "$@" >/dev/null 2>&1; then bad "$d"; else ok "$d"; fi; }
# expect "what" "needle" "haystack"
expect() { if grep -qF -- "$2" <<<"$3"; then ok "$1"; else bad "$1 (wanted: $2; got: $(printf '%s' "$3" | tr '\n\t' '  ' | cut -c1-160))"; fi; }
absent() { if grep -qF -- "$2" <<<"$3"; then bad "$1 (found: $2)"; else ok "$1"; fi; }

vps() { docker exec "$VPS" "$@"; }
vsh() { docker exec "$VPS" bash -c "$1"; }
obs() { docker exec "$OBS" bash -c "$1"; }
att() { docker exec "$ATT" bash -c "$1"; }
api() { vsh "curl -sk -m 15 -b /root/panel.jar 'https://127.0.0.1:${PORT}$1'"; }
ip_of() { docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$1"; }
mainpid() { vps systemctl show -p MainPID --value "$1" | tr -d '\r'; }
wait_boot() {
  local s
  for _ in $(seq 1 90); do
    s="$(vps systemctl is-system-running 2>/dev/null | tr -d '\r')"
    [[ "$s" == running || "$s" == degraded ]] && return 0
    sleep 1
  done
  return 1
}
wait_panel() {
  for _ in $(seq 1 40); do
    [[ "$(vsh "curl -sk -m 3 -o /dev/null -w '%{http_code}' https://127.0.0.1:${1:-$PORT}/" 2>/dev/null)" == 404 ]] && return 0
    sleep 1
  done
  return 1
}
cleanup() {
  [[ "${KEEP:-0}" == 1 ]] && { echo; echo "Containers kept: $VPS $OBS $ATT (network $NET)"; return; }
  docker rm -f "$VPS" "$OBS" "$ATT" >/dev/null 2>&1
  docker network rm "$NET" >/dev/null 2>&1
}
trap cleanup EXIT

# ---------------------------------------------------------------------------
step "Build the linux/amd64 binary"
mkdir -p "$work" && rm -f "$work"/*
( cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags "-s -w -X vpanel/internal/version.Version=0.0.1-it" -o "$work/vpanel-linux-amd64" ./cmd/vpanel ) \
  || die "build failed"
# The same code as a "newer release", for the panel's own update.
( cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags "-s -w -X vpanel/internal/version.Version=0.0.2-it" -o "$work/vpanel-next" ./cmd/vpanel ) \
  || die "build failed"
cp "$root/deploy/install.sh" "$root/test/integration/inside.sh" "$root/test/integration/papi.sh" "$work/"
# The Go application the test will deploy through the panel, in two versions.
for v in v1 v2; do
  ( cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
      go build -trimpath -ldflags "-s -w -X main.version=$v" -o "$work/testapp-$v" ./test/integration/testapp ) \
    || die "test application build failed"
done
# The application as an administrator would upload it: a .tar.gz with the
# program, a static folder and a data folder, to unpack with the file manager.
rm -rf "$work/bundle" && mkdir -p "$work/bundle/web" "$work/bundle/upload"
cp "$work/testapp-v1" "$work/bundle/server"
echo "static page of the bundle" > "$work/bundle/web/index.html"
echo "seed" > "$work/bundle/upload/seed.txt"
tar -czf "$work/testapp-bundle.tar.gz" -C "$work/bundle" . || die "bundle build failed"
( cd "$work" && sha256sum vpanel-linux-amd64 install.sh > SHA256SUMS )
# Pebble, Let's Encrypt's test CA, and its DNS server, for the certificates.
PEBBLE=https://github.com/letsencrypt/pebble
mkdir -p "$work/pebble"
for b in pebble pebble-challtestsrv; do
  curl -fsSL --retry 3 "$PEBBLE/releases/download/v2.10.3/$b-linux-amd64.tar.gz" \
    | tar -xz -C "$work/pebble" --strip-components=3 "$b-linux-amd64/linux/amd64/$b" || die "cannot download $b"
done
for f in pebble.minica.pem localhost/cert.pem localhost/key.pem; do
  curl -fsSL --retry 3 -o "$work/pebble/$(basename "$f")" "https://raw.githubusercontent.com/letsencrypt/pebble/v2.10.3/test/certs/$f" \
    || die "cannot download pebble's $f"
done
ok "binary: $(du -h "$work/vpanel-linux-amd64" | cut -f1)"

# ---------------------------------------------------------------------------
step "Boot a blank Ubuntu ${UBUNTU} with systemd"
out="$(docker build -q --build-arg "UBUNTU=${UBUNTU}" -t "$TAG" "$root/test/integration" 2>&1)" || die "image build failed" "$out"
docker rm -f "$VPS" "$OBS" "$ATT" >/dev/null 2>&1
docker network create "$NET" >/dev/null 2>&1
docker run -d --name "$VPS" --hostname vps-test --network "$NET" --privileged --cgroupns=host \
  -v /sys/fs/cgroup:/sys/fs/cgroup:rw --tmpfs /run --tmpfs /run/lock --tmpfs /tmp "$TAG" >/dev/null || die "cannot start the VPS container"
docker run -d --name "$OBS" --network "$NET" "$TAG" sleep infinity >/dev/null
docker run -d --name "$ATT" --network "$NET" "$TAG" sleep infinity >/dev/null
wait_boot || die "systemd did not come up" "$(docker logs "$VPS" 2>&1 | tail -30)"
IP="$(ip_of "$VPS")"; AIP="$(ip_of "$ATT")"
ok "VPS $IP, attacker $AIP, $(vsh '. /etc/os-release; echo $PRETTY_NAME'), systemd $(vsh "systemctl --version | head -1 | cut -d' ' -f2")"

# ---------------------------------------------------------------------------
step "Run the installer"
vps mkdir -p /root/vpanel
docker cp "$work/." "$VPS:/root/vpanel/" >/dev/null
log="$(vps bash /root/vpanel/install.sh --port "$PORT" --entrance "$ENTRANCE" 2>&1)"; rc=$?
sed 's/^/   | /' <<<"$log"
[[ $rc -eq 0 ]] && ok "installer exited 0" || die "installer exited $rc" "$log
--- journal:
$(vsh 'journalctl -u vpanel-core -u vpanel-web -u vpanel-firewall --no-pager -n 30 -o cat' 2>&1)"
PASS="$(grep -oE ':[[:space:]]+[A-Za-z0-9]{20}[[:space:]]*$' <<<"$log" | grep -oE '[A-Za-z0-9]{20}' | head -1)"
[[ -n "$PASS" ]] && ok "admin password shown once" || die "no admin password in the installer output" "$log"
expect "panel URL printed" ":${PORT}/${ENTRANCE}" "$log"
# Corrupt bundle is refused before anything is installed.
vsh 'cp -r /root/vpanel /root/bad && echo x >> /root/bad/vpanel-linux-amd64'
refute "a corrupted binary is refused" vps bash /root/bad/install.sh
# Running the installer again must be harmless and must not reset the password.
again="$(vps bash /root/vpanel/install.sh --port "$PORT" --entrance "$ENTRANCE" 2>&1)"
absent "re-running the installer keeps the existing password" "$PASS" "$again"
wait_panel || bad "panel did not come up after install"

# ---------------------------------------------------------------------------
step "Services and privilege separation"
check "vpanel-core is active"            vps systemctl is-active --quiet vpanel-core
check "vpanel-web is active"             vps systemctl is-active --quiet vpanel-web
check "vpanel-firewall is active"        vps systemctl is-active --quiet vpanel-firewall
check "all three are enabled at boot"    vps systemctl is-enabled --quiet vpanel-core vpanel-web vpanel-firewall
WPID="$(mainpid vpanel-web)"; CPID="$(mainpid vpanel-core)"
expect "web tier runs as vpanel-web"     "vpanel-web" "$(vps ps -o user= -p "$WPID")"
expect "core runs as root"               "root"       "$(vps ps -o user= -p "$CPID")"
st="$(vps cat "/proc/$WPID/status")"
expect "web tier has no effective capabilities" "CapEff:	0000000000000000" "$st"
expect "web tier has an empty bounding set"     "CapBnd:	0000000000000000" "$st"
expect "web tier cannot gain privileges"        "NoNewPrivs:	1" "$st"
expect "web tier runs under a seccomp filter"   "Seccomp:	2" "$st"
expect "socket is owned by the web user, 0600"  "vpanel-web 600" "$(vps stat -c '%U %a' /run/vpanel/core.sock)"
expect "database is root-only"                  "root 600"       "$(vps stat -c '%U %a' /var/lib/vpanel/panel.db)"
expect "config directory is root-only"          "root 700"       "$(vps stat -c '%U %a' /etc/vpanel)"
refute "web user cannot read the database"      vps sudo -u vpanel-web cat /var/lib/vpanel/panel.db
refute "web user cannot read the firewall file" vps sudo -u vpanel-web cat /etc/vpanel/nftables.nft
refute "other users cannot reach the core socket" vps sudo -u nobody curl -s --fail --unix-socket /run/vpanel/core.sock -X POST http://core/rpc/Web.Config
# Even the legitimate web uid gets nothing privileged without a session.
expect "core refuses the web uid without a session (read)" '"code":"unauthorized"' \
  "$(vps sudo -u vpanel-web curl -s --unix-socket /run/vpanel/core.sock -X POST http://core/rpc/System.Overview)"
expect "core refuses the web uid without a session (write)" '"code":"unauthorized"' \
  "$(vps sudo -u vpanel-web curl -s --unix-socket /run/vpanel/core.sock -X POST -d '{"ip":"1.2.3.4"}' http://core/rpc/Firewall.Unban)"
check "core listens on no TCP port" vsh "! ss -ltnpH | grep -q 'pid=${CPID},'"

# ---------------------------------------------------------------------------
step "Firewall"
rules="$(vps nft list ruleset)"
expect "default policy is drop"        "policy drop"                  "$rules"
expect "web ports are open"            "tcp dport { 80, 443 } accept" "$rules"
expect "SSH port is open"              "tcp dport 22 accept"          "$rules"
expect "panel port is open"            "tcp dport ${PORT} accept"     "$rules"
expect "SSH is rate limited"           "ssh_meter4"                   "$rules"
expect "panel-port ban set exists"     "set pban4"                    "$rules"
refute "nothing is pending confirmation" vps test -f /etc/vpanel/nftables.nft.pending
refute "the distro nftables.service is not enabled" vps systemctl is-enabled --quiet nftables
vsh 'nohup nc -lk 8081 >/dev/null 2>&1 &'
check  "SSH is reachable from another machine"     obs "nc -z -w 3 $IP 22"
check  "panel is reachable from another machine"   obs "nc -z -w 3 $IP $PORT"
refute "an unlisted port (8081) is filtered"       obs "nc -z -w 3 $IP 8081"
check  "that port does have a listener locally"    vsh "nc -z -w 2 127.0.0.1 8081"
expect "port 80 passes the firewall (refused: nothing listens yet)" "refused" "$(obs "timeout 4 bash -c '</dev/tcp/$IP/80' 2>&1")"

# ---------------------------------------------------------------------------
step "Sign in over HTTPS with 2FA"
ov="$(vps bash /root/vpanel/inside.sh "$PORT" "$ENTRANCE" "$PASS" 2>&1)"; rc=$?
[[ $rc -eq 0 ]] && ok "password + TOTP enrolment + dashboard" || bad "login flow failed: $ov"
expect "dashboard reports the real hostname"   '"hostname":"vps-test"' "$ov"
expect "dashboard reports running services"    '"state":"active"'      "$ov"
absent "dashboard shows no synthetic data"     'Synthetic'             "$ov"
refute "TLS 1.1 is refused"  vps curl -sk -m 5 --tls-max 1.1 -o /dev/null "https://127.0.0.1:${PORT}/"
check  "TLS 1.3 is accepted" vps curl -sk -m 5 --tlsv1.3 -o /dev/null "https://127.0.0.1:${PORT}/"
expect "audit chain verifies"            '"ok":true'         "$(api /api/audit/verify)"
expect "audit recorded the 2FA enrolment" 'auth.2fa_enable'  "$(api /api/audit)"
expect "tuning plan is served"           '"buffer_pool_mb"'  "$(api /api/system/tuning)"
expect "firewall status says active"     '"active":true'     "$(api /api/firewall/status)"
expect "history is being sampled"        '"step_sec":5'      "$(api /api/system/history)"
expect "a state change without the CSRF header is refused" 'bad_origin' \
  "$(vsh "curl -sk -b /root/panel.jar -H 'Content-Type: application/json' -d '{}' https://127.0.0.1:${PORT}/api/auth/logout")"
expect "the 2FA re-check is off on a new panel"   '"step_up":false' "$(api /api/auth/me)"
# The rest of the run checks sensitive actions behind the re-check: turn it on.
expect "it can be turned on with a 2FA code"   '"step_up":true' "$(vps bash /root/vpanel/papi.sh "$PORT" stepup true)"
expect "sensitive action needs 2FA again" 'elevation_required' \
  "$(vsh "curl -sk -b /root/panel.jar -H 'Content-Type: application/json' -H 'X-Requested-With: vpanel' -d '{\"ip\":\"1.2.3.4\"}' https://127.0.0.1:${PORT}/api/firewall/unban")"
# A session cookie stolen and replayed from another address is useless.
vsh 'cat /root/panel.jar' | docker exec -i "$OBS" bash -c 'cat > /tmp/stolen.jar'
expect "a stolen cookie replayed from another machine gets nothing" '404' \
  "$(obs "curl -sk -m 5 -b /tmp/stolen.jar -o /dev/null -w '%{http_code}' https://$IP:$PORT/api/system/overview")"

# ---------------------------------------------------------------------------
step "File manager and Go project (aaPanel style)"
papi() { vps bash /root/vpanel/papi.sh "$PORT" "$@"; }
app()  { vsh "curl -s -m 5 'http://127.0.0.1:8090$1'"; }
APP=vpanel-app-demo.service
D=/www/wwwroot/demo

# Put the files in place with the file manager: upload the bundle, unpack it.
expect "folder created"                            "\"path\":\"$D\"" "$(papi POST /api/files/mkdir "{\"path\":\"$D\"}")"
expect "bundle uploaded"                           '"name":"bundle.tar.gz"' \
  "$(papi PUT "/api/files/upload?dir=$D&name=bundle.tar.gz" @/root/vpanel/testapp-bundle.tar.gz)"
expect "bundle extracted"                          '"files":3' \
  "$(papi POST /api/files/extract "{\"path\":\"$D/bundle.tar.gz\",\"dest\":\"$D\"}")"
expect "files are listed"                          '"name":"server"' "$(papi GET "/api/files?path=$D")"
expect "the program kept its execute bit"          "rwx" "$(vps stat -c %A "$D/server")"
expect "nothing escapes /www/wwwroot"              '"code":"invalid"' "$(papi GET '/api/files/read?path=/etc/shadow')"
expect "not even with .."                          '"code":"invalid"' "$(papi GET '/api/files/read?path=/www/wwwroot/../../etc/shadow')"

# Point a project at the program.
expect "creating a project needs 2FA again" 'elevation_required' \
  "$(papi POST /api/projects "{\"name\":\"demo\",\"exec\":\"$D/server\",\"port\":8090}")"
expect "2FA re-check accepted" 'elevated_until' "$(papi elevate)"
expect "project created for the uploaded program"  '"user":"app-demo"' \
  "$(papi POST /api/projects "{\"name\":\"demo\",\"exec\":\"$D/server\",\"port\":8090,\"memory_max_mb\":64,\"env\":[{\"key\":\"GREETING\",\"value\":\"xin chao\"}]}")"
check  "a dedicated system user exists"            vps id app-demo
expect "that user cannot log in"                   "nologin" "$(vsh 'getent passwd app-demo')"
check  "the unit is enabled for boot"              vps systemctl is-enabled --quiet "$APP"
expect "the user owns its folder"                  "app-demo" "$(vps stat -c %U "$D" "$D/web/index.html" | sort -u)"
sleep 2
if vps systemctl is-active --quiet "$APP"; then
  ok "the service started by itself"
else
  why="$(vsh "systemctl show $APP -p Result,ExecMainStatus --value | tr '\n' ' '; ls -la $D 2>&1 | tr '\n' ';'; journalctl -u $APP -n 6 --no-pager -o cat 2>&1 | tr '\n' '|'" | cut -c1-900)"
  bad "the service started by itself: ${why}"
fi
APID="$(mainpid "$APP")"
expect "it runs as the project user, not root"     "app-demo" "$(vps ps -o user= -p "$APID")"
home="$(app /)"
expect "the app answers on its port"               "testapp v1" "$home"
absent "the app does not run as uid 0"             "uid=0 " "$home"
expect "its working directory is its folder"       "wd=$D" "$home"
expect "environment variables are passed"          "GREETING=xin chao" "$home"
expect "GOMEMLIMIT follows the memory limit"       "GOMEMLIMIT=48MiB" "$home"
expect "the panel reports it running and listening" '"listening":true' "$(papi GET /api/projects/demo)"
refute "the app port is not reachable from outside" obs "nc -z -w 3 $IP 8090"

# Sandbox, probed from inside the application.
expect "it can write in its folder"                "ok"     "$(app /write)"
expect "it can write to ./upload"                  "ok"     "$(app '/write-at?path=upload/photo.jpg')"
expect "it reads its static files"                 "ok"     "$(app '/read?path=web/index.html')"
expect "it cannot write outside its folder"        "denied" "$(app '/write-at?path=/www/wwwroot/evil')"
expect "it cannot write to /etc"                   "denied" "$(app '/write-at?path=/etc/vpanel-probe')"
expect "it cannot read the panel database"         "denied" "$(app '/read?path=/var/lib/vpanel/panel.db')"
expect "it cannot read its environment file"       "denied" "$(app '/read?path=/etc/vpanel/apps/demo.env')"
expect "it cannot read /etc/shadow"                "denied" "$(app '/read?path=/etc/shadow')"
st="$(vps cat "/proc/$APID/status")"
expect "no capabilities"                           "CapEff:	0000000000000000" "$st"
expect "no_new_privs is set"                       "NoNewPrivs:	1" "$st"
expect "seccomp filter is on"                      "Seccomp:	2" "$st"
expect "memory limit is applied"                   "MemoryMax=67108864" "$(vps systemctl show "$APP" -p MemoryMax)"

# Logs and automatic restart.
expect "application output is in the panel's log view" "testapp v1 listening" "$(papi GET '/api/projects/demo/logs?lines=50')"
vps kill -9 "$APID"; sleep 4
NPID="$(mainpid "$APP")"
[[ -n "$NPID" && "$NPID" != 0 && "$NPID" != "$APID" ]] && ok "killed with -9, restarted by itself" || bad "the app was not restarted after kill -9"
expect "the app answers again"                     "testapp v1" "$(app /)"
logs="$(papi GET '/api/projects/demo/logs?lines=100')"
expect "the kill shows up as a lifecycle event"    "status=9/KILL" "$logs"
expect "lifecycle events are marked as such"       '"system":true' "$logs"
expect "the restart is counted"                    '"restarts":1' "$(papi GET /api/projects/demo)"
app /crash >/dev/null 2>&1; sleep 4
expect "an exit(3) also leads to a restart"        "testapp v1" "$(app /)"

# Deploy a new version the aaPanel way: replace the file, restart.
expect "new program uploaded over the old one"     '"name":"server"' \
  "$(papi PUT "/api/files/upload?dir=$D&name=server&overwrite=1" @/root/vpanel/testapp-v2)"
expect "the replaced file still belongs to the app" "app-demo" "$(vps stat -c %U "$D/server")"
papi POST /api/projects/demo/action '{"action":"restart"}' >/dev/null; sleep 2
expect "the new version runs after a restart"      "testapp v2" "$(app /)"
check  "what the app wrote is untouched"           vps test -f "$D/upload/photo.jpg"
papi PUT "/api/files/upload?dir=$D/web&name=new.html" @/root/vpanel/install.sh >/dev/null
expect "new files take the folder's owner"         "app-demo" "$(vps stat -c %U "$D/web/new.html")"
vps chown root:root "$D/web/new.html"
expect "fix-permissions gives the folder back"     '"user":"app-demo"' "$(papi POST /api/projects/demo/fix-permissions)"
expect "and it did"                                "app-demo" "$(vps stat -c %U "$D/web/new.html")"

# Other accounts are kept out of the folder, and a .env that comes later is
# the app's alone even where the folder is open.
expect "the project's folder is closed to others"  "750" "$(vps stat -c %a "$D")"
vsh 'echo SECRET=1 > /root/vpanel/dotenv'
papi PUT "/api/files/upload?dir=$D&name=.env" @/root/vpanel/dotenv >/dev/null
expect "an uploaded .env is not world-readable"    "640 app-demo" "$(vps stat -c '%a %U' "$D/.env")"
expect "the app reads it"                          "ok" "$(app "/read?path=.env")"

# Recycle bin.
papi POST /api/files/delete "{\"paths\":[\"$D/web/new.html\"]}" >/dev/null
refute "deleted file is gone from the folder"      vps test -e "$D/web/new.html"
expect "and is in the recycle bin"                 '"name":"new.html"' "$(papi GET /api/files/trash)"

expect "stop accepted"                             '"state":"stopped"' "$(papi POST /api/projects/demo/action '{"action":"stop"}')"
refute "stopped means stopped (no auto-restart)"   vps systemctl is-active --quiet "$APP"
refute "and it stays stopped after a reboot"       vps systemctl is-enabled --quiet "$APP"
expect "the health page does not call it a failure" '"key":"app:demo","group":"services","where":"Project demo","title":"Đang tắt","level":"info"' "$(papi GET /api/health)"
papi POST /api/projects/demo/action '{"action":"start"}' >/dev/null; sleep 2
check  "started again"                             vps systemctl is-active --quiet "$APP"
check  "and starts at boot again"                  vps systemctl is-enabled --quiet "$APP"
expect "settings change is applied"                '"port":8090' \
  "$(papi POST /api/projects/demo "{\"exec\":\"$D/server\",\"port\":8090,\"memory_max_mb\":96,\"env\":[{\"key\":\"GREETING\",\"value\":\"hello\"}]}")"
sleep 2
expect "the app restarted with the new environment" "GREETING=hello" "$(app /)"
audit="$(api '/api/audit?q=.&limit=200')"
expect "project actions are in the audit log"      'project.create' "$audit"
expect "file actions are in the audit log"         'file.upload' "$audit"

# ---------------------------------------------------------------------------
step "Scheduled tasks (cron)"
papi() { vps bash /root/vpanel/papi.sh "$PORT" "$@"; }
# run_wait <task> <run>: wait for a run to end; echo its log reply.
run_wait() {
  local out=""
  for _ in $(seq 1 90); do
    out="$(papi GET "/api/tasks/$1/runs/$2")"
    grep -q '"state":"running"' <<<"$out" || break
    sleep 1
  done
  printf '%s' "$out"
}
task_id() { grep -oE '"id":[0-9]+' | head -1 | cut -d: -f2; }
run_id()  { grep -oE '"run":\{"id":[0-9]+' | grep -oE '[0-9]+$'; }

papi elevate >/dev/null
TK="$(papi POST /api/tasks '{"name":"ci cron","kind":"shell","enabled":true,"schedule":{"type":"minutes","every":1},"command":"echo cron-ok-$(id -u) > /tmp/task-ran; pwd; echo task=$VPANEL_TASK"}')"
expect "a shell task is created"                   '"describe":"Mỗi phút"' "$TK"
T1="$(task_id <<<"$TK")"
R="$(run_wait "$T1" "$(papi POST "/api/tasks/$T1/run" | run_id)")"
expect "a manual run succeeds"                     '"state":"ok"' "$R"
expect "it runs in /www/wwwroot"                   '/www/wwwroot' "$R"
expect "and knows which task it is"                "task=$T1" "$R"
expect "it ran as root"                            'cron-ok-0' "$(vsh 'cat /tmp/task-ran')"
TK="$(papi POST /api/tasks '{"name":"ci user","kind":"shell","run_as":"www-data","schedule":{"type":"daily"},"command":"echo who=$(id -un); cat /etc/shadow >/dev/null 2>&1 || echo no-shadow"}')"
T6="$(task_id <<<"$TK")"
R="$(run_wait "$T6" "$(papi POST "/api/tasks/$T6/run" | run_id)")"
expect "a task can run as another account"         '"state":"ok"' "$R"
expect "as that account"                           'who=www-data' "$R"
expect "without root's rights"                     'no-shadow' "$R"
expect "an account outside the list is refused"    '"code":"invalid"' "$(papi POST /api/tasks '{"name":"x","kind":"shell","run_as":"nobody","command":"true","schedule":{"type":"daily"}}')"

TK="$(papi POST /api/tasks '{"name":"ci fail","kind":"shell","enabled":true,"schedule":{"type":"daily"},"command":"echo boom; exit 3"}')"
T2="$(task_id <<<"$TK")"
R="$(run_wait "$T2" "$(papi POST "/api/tasks/$T2/run" | run_id)")"
expect "a failing command fails the run"           '"state":"failed"' "$R"
expect "with its exit code"                        'mã lỗi 3' "$R"
expect "and its output"                            'boom' "$R"
expect "the health page reports it"                '"where":"Tác vụ ci fail","title":"Tác vụ thất bại ở lần chạy gần nhất","level":"warn"' "$(papi GET /api/health)"

TK="$(papi POST /api/tasks '{"name":"ci slow","kind":"shell","schedule":{"type":"daily"},"command":"sleep 60","timeout_sec":10}')"
T3="$(task_id <<<"$TK")"
R="$(run_wait "$T3" "$(papi POST "/api/tasks/$T3/run" | run_id)")"
expect "a run past its time limit is stopped"      'Quá thời gian' "$R"

# A panel restart in the middle of a run does not cut it short.
TK="$(papi POST /api/tasks '{"name":"ci survive","kind":"shell","schedule":{"type":"daily"},"command":"sleep 12; echo survived"}')"
T4="$(task_id <<<"$TK")"
RID="$(papi POST "/api/tasks/$T4/run" | run_id)"
sleep 3
vsh 'systemctl restart vpanel-core'
sleep 3
R="$(run_wait "$T4" "$RID")"
expect "a run outlives a restart of the core"      '"state":"ok"' "$R"
expect "and its output is kept"                    'survived' "$R"

# The every-minute task also runs by itself.
sched=""
for _ in $(seq 1 100); do
  sched="$(papi GET "/api/tasks/$T1")"
  grep -q '"trigger":"schedule"' <<<"$sched" && break
  sleep 1
done
expect "the scheduler starts a due task"           '"trigger":"schedule"' "$sched"
expect "a URL outside http(s) is refused"          '"code":"invalid"' "$(papi POST /api/tasks '{"name":"x","kind":"url","url":"file:///etc/shadow","schedule":{"type":"daily"}}')"
expect "cleaning outside /www/wwwroot is refused"  '"code":"invalid"' "$(papi POST /api/tasks '{"name":"x","kind":"builtin","action":"clean_files","target":"/etc","days":1,"schedule":{"type":"daily"}}')"
for t in "$T1" "$T2" "$T3" "$T4" "$T6"; do papi POST "/api/tasks/$t/delete" >/dev/null; done
absent "tasks are gone after delete"               '"name":"ci ' "$(papi GET /api/tasks)"
expect "task changes are in the audit log"         'task.create' "$(api '/api/audit?q=task&limit=50')"

# Backups: the daily MariaDB backup is a task now; a folder backup is made,
# kept on the VPS and restored somewhere else.
expect "the daily MariaDB backup became a task"    '"name":"Sao lưu MariaDB hằng ngày"' "$(papi GET /api/tasks)"
TK="$(papi POST /api/tasks '{"name":"ci files","kind":"backup_files","schedule":{"type":"daily"},"sources":["/www/wwwroot/demo"],"exclude":["*.html"],"keep":2}')"
expect "a folder backup task is created"           '"keep_local":true' "$TK"
T5="$(task_id <<<"$TK")"
R="$(run_wait "$T5" "$(papi POST "/api/tasks/$T5/run" | run_id)")"
expect "the folder backup runs"                    '"state":"ok"' "$R"
expect "and says what it packed"                   'Đã nén' "$R"
BL="$(papi GET /api/backups)"
BID="$(grep -oE '"id":[0-9]+,"task_id":'"$T5" <<<"$BL" | head -1 | grep -oE '^"id":[0-9]+' | cut -d: -f2)"
expect "the backup is listed"                      '"kind":"files"' "$BL"
check  "it is root-only on disk"                   vsh "test \"\$(stat -c %a /var/lib/vpanel/backups/files/files_t${T5}_*.tar.gz)\" = 600"
papi elevate >/dev/null
RJ="$(papi POST "/api/backups/$BID/restore" '{"dest":"/www/wwwroot/restored"}' | grep -oE '"id":"[0-9a-f]+"' | head -1 | cut -d'"' -f4)"
for _ in $(seq 1 60); do
  grep -q '"state":"running"' <<<"$(papi GET "/api/jobs/$RJ")" || break
  sleep 1
done
expect "the restore job succeeds"                  '"state":"done"' "$(papi GET "/api/jobs/$RJ")"
check  "the restored program is identical"         vsh 'cmp /www/wwwroot/demo/server /www/wwwroot/restored/demo/server'
refute "excluded files are not in the backup"      vsh 'ls /www/wwwroot/restored/demo/web/*.html'
expect "a restore outside /www/wwwroot is refused" '"code":"invalid"' "$(papi POST "/api/backups/$BID/restore" '{"dest":"/etc"}')"
expect "the backup can be deleted"                 '{}' "$(papi POST "/api/backups/$BID/delete")"
refute "and its file is gone"                      vsh "ls /var/lib/vpanel/backups/files/files_t${T5}_*.tar.gz"
papi POST "/api/tasks/$T5/delete" >/dev/null
vsh 'rm -rf /www/wwwroot/restored'

# ---------------------------------------------------------------------------
step "MariaDB and Redis"
papi() { vps bash /root/vpanel/papi.sh "$PORT" "$@"; }
# job_wait <id>: wait for a background job; echo its final state.
job_wait() {
  local id="$1" st=""
  for _ in $(seq 1 450); do
    st="$(papi GET "/api/jobs/$id" | grep -oE '"state":"[a-z]+"' | head -1 | cut -d'"' -f4)"
    [[ "$st" != "running" && -n "$st" ]] && break
    sleep 2
  done
  if [[ "$st" != "done" ]]; then
    printf '%s\n' "$(papi GET "/api/jobs/$id" | tr ',' '\n' | tail -25)" | sed 's/^/   | /' >&2
  fi
  echo "$st"
}
job_id() { grep -oE '"id":"[0-9a-f]+"' | head -1 | cut -d'"' -f4; }
# sql <user> <password> <database> <statement>: run as an application user over TCP.
sql() { vsh "MYSQL_PWD='$2' mariadb -h 127.0.0.1 -u '$1' -N -B $3 -e \"$4\"" 2>&1; }

# 24.04 installs an older LTS series and upgrades it later; 26.04 the newest.
MDB_FIRST=12.3
[[ "$UBUNTU" == "24.04" ]] && MDB_FIRST=11.8
expect "the panel offers the available series"     '"versions":["12.3","11.8"' "$(papi GET /api/services)"
papi elevate >/dev/null
J="$(papi POST /api/services/mariadb/install "{\"version\":\"$MDB_FIRST\"}" | job_id)"
[[ -n "$J" ]] && ok "MariaDB $MDB_FIRST install started" || bad "MariaDB install did not start"
expect "MariaDB installed by the panel"            "done" "$(job_wait "$J")"
check  "mariadb.service is running"                vps systemctl is-active --quiet mariadb
check  "and enabled at boot"                       vps systemctl is-enabled --quiet mariadb
expect "it is the chosen series"                   "$MDB_FIRST." "$(vps mariadb --version)"
expect "patch updates come automatically"          "site=mirror.mariadb.org" "$(vps cat /etc/apt/apt.conf.d/52vpanel-mariadb)"
expect "the key was checked and bound to the repo" "Signed-By: /etc/apt/keyrings/mariadb.gpg" "$(vps cat /etc/apt/sources.list.d/mariadb.sources)"
expect "it listens on loopback only"               "127.0.0.1:3306" "$(vsh 'ss -ltnH sport = :3306')"
absent "not on every address"                      "0.0.0.0:3306" "$(vsh 'ss -ltnH sport = :3306')"
refute "port 3306 is not reachable from outside"   obs "nc -z -w 3 $IP 3306"
expect "no anonymous accounts"                     "0" "$(vps mariadb -N -e "SELECT COUNT(*) FROM mysql.user WHERE User=''")"
expect "no remote root"                            "0" "$(vps mariadb -N -e "SELECT COUNT(*) FROM mysql.user WHERE User='root' AND Host NOT IN ('localhost')")"
expect "no test database"                          "0" "$(vps mariadb -N -e "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name='test'")"
expect "LOAD DATA LOCAL is off"                    "OFF" "$(vps mariadb -N -e "SHOW GLOBAL VARIABLES LIKE 'local_infile'")"
expect "the panel's settings are in effect"        "/var/lib/mysql-files/" "$(vps mariadb -N -e 'SELECT @@secure_file_priv')"
expect "the tuned buffer pool is in effect"        "$(vsh "awk '/innodb_buffer_pool_size/{print \$3}' /etc/mysql/mariadb.conf.d/99-vpanel.cnf | tr -d M")"   "$(vps mariadb -N -e 'SELECT @@innodb_buffer_pool_size DIV 1048576')"
vsh 'my_print_defaults --mysqld 2>&1 | grep -iE "infile|buffer_pool|bind" | tr "\n" " "; echo; ls /etc/mysql/mariadb.conf.d/; grep -rn includedir /etc/mysql/' | sed 's/^/   | /'
expect "buffer pool follows the VPS"               "innodb_buffer_pool_size" "$(vps cat /etc/mysql/mariadb.conf.d/99-vpanel.cnf)"
expect "the panel sees it"                         '"installed":true' "$(papi GET /api/mariadb)"

# A database for an application.
cr="$(papi POST /api/mariadb/databases '{"database":"shop","user":"shop"}')"
expect "database and user created"                 '"user":"shop"' "$cr"
DBPW="$(grep -oE '"password":"[^"]+"' <<<"$cr" | cut -d'"' -f4)"
[[ ${#DBPW} -ge 20 ]] && ok "a strong password was generated" || bad "no generated password ($cr)"
expect "the app user can work in its database over TCP" "42" \
  "$(sql shop "$DBPW" shop 'CREATE TABLE t (id INT); INSERT INTO t VALUES (42); SELECT id FROM t')"
expect "but cannot read other databases"           "denied" "$(sql shop "$DBPW" mysql 'SELECT User FROM user')"
expect "a wrong password is refused"               "denied" "$(sql shop wrongpassword123 shop 'SELECT 1')"
expect "the database is listed with its user"      '"users":["shop"]' "$(papi GET /api/mariadb)"
TK="$(papi POST /api/tasks '{"name":"ci db","kind":"backup_mariadb","schedule":{"type":"daily"},"databases":["shop"],"keep":1}')"
TD="$(grep -oE '"id":[0-9]+' <<<"$TK" | head -1 | cut -d: -f2)"
RD="$(papi POST "/api/tasks/$TD/run" | grep -oE '"run":\{"id":[0-9]+' | grep -oE '[0-9]+$')"
for _ in $(seq 1 60); do
  R="$(papi GET "/api/tasks/$TD/runs/$RD")"
  grep -q '"state":"running"' <<<"$R" || break
  sleep 1
done
expect "a MariaDB backup task dumps the database"  '"state":"ok"' "$R"
expect "the dump is on the database page too"      "_t${TD}.sql.gz" "$(papi GET /api/mariadb/backups)"
papi POST "/api/tasks/$TD/delete" >/dev/null

# Backup, restore, import.
J="$(papi POST /api/mariadb/backups '{"database":"shop"}' | job_id)"
expect "backup finished"                           "done" "$(job_wait "$J")"
BK="$(papi GET /api/mariadb/backups | grep -oE '"id":"shop_[0-9-]+\.sql\.gz"' | head -1 | cut -d'"' -f4)"
[[ -n "$BK" ]] && ok "backup listed: $BK" || bad "backup not listed"
expect "backups are root-only"                     "root 700" "$(vps stat -c '%U %a' /var/lib/vpanel/backups/mariadb)"
sql shop "$DBPW" shop 'DROP TABLE t' >/dev/null
papi elevate >/dev/null
J="$(papi POST /api/mariadb/backups/restore "{\"id\":\"$BK\",\"database\":\"shop\"}" | job_id)"
expect "restore finished"                          "done" "$(job_wait "$J")"
expect "the dropped table is back"                 "42" "$(sql shop "$DBPW" shop 'SELECT id FROM t')"
vsh "printf 'CREATE TABLE seeded (x INT);\nINSERT INTO seeded VALUES (7);\n' | gzip > /root/vpanel/seed.sql.gz"
J="$(papi PUT '/api/mariadb/import?database=shop' @/root/vpanel/seed.sql.gz | job_id)"
expect "import of a .sql.gz finished"              "done" "$(job_wait "$J")"
expect "the imported data is there"                "7" "$(sql shop "$DBPW" shop 'SELECT x FROM seeded')"
NEWPW="$(papi POST /api/mariadb/users/password '{"user":"shop"}' | grep -oE '"password":"[^"]+"' | cut -d'"' -f4)"
expect "the old password stops working"            "denied" "$(sql shop "$DBPW" shop 'SELECT 1')"
expect "the new one works"                         "1" "$(sql shop "$NEWPW" shop 'SELECT 1')"
if [[ "$MDB_FIRST" != "12.3" ]]; then
  papi elevate >/dev/null
  J="$(papi POST /api/services/mariadb/upgrade '{"version":"12.3"}' | job_id)"
  expect "upgrade from $MDB_FIRST to 12.3 finished"  "done" "$(job_wait "$J")"
  expect "it is now 12.3"                            "12.3." "$(vps mariadb --version)"
  expect "the data survived the upgrade"             "7" "$(sql shop "$NEWPW" shop 'SELECT x FROM seeded')"
  expect "a backup was taken before upgrading"       "shop_" "$(vps ls /var/lib/vpanel/backups/mariadb)"
  expect "no downgrade offered"                      '"upgrades":[]' "$(papi GET /api/services)"
fi
expect "SQL in a name is refused"                  '"code":"invalid"' "$(papi POST /api/mariadb/databases '{"database":"x`; DROP DATABASE mysql; --"}')"

# Slow queries: found in the log, with the index that helps. A client may
# lower the limit for itself.
slow() { sql shop "$NEWPW" shop "SET long_query_time = 0; SELECT COUNT(*) FROM orders WHERE email = '$1' AND state > 1"; }
sql shop "$NEWPW" shop "CREATE TABLE orders (id INT PRIMARY KEY AUTO_INCREMENT, email VARCHAR(100), state INT); INSERT INTO orders (email, state) SELECT CONCAT('u', seq, '@x.vn'), seq % 7 FROM seq_1_to_6000; ANALYZE TABLE orders" >/dev/null
for i in 1 2 3; do slow "u$i@x.vn" >/dev/null; done
sleep 1
papi elevate >/dev/null
Q="$(papi GET '/api/mariadb/slow?hours=1')"
expect "slow queries are put together"             '"text":"SELECT COUNT(*) FROM orders WHERE email = ? AND state \u003e ?","count":3' "$Q"
absent "without the values in them"                "u2@x.vn" "$Q"
expect "with the index that would help"            '"table":"orders","table_rows":' "$Q"
expect "and its columns"                           '"columns":["email","state"]' "$Q"
expect "an index of a made-up column is refused"   '"state":"failed"' "$(J="$(papi POST /api/mariadb/index '{"database":"shop","table":"orders","columns":["email`"]}' | job_id)"; job_wait "$J" >/dev/null; papi GET "/api/jobs/$J")"
J="$(papi POST /api/mariadb/index '{"database":"shop","table":"orders","columns":["email","state"]}' | job_id)"
expect "the panel makes the index"                 "done" "$(job_wait "$J")"
expect "the database has it"                       "vp_email_state" "$(sql shop "$NEWPW" shop 'SHOW INDEX FROM orders')"
expect "and uses it"                               "vp_email_state" "$(sql shop "$NEWPW" shop "EXPLAIN SELECT * FROM orders WHERE email = 'u5@x.vn' AND state > 1")"
absent "it is not suggested again"                 '"columns":["email","state"]' "$(papi GET '/api/mariadb/slow?hours=1')"

# Redis.
J="$(papi POST /api/services/redis/install | job_id)"
expect "Redis installed by the panel"              "done" "$(job_wait "$J")"
RS="$(papi GET /api/redis)"
expect "Redis is running"                          '"running":true' "$RS"
expect "it is the official build"                  "redis.io" "$(vsh 'apt-cache policy redis-server | grep -m1 -A1 "\*\*\*"')"
expect "patch updates come automatically"          "site=packages.redis.io" "$(vps cat /etc/apt/apt.conf.d/52vpanel-redis)"
# Redis revoked its key in 2026-12: a server that still trusts another key
# than the current one gets it replaced when the panel starts.
rkey() { vsh 'gpg --show-keys --with-colons /etc/apt/keyrings/redis.gpg 2>/dev/null | grep -m1 ^fpr'; }
vsh 'cp /etc/apt/keyrings/mariadb.gpg /etc/apt/keyrings/redis.gpg && systemctl restart vpanel-core'
for _ in $(seq 1 30); do [[ "$(rkey)" == *7D18B3118601AE8E7164060C1DAFBC586C45B649* ]] && break; sleep 1; done
expect "a revoked repository key is replaced"      "7D18B3118601AE8E7164060C1DAFBC586C45B649" "$(rkey)"
for _ in $(seq 1 30); do [[ "$(papi GET /api/redis)" == *'"running":true'* ]] && break; sleep 1; done
RPW="$(grep -oE '"password":"[^"]+"' <<<"$RS" | cut -d'"' -f4)"
CLI="$(vsh 'command -v redis-cli || command -v valkey-cli')"
expect "it listens on loopback only"               "127.0.0.1:6379" "$(vsh 'ss -ltnH sport = :6379')"
refute "port 6379 is not reachable from outside"   obs "nc -z -w 3 $IP 6379"
expect "a client without the password is refused"  "NOAUTH" "$(vsh "$CLI -h 127.0.0.1 PING 2>&1")"
expect "with the password it answers"              "PONG" "$(vsh "REDISCLI_AUTH='$RPW' $CLI -h 127.0.0.1 PING 2>&1")"
papi elevate >/dev/null
expect "memory limit changed from the panel"       '"maxmemory_mb":128' \
  "$(papi POST /api/redis/settings '{"password_enabled":true,"maxmemory_mb":128,"policy":"allkeys-lru"}')"
expect "and applied"                               "134217728" "$(vsh "REDISCLI_AUTH='$RPW' $CLI -h 127.0.0.1 CONFIG GET maxmemory 2>&1")"
expect "the settings file is not world-readable"   "640" "$(vsh 'stat -c %a /etc/redis/vpanel.conf /etc/valkey/vpanel.conf 2>/dev/null | head -1')"

# Managing the apps: logs, configuration, start at boot, uninstall.
expect "MariaDB's journal can be read"             '"entries":[{' "$(papi GET '/api/services/mariadb/logs?lines=20')"
expect "and its slow query log"                    '"cursor":' "$(papi GET '/api/services/mariadb/logs?source=slow')"
expect "Redis's own log file too"                  '"entries":[{' "$(papi GET '/api/services/redis/logs?source=file')"
expect "a made-up log source is refused"           '"code":"invalid"' "$(papi GET '/api/services/mariadb/logs?source=passwd')"
expect "a forged log cursor is refused"            '"code":"invalid"' "$(papi GET '/api/services/redis/logs?source=file&after=..%2Fetc')"
expect "the configuration form lists the settings" '"key":"max_connections"' "$(papi GET /api/services/mariadb/config)"
papi elevate >/dev/null
expect "a setting changed from the form"           '"value":"77"' \
  "$(papi POST /api/services/mariadb/config '{"values":{"max_connections":"77"},"custom":"[mysqld]\nmax_user_connections = 33\n"}')"
expect "is in effect"                              "77" "$(vps mariadb -N -e 'SELECT @@max_connections')"
expect "the extra settings too"                    "33" "$(vps mariadb -N -e 'SELECT @@max_user_connections')"
expect "the security settings still win"           "OFF" "$(vps mariadb -N -e "SHOW GLOBAL VARIABLES LIKE 'local_infile'")"
expect "an !include is refused"                    '"code":"invalid"' "$(papi POST /api/services/mariadb/config '{"values":{},"custom":"!includedir /tmp\n"}')"
expect "a value out of range is refused"           '"code":"invalid"' "$(papi POST /api/services/mariadb/config '{"values":{"max_connections":"999999"}}')"
bad_cfg="$(papi POST /api/services/mariadb/config '{"values":{"max_connections":"77"},"custom":"[mysqld]\nno_such_option_xyz = 1\n"}')"
absent "a setting MariaDB rejects is not accepted" '"key":"max_connections"' "$bad_cfg"
check  "MariaDB is running on the old settings"    vps systemctl is-active --quiet mariadb
expect "which are back in place"                   "33" "$(vps mariadb -N -e 'SELECT @@max_user_connections')"
expect "back to automatic values"                  '"value":""' "$(papi POST /api/services/mariadb/config '{"values":{},"custom":""}')"
expect "Redis persistence switched on from the form" "yes" \
  "$(papi POST /api/services/redis/config '{"values":{"appendonly":"on"},"custom":""}' >/dev/null; vsh "REDISCLI_AUTH='$RPW' $CLI -h 127.0.0.1 CONFIG GET appendonly 2>&1")"
expect "a Redis directive that could take over is refused" '"code":"invalid"' \
  "$(papi POST /api/services/redis/config '{"values":{},"custom":"loadmodule /tmp/evil.so\n"}')"
RUNIT="$(vsh 'systemctl list-unit-files redis-server.service valkey-server.service --no-legend | head -1 | cut -d" " -f1')"
# Hardening of the two services.
expect "MariaDB's unit is hardened"                "NoNewPrivileges=yes" "$(vps systemctl show mariadb -p NoNewPrivileges)"
expect "and the kernel kills projects before it"   "OOMScoreAdjust=-300" "$(vps systemctl show mariadb -p OOMScoreAdjust)"
expect "loopback is never locked out of MariaDB"   "1000000" "$(vps mariadb -N -e 'SELECT @@max_connect_errors')"
expect "Redis's unit is hardened"                  "OOMScoreAdjust=-200" "$(vps systemctl show "$RUNIT" -p OOMScoreAdjust)"
expect "Redis refuses to move its files (CONFIG SET dir)" "protected config" \
  "$(vsh "REDISCLI_AUTH='$RPW' $CLI -h 127.0.0.1 CONFIG SET dir /root 2>&1")"
expect "and refuses DEBUG"                         "DEBUG command not allowed" "$(vsh "REDISCLI_AUTH='$RPW' $CLI -h 127.0.0.1 DEBUG SLEEP 0 2>&1")"
papi POST /api/services/redis/action '{"action":"disable"}' >/dev/null
refute "Redis no longer starts at boot"            vps systemctl is-enabled --quiet "$RUNIT"
expect "the panel shows it"                        '"enabled":false' "$(papi GET /api/services | grep -o '"name":"redis".*')"
papi POST /api/services/redis/action '{"action":"enable"}' >/dev/null
check  "and starts at boot again"                  vps systemctl is-enabled --quiet "$RUNIT"
J="$(papi POST /api/services/redis/uninstall '{"keep_data":false}' | job_id)"
expect "Redis uninstalled"                         "done" "$(job_wait "$J")"
refute "its package is gone"                       vsh 'dpkg-query -W -f="\${Status}" redis-server 2>/dev/null | grep -q " installed"'
refute "its data is gone"                          vps test -d /var/lib/redis
refute "nothing listens on 6379"                   vsh 'ss -ltnH sport = :6379 | grep -q .'
J="$(papi POST /api/services/redis/install | job_id)"
expect "and installed again"                       "done" "$(job_wait "$J")"
expect "with a new password"                       '"password_enabled":true' "$(papi GET /api/redis)"
audit="$(api '/api/audit?q=.&limit=200')"
expect "configuration changes are audited"         'mariadb.config' "$audit"
expect "uninstalls are audited"                    'service.uninstall' "$audit"
expect "database actions are in the audit log"     'mariadb.create' "$audit"
expect "service installs are in the audit log"     'service.install' "$audit"

# ---------------------------------------------------------------------------
step "Websites and SSL"
papi elevate >/dev/null
J="$(papi POST /api/services/nginx/install | job_id)"
expect "nginx installed by the panel"              "done" "$(job_wait "$J")"
check  "nginx is running"                          vps systemctl is-active --quiet nginx
check  "the panel's configuration passes nginx -t" vps nginx -t -q
expect "an unknown name gets nothing on port 80"   "000" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: unknown.example' http://127.0.0.1/")"
refute "and no TLS handshake on 443"               vsh "curl -sk -m 5 -o /dev/null --resolve unknown.example:443:127.0.0.1 https://unknown.example/"
check  "port 80 is reachable from outside"         obs "nc -z -w 3 $IP 80"
S="$(papi POST /api/sites '{"domains":["site.vpanel.test","www.site.vpanel.test"],"kind":"static"}')"
expect "a static website is created"               '"name":"site-vpanel-test"' "$S"
expect "it serves its placeholder page"            "site.vpanel.test" "$(vsh "curl -s -m 5 -H 'Host: site.vpanel.test' http://127.0.0.1/")"
vsh 'echo hello-from-vpanel > /www/wwwroot/site.vpanel.test/index.html; echo SECRET=1 > /www/wwwroot/site.vpanel.test/.env'
expect "and what is put in its folder"             "hello-from-vpanel" "$(vsh "curl -s -m 5 -H 'Host: www.site.vpanel.test' http://127.0.0.1/")"
# Traffic: the website logs in the panel's format, and its requests are
# counted. A visitor's own Cloudflare header is ignored: only Cloudflare's
# addresses may name the visitor.
check  "websites log in the panel's format"        vsh 'grep -q "access.log vpanel;" /etc/nginx/vpanel/site-vpanel-test.conf && grep -q "real_ip_header CF-Connecting-IP" /etc/nginx/conf.d/vpanel-traffic.conf'
vsh "for i in \$(seq 1 30); do curl -s -o /dev/null -H 'Host: site.vpanel.test' -H 'CF-Connecting-IP: 6.6.6.6' http://127.0.0.1/nope; done"
for _ in $(seq 1 40); do [[ "$(papi GET '/api/traffic/site?name=site-vpanel-test&window=5')" == *'"value":"127.0.0.1","n":3'* ]] && break; sleep 2; done
T="$(papi GET '/api/traffic/site?name=site-vpanel-test&window=5')"
expect "its requests are counted"                  '"value":"127.0.0.1","n":3' "$T"
expect "with what they asked for"                  '"value":"/nope"' "$T"
absent "a forged Cloudflare header is not believed" "6.6.6.6" "$T"
expect "and listed beside the other websites"      '"name":"site-vpanel-test"' "$(papi GET '/api/traffic?window=5')"
# Rate limit: another machine that floods the website gets 429, then is
# banned on every port; the panel's own address never is.
papi elevate >/dev/null
expect "a rate limit is set on the website"       '"done":1' "$(papi POST /api/sites/rate-limit '{"names":["site-vpanel-test"],"rate":2,"burst":5,"ban_after":20,"ban_hours":1}')"
check  "nginx has it"                              vsh 'grep -q "limit_req zone=vpanel_rl_site_vpanel_test burst=5 nodelay;" /etc/nginx/vpanel/site-vpanel-test.conf'
expect "the rule shows on the website"             '"rate_limit":{"rate":2,"burst":5,"ban_after":20,"ban_hours":1}' "$(papi GET /api/sites/site-vpanel-test)"
F="$(att "for i in \$(seq 1 60); do curl -s -o /dev/null -w '%{http_code} ' -m 2 -H 'Host: site.vpanel.test' http://$IP/; done")"
expect "a flood is refused with 429"               "429" "$F"
for _ in $(seq 1 30); do vps nft list set inet vpanel_ban ban4 | grep -q "$AIP" && break; sleep 2; done
expect "and the flooding machine is banned"        "$AIP" "$(vps nft list set inet vpanel_ban ban4)"
refute "it can no longer reach the website"        att "curl -s -o /dev/null -m 3 -H 'Host: site.vpanel.test' http://$IP/"
expect "the ban says why"                          "giới hạn tốc độ" "$(papi GET /api/firewall/status)"
vsh "for i in \$(seq 1 40); do curl -s -o /dev/null -H 'Host: site.vpanel.test' http://127.0.0.1/; done"
refute "the server's own requests are never banned" vsh 'nft list set inet vpanel_ban ban4 | grep -q 127.0.0.1'
vps vpanel unban "$AIP" >/dev/null
check  "after 'vpanel unban' it reaches the website" att "curl -s -o /dev/null -m 3 -H 'Host: site.vpanel.test' http://$IP/"
expect "the limit is switched off"                 '"done":1' "$(papi POST /api/sites/rate-limit '{"names":["site-vpanel-test"],"rate":0}')"
refute "and gone from nginx"                       vsh 'grep -q limit_req /etc/nginx/vpanel/site-vpanel-test.conf'
vsh 'echo probe-ok > /var/lib/vpanel-acme/.well-known/acme-challenge/probe-123'
expect "ACME challenge files reach the CA"         "probe-ok" "$(vsh "curl -s -m 5 -H 'Host: site.vpanel.test' http://127.0.0.1/.well-known/acme-challenge/probe-123")"
# Visitors from Cloudflare only. The domain leads to one of its addresses in
# /etc/hosts; the other machine connects to the VPS directly.
direct() { att "curl -s -o /dev/null -w '%{http_code}' -m 5 -H 'Host: site.vpanel.test' http://$IP$1"; }
expect "Cloudflare-only is refused while DNS leads elsewhere" '"done":0' "$(papi POST /api/sites/cloudflare '{"names":["site-vpanel-test"],"on":true}')"
vsh 'echo "104.16.1.1 site.vpanel.test www.site.vpanel.test" >> /etc/hosts'
sleep 6   # Go reads /etc/hosts again after five seconds
expect "it is switched on once DNS leads to Cloudflare" '"done":1' "$(papi POST /api/sites/cloudflare '{"names":["site-vpanel-test"],"on":true}')"
expect "a direct connection gets no answer"        "000" "$(direct /)"
expect "nor with a forged Cloudflare header"       "000" "$(att "curl -s -o /dev/null -w '%{http_code}' -m 5 -H 'Host: site.vpanel.test' -H 'CF-Connecting-IP: 104.16.1.1' http://$IP/")"
expect "nor by a path that looks like the CA's"    "000" "$(att "curl -s --path-as-is -o /dev/null -w '%{http_code}' -m 5 -H 'Host: site.vpanel.test' http://$IP/.well-known/acme-challenge/../../")"
expect "Let's Encrypt still gets in"               "200" "$(direct /.well-known/acme-challenge/probe-123)"
expect "and this server itself"                    "200" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: site.vpanel.test' http://127.0.0.1/")"
expect "the website shows it"                      '"cloudflare_only":true' "$(papi GET /api/sites/site-vpanel-test)"
expect "it is switched off"                        '"done":1' "$(papi POST /api/sites/cloudflare '{"names":["site-vpanel-test"],"on":false}')"
expect "and direct visitors are back"              "200" "$(direct /)"
vsh 'grep -v "104.16.1.1 site.vpanel.test" /etc/hosts > /tmp/hosts; cat /tmp/hosts > /etc/hosts'
# Visitors behind Cloudflare: one of its addresses, on this machine for a
# while, passes on who they are. One of them floods the website.
vps ip addr add 104.16.1.1/32 dev lo
cfv() { vsh "curl -s -o /dev/null -w '%{http_code}\n' -m 40 --interface 104.16.1.1 -H 'Host: site.vpanel.test' -H 'CF-Connecting-IP: $1' 'http://127.0.0.1$2' | sort | uniq -c"; }
cf_until() { for _ in $(seq 1 20); do [[ "$(cfv "$1" /)" == *"$2"* ]] && break; sleep 1; done; cfv "$1" /; }
expect "a visitor through Cloudflare gets in"      "200" "$(cfv 203.0.113.50 /)"
expect "it asks for one missing page all the time" "404" "$(cfv 203.0.113.50 '/wp-login.php?[1-1500]')"
for _ in $(seq 1 25); do T="$(papi GET /api/traffic/suspects)"; [[ "$T" == *203.0.113.50* ]] && break; sleep 2; done
expect "the panel suspects it"                     '"ip":"203.0.113.50","proxied":true' "$T"
expect "for more than its requests"                '"level":2' "$T"
expect "and says why"                              'dồn vào /wp-login.php' "$T"
absent "nobody else"                               '203.0.113.51' "$T"
papi elevate >/dev/null
expect "it is banned"                              '"done":1' "$(papi POST /api/firewall/ban-many '{"ips":["203.0.113.50"],"hours":1,"reason":"test"}')"
expect "nginx refuses it behind Cloudflare"        "403" "$(cf_until 203.0.113.50 403)"
expect "other visitors get in"                     "200" "$(cfv 203.0.113.51 /)"
expect "the panel says how many are refused"       '"blocked":1,"block_error":""' "$(papi GET /api/traffic/suspects)"
expect "the ban is lifted"                         '{}' "$(papi POST /api/firewall/unban '{"ip":"203.0.113.50"}')"
expect "and it gets in again"                      "200" "$(cf_until 203.0.113.50 200)"
expect "the list is filtered"                      '"items":[],"total":0,' "$(papi GET '/api/traffic/suspects?via=direct&q=203.0.113.50')"
# All a filter finds, at once; twice in one list is no trouble for nftables.
expect "everything a filter finds is banned"       '"done":1,"failed":0' "$(papi POST /api/traffic/suspects/ban '{"state":"open","via":"cf","q":"203.0.113.50","hours":2,"reason":"test"}')"
expect "nftables has it, with its time"            'timeout 2h' "$(vsh 'nft list set inet vpanel_ban ban4 | grep -o "203.0.113.50 timeout [0-9a-z]*"')"
expect "a ban again, for longer"                   '"done":3' "$(papi POST /api/firewall/ban-many '{"ips":["203.0.113.50","203.0.113.50","2001:db8::50"],"hours":3,"reason":"test"}')"
expect "takes the new time"                        'timeout 3h' "$(vsh 'nft list set inet vpanel_ban ban4 | grep -o "203.0.113.50 timeout [0-9a-z]*"')"
expect "IPv6 as well"                              '2001:db8::50 timeout 3h' "$(vsh 'nft list set inet vpanel_ban ban6')"
expect "they are lifted together"                  '"done":2' "$(papi POST /api/firewall/unban-many '{"ips":["203.0.113.50","2001:db8::50"]}')"
expect "and nginx lets it in soon"                 "200" "$(cf_until 203.0.113.50 200)"
papi POST /api/sites/rate-limit '{"names":["site-vpanel-test"],"rate":2,"burst":5,"ban_after":20,"ban_hours":1}' >/dev/null
expect "a flood through Cloudflare is slowed down" "429" "$(cfv 203.0.113.52 '/?[1-200]')"
sleep 15
expect "then refused by the ban"                   "403" "$(cf_until 203.0.113.52 403)"
papi POST /api/sites/rate-limit '{"names":["site-vpanel-test"],"rate":0}' >/dev/null
expect "a network that is never banned"            '"ip":"203.0.113.0/24"' "$(papi POST /api/traffic/never '{"items":[{"ip":"203.0.113.0/24","note":"test"}]}')"
expect "gets in at once"                           "200" "$(cf_until 203.0.113.52 200)"
expect "and cannot be banned"                      'không bao giờ chặn' "$(papi POST /api/firewall/ban-many '{"ips":["203.0.113.50"],"hours":1,"reason":"test"}')"
papi POST /api/traffic/never '{"items":[]}' >/dev/null
# Bans handed over to Cloudflare. The real API says no to a made-up token;
# then a stand-in (nginx, on this machine) takes them.
expect "Cloudflare itself refuses a made-up token" 'Invalid access token' "$(papi POST /api/cloudflare/connect '{"token":"cfut_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}')"
vsh 'cat > /etc/nginx/conf.d/zz-cf-test.conf <<"EOF"
server {
  listen 127.0.0.1:8791;
  access_log /var/log/nginx/cf-test.log;
  default_type application/json;
  location = /zones { return 200 "{\"success\":true,\"result\":[{\"id\":\"z1\",\"name\":\"vpanel.test\",\"status\":\"active\",\"account\":{\"name\":\"Test\"}}],\"result_info\":{\"total_count\":1}}"; }
  location ~ /security_level$ { return 200 "{\"success\":true,\"result\":{\"value\":\"medium\"}}"; }
  location / {
    if ($request_method = GET) { return 200 "{\"success\":true,\"result\":[],\"result_info\":{\"total_count\":0}}"; }
    return 200 "{\"success\":true,\"result\":{\"id\":\"r1\"}}";
  }
}
EOF
  nginx -t && systemctl reload nginx
  mkdir -p /etc/systemd/system/vpanel-core.service.d
  printf "[Service]\nEnvironment=VPANEL_CF_API=http://127.0.0.1:8791\n" > /etc/systemd/system/vpanel-core.service.d/80-test-cf.conf
  systemctl daemon-reload; systemctl restart vpanel-core' >/dev/null 2>&1
for _ in $(seq 1 30); do papi GET /api/sites 2>/dev/null | grep -q '"sites"' && break; sleep 1; done
papi elevate >/dev/null
expect "an account is connected"                   '"account":"Test"' "$(papi POST /api/cloudflare/connect '{"token":"cfut_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}')"
refute "its token is not readable in the database" vsh 'grep -qa cfut_aaaa /var/lib/vpanel/panel.db*'
cfv 203.0.113.50 / >/dev/null
papi POST /api/firewall/ban-many '{"ips":["203.0.113.50"],"hours":1,"reason":"test"}' >/dev/null
for _ in $(seq 1 25); do C="$(papi GET /api/cloudflare)"; [[ "$C" == *'"rules":1'* ]] && break; sleep 2; done
expect "a ban reaches Cloudflare"                  '"rules":1,"levels":true,"error":""' "$C"
expect "by its API"                                '2' "$(vsh 'grep -c "POST /zones/z1/firewall/access_rules/rules" /var/log/nginx/cf-test.log')"
expect "the suspect shows it"                      '"at_cloudflare":true' "$(papi GET /api/traffic/suspects)"
papi POST /api/firewall/unban '{"ip":"203.0.113.50"}' >/dev/null
for _ in $(seq 1 25); do C="$(papi GET /api/cloudflare)"; [[ "$C" == *'"rules":0'* ]] && break; sleep 2; done
expect "lifting it takes the rule back"            '"rules":0,"levels":true,"error":""' "$C"
expect "by its API too"                            '2' "$(vsh 'grep -c "DELETE /zones/z1/firewall/access_rules/rules/r1" /var/log/nginx/cf-test.log')"
# What a website does by itself when attacked, and Under Attack mode.
expect "bans by itself is switched on"             '{}' "$(papi POST /api/traffic/guard '{"names":["site-vpanel-test"],"auto":true,"attack":true}')"
expect "the website shows it"                      '"auto":true,"attack":true,"cloudflare":true,"attack_until":0' "$(papi GET '/api/traffic/site?name=site-vpanel-test')"
expect "Under Attack is asked for by hand"         '{}' "$(papi POST /api/traffic/attack '{"name":"site-vpanel-test","on":true}')"
for _ in $(seq 1 25); do [[ "$(vsh 'grep -c "PATCH /zones/z1/settings/security_level" /var/log/nginx/cf-test.log')" == 2 ]] && break; sleep 1; done
expect "and Cloudflare is told"                    '2' "$(vsh 'grep -c "PATCH /zones/z1/settings/security_level" /var/log/nginx/cf-test.log')"
T="$(papi GET '/api/traffic/site?name=site-vpanel-test')"
absent "the website shows until when"              '"attack_until":0' "$T"
expect "without an error"                          '"attack_error":""' "$T"
papi POST /api/traffic/attack '{"name":"site-vpanel-test","on":false}' >/dev/null
for _ in $(seq 1 25); do T="$(papi GET '/api/traffic/site?name=site-vpanel-test')"; [[ "$T" == *'"attack_until":0'* ]] && break; sleep 1; done
expect "and it is switched off again"              '"attack_until":0' "$T"
papi POST /api/traffic/guard '{"names":["site-vpanel-test"],"auto":false,"attack":false}' >/dev/null
papi POST /api/cloudflare/remove "{\"id\":\"$(grep -oE '"id":"[0-9a-f]+' <<<"$C" | head -1 | cut -d'"' -f4)\"}" >/dev/null
for _ in $(seq 1 15); do C="$(papi GET /api/cloudflare)"; [[ "$C" == *'"conns":[]'* ]] && break; sleep 1; done
expect "and it is disconnected"                    '"conns":[]' "$C"
vsh 'rm -f /etc/nginx/conf.d/zz-cf-test.conf /etc/systemd/system/vpanel-core.service.d/80-test-cf.conf; systemctl daemon-reload; systemctl reload nginx'
vps ip addr del 104.16.1.1/32 dev lo
expect "hidden files are not served"               "403" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: site.vpanel.test' http://127.0.0.1/.env")"
P="$(papi POST /api/sites '{"name":"app","domains":["app.vpanel.test"],"kind":"project","project":"demo","streaming":true}')"
expect "a Go project gets a domain"                '"target":"http://127.0.0.1:8090"' "$P"
expect "requests reach the project"                "testapp v2" "$(vsh "curl -s -m 5 -H 'Host: app.vpanel.test' http://127.0.0.1/")"
expect "hidden paths never reach the project"      "403" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: app.vpanel.test' http://127.0.0.1/.env")"
expect "nor in a folder, however they are written" "403" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: app.vpanel.test' http://127.0.0.1/a/%2egit/config")"
papi POST /api/sites/app '{"domains":["app.vpanel.test"],"kind":"project","project":"demo","streaming":true,"allow_hidden":true}' >/dev/null
refute "unless the website lets them through"      vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: app.vpanel.test' http://127.0.0.1/.env | grep -q 403"
papi POST /api/sites/app '{"domains":["app.vpanel.test"],"kind":"project","project":"demo","streaming":true}' >/dev/null
# Levels of single APIs.
rule() { papi POST /api/sites/api-rule "{\"name\":\"app\",\"path\":\"$1\",$2}"; }
apis() { papi GET '/api/traffic/apis?name=app&window=5'; }
code() { vsh "curl -s -m 9 -o /dev/null -w '%{http_code}' -H 'Host: app.vpanel.test' http://127.0.0.1$1"; }
papi elevate >/dev/null
absent "one API is limited for each address"       '"code"' "$(rule '/api/user/*' '"level":"limit","per_min":6')"
F="$(vsh "for i in \$(seq 1 40); do curl -s -o /dev/null -w '%{http_code} ' -H 'Host: app.vpanel.test' http://127.0.0.1/api/user/\$i; done")"
expect "it answers at first"                       "200 200" "$F"
expect "and refuses what comes too fast"           "429 429" "$F"
expect "however the path is written"               "429" "$(code /API//User/9/)"
expect "other APIs do not notice"                  "200" "$(code /api/other)"
for _ in $(seq 1 30); do A="$(apis)"; [[ "$A" == *'"path":"/api/user/*"'* ]] && break; sleep 2; done
expect "the panel counts it as one API"            '"path":"/api/user/*"' "$A"
expect "with its level"                            '"level":"limit","per_min":6' "$A"
rule '/api/user/*' '"level":""' >/dev/null
rule /slow '"level":"limit","conns":2' >/dev/null
sleep 2   # nginx's old workers let go of the port
F="$(vsh "seq 1 6 | xargs -P 6 -I{} curl -s -m 9 -o /dev/null -w '%{http_code}\\n' -H 'Host: app.vpanel.test' http://127.0.0.1/slow | sort | uniq -c | tr -s ' ' | tr '\\n' ';'")"
expect "two at once are answered"                  " 2 200;" "$F"
expect "and the other four refused"                " 4 429;" "$F"
rule /slow '"level":""' >/dev/null
rule /api/pay '"level":"first","others":3' >/dev/null
sleep 2
vsh "for i in 1 2 3; do curl -s -m 9 -o /dev/null -H 'Host: app.vpanel.test' http://127.0.0.1/slow & done; sleep 1
     for p in api/other api/pay a.css; do curl -s -m 5 -o /dev/null -w \"\$p=%{http_code} \" -H 'Host: app.vpanel.test' http://127.0.0.1/\$p; done; wait" > /tmp/prio.txt
expect "a busy website holds back the rest"        "api/other=429" "$(cat /tmp/prio.txt)"
expect "while the API that comes first gets in"    "api/pay=200" "$(cat /tmp/prio.txt)"
expect "and files are not held back"               "a.css=200" "$(cat /tmp/prio.txt)"
rule /api/pay '"level":""' >/dev/null
refute "without levels nothing is left in nginx"   vsh 'grep -qE "limit_(conn|req)" /etc/nginx/vpanel/app.conf'
# The answer of one API kept for a while. The panel asks for it itself and
# tells whether nginx keeps it.
count() { vsh "for i in \$(seq 1 $1); do curl -s -m 5 ${2:-} -H 'Host: app.vpanel.test' http://127.0.0.1/api/count; done | sort -u | wc -l" | tr -d '\r '; }
expect "the answer of an API is kept"              '"kept":"yes"' "$(rule /api/count '"level":"","cache_sec":60')"
expect "ten visitors get the same one"             "1" "$(count 10)"
expect "someone signed in never does"              "5" "$(count 5 "-H 'Cookie: session=abc'")"
expect "nor an app with a token"                   "5" "$(count 5 "-H 'Authorization: Bearer abc'")"
expect "nor a request that sends data"             "5" "$(count 5 '-X POST -d a=1')"
expect "the panel lists it"                        '"cache_sec":60' "$(apis)"
rule /api/count '"level":"","cache_sec":0' >/dev/null
sleep 2
expect "switched off, everybody asks the app"      "5" "$(count 5)"
refute "and nginx keeps nothing of it"             vsh 'grep -q proxy_cache_valid /etc/nginx/vpanel/app.conf'

# Several copies of the project: visitors are shared, a restart goes one by
# one and nobody notices.
ports() { vsh "for i in \$(seq 1 40); do curl -s -m 5 -H 'Host: app.vpanel.test' http://127.0.0.1/api/port; done | sort -u | tr '\n' ' '"; }
papi elevate >/dev/null
CP="$(papi POST /api/projects/demo/copies '{"copies":3}')"
expect "the project runs three times"              '"copy_ports":[2000' "$CP"
expect "each copy is a service that starts at boot" "enabled" "$(vps systemctl is-enabled vpanel-app-demo.3.service)"
expect "as the project's own user"                 "app-demo" "$(vps ps -o user= -p "$(mainpid vpanel-app-demo.2.service)")"
sleep 2
F="$(ports)"
expect "visitors reach the first"                  "port 8090" "$F"
[[ "$(grep -o port <<<"$F" | wc -l)" == 3 ]] && ok "and both others" || bad "and both others ($F)"
vsh "for i in \$(seq 1 4000); do curl -s -m 9 -o /dev/null -w '%{http_code}\n' -H 'Host: app.vpanel.test' http://127.0.0.1/api/port; [[ -e /tmp/rolled ]] && break; done > /tmp/roll.txt" &
ROLL=$!
sleep 1
BEFORE="$(mainpid vpanel-app-demo.service) $(mainpid vpanel-app-demo.2.service) $(mainpid vpanel-app-demo.3.service)"
expect "a restart of all copies"                   '"state":"running"' "$(papi POST /api/projects/demo/action '{"action":"restart"}')"
vsh 'touch /tmp/rolled'; wait "$ROLL"; vsh 'rm -f /tmp/rolled'
AFTER="$(mainpid vpanel-app-demo.service) $(mainpid vpanel-app-demo.2.service) $(mainpid vpanel-app-demo.3.service)"
read -r a1 a2 a3 <<<"$BEFORE"; read -r b1 b2 b3 <<<"$AFTER"
[[ "$a1" != "$b1" && "$a2" != "$b2" && "$a3" != "$b3" && -n "$b3" ]] && ok "every copy is a new process" || bad "every copy is a new process ($BEFORE -> $AFTER)"
R="$(vsh 'sort /tmp/roll.txt | uniq -c | tr -s " " | tr "\n" ";"')"
[[ "$(vsh 'grep -vc "^200" /tmp/roll.txt' | tr -d '\r')" == 0 ]] && ok "no visitor got an error meanwhile ($R)" || bad "no visitor got an error meanwhile ($R)"
vps systemctl stop vpanel-app-demo.2.service
absent "with one copy down the website still works" "502" "$(vsh "for i in \$(seq 1 20); do curl -s -o /dev/null -m 9 -w '%{http_code} ' -H 'Host: app.vpanel.test' http://127.0.0.1/api/port; done")"
expect "each visitor can stay with one copy"       '"sticky":true' "$(papi POST /api/projects/demo/copies '{"copies":3,"sticky":true}')"
vps systemctl start vpanel-app-demo.2.service; sleep 2
[[ "$(ports | grep -o port | wc -l)" == 1 ]] && ok "and does" || bad "and does ($(ports))"
expect "back to one"                               '"state":"running"' "$(papi POST /api/projects/demo/copies '{"copies":1}')"
refute "the other copies are gone"                 vsh 'ls /etc/systemd/system/vpanel-app-demo.[23].service /etc/vpanel/apps/demo.[23].env 2>/dev/null | grep -q .'
expect "the project still answers"                 "port 8090" "$(ports)"
expect "a broken upstream is refused"              '"code":"invalid"' "$(papi POST /api/sites '{"domains":["x.vpanel.test"],"kind":"proxy","upstream":"http://a.com;evil"}')"
expect "a domain can belong to one site only"      '"code":"invalid"' "$(papi POST /api/sites '{"domains":["app.vpanel.test"],"kind":"static"}')"

# Certificates from Pebble, Let's Encrypt's test CA, validated over HTTP-01
# through nginx: its DNS answers 127.0.0.1 for every name.
vsh 'set -e; P=/root/vpanel/pebble; chmod 755 $P/pebble $P/pebble-challtestsrv
     cat > $P/config.json <<EOF
{"pebble": {"listenAddress": "127.0.0.1:14000", "managementListenAddress": "127.0.0.1:15000",
 "certificate": "$P/cert.pem", "privateKey": "$P/key.pem", "httpPort": 80, "tlsPort": 5001,
 "ocspResponderURL": "", "externalAccountBindingRequired": false, "retryAfter": {"authz": 1, "order": 1},
 "keyAlgorithm": "ecdsa", "profiles": {"default": {"description": "default", "validityPeriod": 7776000}}}}
EOF
     systemd-run --quiet --unit pebble-dns $P/pebble-challtestsrv -defaultIPv4 127.0.0.1 -defaultIPv6 "" \
       -http01 "" -https01 "" -tlsalpn01 "" -doh "" -dnsserver 127.0.0.1:8053 -management 127.0.0.1:8055
     systemd-run --quiet --unit pebble -E PEBBLE_VA_NOSLEEP=1 -E PEBBLE_WFE_NONCEREJECT=0 \
       $P/pebble -config $P/config.json -dnsserver 127.0.0.1:8053
     for i in $(seq 1 30); do curl -sk -m 2 -o /dev/null https://127.0.0.1:14000/dir && break; sleep 1; done
     mkdir -p /etc/systemd/system/vpanel-core.service.d
     printf "[Service]\nEnvironment=VPANEL_ACME_DIR=https://127.0.0.1:14000/dir\nEnvironment=VPANEL_ACME_CA=$P/pebble.minica.pem\n" \
       > /etc/systemd/system/vpanel-core.service.d/90-test-acme.conf
     systemctl daemon-reload; systemctl restart vpanel-core'
for _ in $(seq 1 30); do papi GET /api/sites 2>/dev/null | grep -q '"sites"' && break; sleep 1; done
expect "the test CA is up"                         '"newOrder"' "$(vsh 'curl -sk -m 5 https://127.0.0.1:14000/dir')"
J="$(papi POST /api/sites/site-vpanel-test/ssl '{"mode":"letsencrypt","agree_tos":true}' | job_id)"
st="$(job_wait "$J" 2>/dev/null)"
if [[ "$st" == "done" ]]; then ok "a certificate is issued over HTTP-01"; else
  bad "a certificate is issued over HTTP-01 ($st: $(papi GET "/api/jobs/$J" | grep -oE '"error":"[^"]{0,400}' | cut -c1-420) | pebble: $(vsh 'journalctl -u pebble -u pebble-dns -n 12 -o cat --no-pager' 2>&1 | tr '\n' ' ' | cut -c1-900))"
fi
SITE="$(papi GET /api/sites/site-vpanel-test)"
expect "the website has it"                        '"mode":"letsencrypt"' "$SITE"
expect "issued by the test CA"                     'Pebble' "$SITE"
expect "for both names, with an RSA-2048 key"      '"key_type":"RSA 2048"' "$SITE"
grep -qE '"renew_at":[1-9]' <<<"$SITE" && ok "its renewal is planned" || bad "no renewal planned ($SITE)"
expect "HTTPS serves the site"                     "hello-from-vpanel" "$(vsh "curl -sk -m 5 --resolve site.vpanel.test:443:127.0.0.1 https://site.vpanel.test/")"
expect "over HTTP/2"                               "HTTP/2" "$(vsh "curl -skI -m 5 --http2 --resolve www.site.vpanel.test:443:127.0.0.1 https://www.site.vpanel.test/ | head -1")"
expect "the private key is root-only"              "600" "$(vps stat -c %a /etc/vpanel/certs/site-vpanel-test/privkey.pem)"
papi POST /api/sites/site-vpanel-test '{"domains":["site.vpanel.test","www.site.vpanel.test"],"kind":"static","force_https":true,"hsts":true}' >/dev/null
expect "HTTP now redirects to HTTPS"               "301" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: site.vpanel.test' http://127.0.0.1/")"
expect "except ACME challenges"                    "404" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: site.vpanel.test' http://127.0.0.1/.well-known/acme-challenge/none")"
expect "with HSTS"                                 "strict-transport-security" "$(vsh "curl -skI -m 5 --resolve site.vpanel.test:443:127.0.0.1 https://site.vpanel.test/" | tr 'A-Z' 'a-z')"
expect "the site's access log is in the panel"     'GET /' "$(papi GET '/api/sites/site-vpanel-test/logs?lines=50')"
expect "the certificate is watched"                '"key":"ssl:site-vpanel-test"' "$(papi GET /api/health)"
expect "nginx is an app of the panel"              '"name":"nginx","title":"Nginx","installed":true' "$(papi GET /api/services)"
expect "its configuration form works"              '"key":"worker_connections"' "$(papi GET /api/services/nginx/config)"
audit="$(api '/api/audit?q=site')"
expect "website changes are audited"               'site.create' "$audit"
expect "certificates are audited"                  'site.ssl' "$audit"

# A website's own nginx configuration: snippets, then a whole file.
papi elevate >/dev/null
NG="$(papi POST /api/sites/app/nginx '{"mode":"panel","server":"location = /custom-ping {\n\treturn 200 \"custom-pong\";\n}","location":"add_header X-From-Panel snippet always;"}')"
expect "a snippet is saved"                        '"mode":"panel"' "$NG"
expect "nginx serves what it adds"                 "custom-pong" "$(vsh "curl -s -m 5 -H 'Host: app.vpanel.test' http://127.0.0.1/custom-ping")"
expect "the location snippet applies to the app"   "x-from-panel: snippet" "$(vsh "curl -sI -m 5 -H 'Host: app.vpanel.test' http://127.0.0.1/" | tr 'A-Z' 'a-z')"
expect "a log file outside nginx's folder is refused" '"code":"invalid"' "$(papi POST /api/sites/app/nginx '{"mode":"panel","server":"access_log /etc/cron.d/vpanel-x;"}')"
HN="$(papi POST /api/sites/app/nginx '{"mode":"panel","server":"location = /custom-ping {\n\treturn 200 \"custom-pong\";\n}\nlocation ~ /\\.(?!well-known/) {\n\tdeny all;\n}","location":"add_header X-From-Panel snippet always;"}')"
expect "a website that already refused hidden files itself still works" '"mode":"panel"' "$HN"
refute "and nothing is written there"              vps test -e /etc/cron.d/vpanel-x
expect "what nginx -t refuses is refused"          'no_such_directive' "$(papi POST /api/sites/app/nginx '{"mode":"panel","server":"no_such_directive on;"}')"
expect "and the site keeps working"                "custom-pong" "$(vsh "curl -s -m 5 -H 'Host: app.vpanel.test' http://127.0.0.1/custom-ping")"
NG="$(papi POST /api/sites/app/nginx '{"mode":"full","full":"server {\n\tlisten 80;\n\tserver_name app.vpanel.test;\n\tlocation ^~ /.well-known/acme-challenge/ {\n\t\troot /var/lib/vpanel-acme;\n\t}\n\tlocation / {\n\t\treturn 200 \"full-file\";\n\t}\n}"}')"
expect "a whole file can be written"               '"mode":"full"' "$NG"
expect "nginx uses it"                             "full-file" "$(vsh "curl -s -m 5 -H 'Host: app.vpanel.test' http://127.0.0.1/")"
expect "and is told the project is not reached"    '127.0.0.1:8090' "$NG"
expect "listening on another port is refused"      '"code":"invalid"' "$(papi POST /api/sites/app/nginx '{"mode":"full","full":"server {\n\tlisten 8091;\n\tserver_name app.vpanel.test;\n}"}')"
papi POST /api/sites/app/nginx '{"mode":"panel"}' >/dev/null
expect "back to the panel's file"                  "testapp v2" "$(vsh "curl -s -m 5 -H 'Host: app.vpanel.test' http://127.0.0.1/")"
expect "earlier versions are kept"                 '"history":[{"id":' "$(papi GET /api/sites/app/nginx)"
expect "nginx changes are audited"                 'site.nginx' "$(api '/api/audit?q=site.nginx')"
check  "and nginx -t still passes"                 vps nginx -t -q

# ---------------------------------------------------------------------------
step "PHP websites"
# Two versions side by side: the newest-but-one series and an old one.
PHP_NEW=8.4
PHP_OLD=7.4
[[ "$UBUNTU" == "26.04" ]] && PHP_OLD=8.2
papi elevate >/dev/null
expect "PHP versions are offered before anything is installed" '"available":["' "$(papi GET /api/php)"
expect "PHP is listed with the apps"               '"name":"php","title":"PHP","installed":false' "$(papi GET /api/services)"
J="$(papi POST /api/php/install "{\"version\":\"$PHP_NEW\"}" | job_id)"
expect "PHP $PHP_NEW installed by the panel"       "done" "$(job_wait "$J")"
check  "from packages.sury.org, its key bound to that repository" \
  vsh 'grep -q "^URIs: https://packages.sury.org/php/" /etc/apt/sources.list.d/php-sury.sources && grep -q "^Signed-By: /etc/apt/keyrings/php-sury.gpg" /etc/apt/sources.list.d/php-sury.sources'
expect "the key is the one the panel expects"      "15058500A0235D97F5D10063B188E2B695BD4743" \
  "$(vsh 'gpg --homedir /tmp --show-keys --with-colons /etc/apt/keyrings/php-sury.gpg 2>/dev/null | grep ^fpr | head -1')"
refute "the shared php$PHP_NEW-fpm service is off" vps systemctl is-active --quiet "php$PHP_NEW-fpm"
check  "php.ini is tuned by the panel"             vsh "grep -q '^opcache.memory_consumption' /etc/php/$PHP_NEW/fpm/conf.d/99-vpanel.ini"
J="$(papi POST /api/php/install "{\"version\":\"$PHP_OLD\"}" | job_id)"
expect "PHP $PHP_OLD installed beside it"          "done" "$(job_wait "$J")"
PI="$(papi GET /api/php)"
expect "both are listed"                           "\"minor\":\"$PHP_OLD\"" "$PI"
expect "PHP is an installed app now"               '"name":"php","title":"PHP","installed":true' "$(papi GET /api/services)"

A=php-a-vpanel-test; B=php-b-vpanel-test
DA=/www/wwwroot/php-a.vpanel.test; DB=/www/wwwroot/php-b.vpanel.test
S="$(papi POST /api/sites "{\"domains\":[\"php-a.vpanel.test\"],\"kind\":\"php\",\"php\":\"$PHP_NEW\",\"fastcgi_cache\":true}")"
expect "a PHP website is created"                  '"kind":"php"' "$S"
expect "with its own php-fpm"                      "\"unit\":\"vpanel-php-$A.service\"" "$S"
papi POST /api/sites "{\"domains\":[\"php-b.vpanel.test\"],\"kind\":\"php\",\"php\":\"$PHP_OLD\"}" >/dev/null
check  "its php-fpm runs"                          vps systemctl is-active --quiet "vpanel-php-$A.service"
expect "as the website's own account"              "web-$A" "$(vps systemctl show -p User --value "vpanel-php-$A.service")"
expect "in a read-only system"                     "strict" "$(vps systemctl show -p ProtectSystem --value "vpanel-php-$A.service")"
absent "with a memory limit"                       "infinity" "$(vps systemctl show -p MemoryMax --value "vpanel-php-$A.service")"
expect "its folder is closed to other accounts"    "750 web-$A" "$(vps stat -c '%a %U' "$DA")"
expect "the placeholder page runs PHP"             "PHP $PHP_NEW" "$(vsh "curl -s -m 10 -H 'Host: php-a.vpanel.test' http://127.0.0.1/")"
expect "the other website runs PHP $PHP_OLD"       "PHP $PHP_OLD" "$(vsh "curl -s -m 10 -H 'Host: php-b.vpanel.test' http://127.0.0.1/")"
docker exec -i "$VPS" bash -c "cat > $DA/info.php" <<'EOF'
<?php
header('Content-Type: text/plain');
$df = ini_get('disable_functions');
echo 'version=', PHP_MAJOR_VERSION, '.', PHP_MINOR_VERSION, "\n";
echo 'user=', function_exists('posix_geteuid') ? posix_getpwuid(posix_geteuid())['name'] : get_current_user(), "\n";
echo 'opcache=', (function_exists('opcache_get_status') && (opcache_get_status(false)['opcache_enabled'] ?? false)) ? 'on' : 'off', "\n";
echo 'basedir=', ini_get('open_basedir'), "\n";
echo 'exec=', strpos(",$df,", ',exec,') !== false ? 'disabled' : 'enabled', "\n";
echo 'other=', @file_get_contents('/www/wwwroot/php-b.vpanel.test/index.php') === false ? 'blocked' : 'READ', "\n";
echo 'passwd=', @file_get_contents('/etc/passwd') === false ? 'blocked' : 'READ', "\n";
echo 'mysqli=', extension_loaded('mysqli') ? 'yes' : 'no', "\n";
echo 'stamp=', uniqid(), "\n";
EOF
vps bash -c "mkdir -p $DA/uploads && echo '<?php echo \"pwned\";' > $DA/uploads/shell.php && echo '{}' > $DA/composer.json && echo '<?php trigger_error(\"vpanel-php-probe\", E_USER_WARNING); echo \"ok\";' > $DA/warn.php"
INFO="$(vsh "curl -s -m 10 -H 'Host: php-a.vpanel.test' http://127.0.0.1/info.php")"
expect "the website's PHP is $PHP_NEW"             "version=$PHP_NEW" "$INFO"
expect "it runs as the website's account"          "user=web-$A" "$INFO"
expect "with OPcache"                              "opcache=on" "$INFO"
expect "confined to its folder (open_basedir)"     "basedir=$DA/" "$INFO"
expect "with the dangerous functions off"          "exec=disabled" "$INFO"
expect "it cannot read the other website"          "other=blocked" "$INFO"
expect "nor system files"                          "passwd=blocked" "$INFO"
expect "MySQL is there out of the box"             "mysqli=yes" "$INFO"
refute "the other account cannot list the folder"  vps runuser -u "web-$B" -- ls "$DA"
expect "a .php file in an upload folder never runs" "403" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: php-a.vpanel.test' http://127.0.0.1/uploads/shell.php")"
expect "dependency lists are not served"           "403" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: php-a.vpanel.test' http://127.0.0.1/composer.json")"
expect "a missing script is a 404, not a PHP error" "404" "$(vsh "curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: php-a.vpanel.test' http://127.0.0.1/nope.php")"
absent "PHP does not announce itself"              "x-powered-by" "$(vsh "curl -sI -m 5 -H 'Host: php-a.vpanel.test' http://127.0.0.1/info.php" | tr 'A-Z' 'a-z')"
expect "the page cache stores the first visit"     "x-cache: miss" "$(vsh "curl -s -m 5 -D - -o /dev/null -H 'Host: php-a.vpanel.test' http://127.0.0.1/index.php" | tr 'A-Z' 'a-z')"
expect "and answers the next one"                  "x-cache: hit" "$(vsh "curl -s -m 5 -D - -o /dev/null -H 'Host: php-a.vpanel.test' http://127.0.0.1/index.php" | tr 'A-Z' 'a-z')"
absent "but never for a signed-in visitor"         "x-cache: hit" "$(vsh "curl -s -m 5 -D - -o /dev/null -H 'Host: php-a.vpanel.test' -b 'wordpress_logged_in_x=1' http://127.0.0.1/index.php" | tr 'A-Z' 'a-z')"
papi POST "/api/sites/$A/php" '{"action":"purge"}' >/dev/null
expect "emptying the cache works"                  "x-cache: miss" "$(vsh "curl -s -m 5 -D - -o /dev/null -H 'Host: php-a.vpanel.test' http://127.0.0.1/index.php" | tr 'A-Z' 'a-z')"
vsh "curl -s -m 5 -o /dev/null -H 'Host: php-a.vpanel.test' http://127.0.0.1/warn.php"
expect "PHP errors are in the website's logs"      "vpanel-php-probe" "$(papi GET "/api/sites/$A/logs?source=php&lines=50")"
expect "a version in use cannot be removed"        "$A" "$(papi POST /api/php/uninstall "{\"version\":\"$PHP_NEW\"}")"

# One website paused: a notice for its visitors, its PHP off, the others as before.
hit() { vsh "curl -s -m 10 -w ' HTTP%{http_code}' -H 'Host: $1' http://127.0.0.1/index.php"; }
expect "a website is paused"                       '"paused_at":1' "$(papi POST "/api/sites/$A/pause" '{"on":true}')"
expect "its visitors get a notice"                 "HTTP503" "$(hit php-a.vpanel.test)"
expect "that says it is being worked on"           "Website đang bảo trì trong ít phút, vui lòng thử lại sau" "$(hit php-a.vpanel.test)"
refute "its PHP is stopped"                        vps systemctl is-active --quiet "vpanel-php-$A.service"
refute "and does not start with the server"        vps systemctl is-enabled --quiet "vpanel-php-$A.service"
expect "it cannot be started on the side"          "tạm dừng" "$(papi POST "/api/sites/$A/php" '{"action":"restart"}')"
expect "the other website goes on"                 "PHP $PHP_OLD" "$(hit php-b.vpanel.test)"
expect "it runs again"                             '"paused_at":0' "$(papi POST "/api/sites/$A/pause" '{"on":false}')"
expect "with PHP and all"                          "PHP $PHP_NEW" "$(hit php-a.vpanel.test)"
check  "its php-fpm runs again"                    vps systemctl is-active --quiet "vpanel-php-$A.service"

# Alerts: the settings are kept without giving the password back.
S="$(papi POST /api/alerts '{"email_on":true,"smtp_host":"127.0.0.1","smtp_port":2525,"smtp_user":"a@vpanel.test","smtp_pass":"alert-secret-1","email_to":"b@vpanel.test","level":"warn","resolved":true}')"
expect "alerts are set up"                         '"smtp_has_pass":true' "$S"
absent "their password is not given back"          "alert-secret-1" "$S$(papi GET /api/alerts)"
absent "nor kept in the clear"                     "alert-secret-1" "$(vsh 'cat /var/lib/vpanel/*.db* | grep -a -o alert-secret-1')"
expect "an unreachable mail server is named"       "127.0.0.1:2525" "$(papi POST /api/alerts/test '{"channel":"email","smtp_host":"127.0.0.1","smtp_port":2525,"smtp_user":"a@vpanel.test","email_to":"b@vpanel.test"}')"
expect "alerts are switched off"                   '"email_on":false' "$(papi POST /api/alerts '{"level":"warn"}')"

# Extensions, php.ini, changing version, permissions.
J="$(papi POST /api/php/extensions "{\"version\":\"$PHP_NEW\",\"module\":\"redis\",\"enabled\":true}" | job_id)"
expect "an extension is installed and switched on" "done" "$(job_wait "$J")"
expect "PHP loads it"                              "redis" "$(vps "php$PHP_NEW" -m)"
expect "the list says so"                          '"module":"redis","label":"Redis","package":"php'"$PHP_NEW"'-redis","installed":true,"enabled":true' "$(papi GET "/api/php/extensions?version=$PHP_NEW")"
check  "the website came back after the restart"   vps systemctl is-active --quiet "vpanel-php-$A.service"
papi elevate >/dev/null
expect "php.ini settings are applied"              '"key":"opcache_mb"' "$(papi POST /api/php/config "{\"version\":\"$PHP_NEW\",\"values\":{\"opcache_mb\":\"80\"},\"custom\":\"max_input_vars = 3000\"}")"
check  "and written"                               vsh "grep -q '^opcache.memory_consumption = 80' /etc/php/$PHP_NEW/fpm/conf.d/99-vpanel.ini && grep -q '^max_input_vars = 3000' /etc/php/$PHP_NEW/fpm/conf.d/98-vpanel-custom.ini"
expect "a managed setting is refused there"        '"code":"invalid"' "$(papi POST /api/php/config "{\"version\":\"$PHP_NEW\",\"custom\":\"open_basedir = /\"}")"
papi POST "/api/sites/$A" "{\"domains\":[\"php-a.vpanel.test\"],\"kind\":\"php\",\"php\":\"$PHP_OLD\",\"fastcgi_cache\":true}" >/dev/null
expect "a website changes PHP version"             "version=$PHP_OLD" "$(vsh "curl -s -m 10 -H 'Host: php-a.vpanel.test' 'http://127.0.0.1/info.php?x=1'")"
vps chown root:root "$DA/info.php"
expect "fix-perms gives the folder back"           '{}' "$(papi POST "/api/sites/$A/fix-perms")"
expect "and it did"                                "web-$A" "$(vps stat -c %U "$DA/info.php")"
papi elevate >/dev/null
papi POST "/api/sites/$B/delete" '{"delete_files":false}' >/dev/null
refute "a deleted website's account is gone"       vps id "web-$B"
refute "and its php-fpm"                           vps test -e "/etc/systemd/system/vpanel-php-$B.service"
expect "its folder goes back to root"              "root" "$(vps stat -c %U "$DB")"
check  "nginx -t still passes"                     vps nginx -t -q
audit="$(api '/api/audit?q=php')"
expect "PHP changes are audited"                   'php.install' "$audit"
expect "extensions too"                            'php.extension' "$audit"

# ---------------------------------------------------------------------------
step "A PHP website that gets hacked"
health_has() { # health_has <text>: wait for the health page to show it (it re-checks every 30-60 s)
  for _ in $(seq 1 "${TRIES:-25}"); do
    H="$(papi GET /api/health 2>/dev/null)"
    grep -qF -- "$1" <<<"$H" && return 0
    sleep 5
  done
  return 1
}
check  "the shell in its upload folder is reported" health_has "file PHP trong thư mục upload: $DA/uploads/shell.php"
vsh "echo '<?php // Silence is golden.' > $DA/uploads/index.php; rm $DA/uploads/shell.php"
papi POST "/api/sites/$A/fix-perms" >/dev/null
check  "and no more once it is deleted"             health_has "\"key\":\"sec:php:$A\",\"group\":\"security\",\"where\":\"Website php-a.vpanel.test\",\"title\":\"Không có dấu hiệu bất thường\",\"level\":\"ok\""
vsh "echo '<?php \$s = stream_socket_server(\"tcp://127.0.0.1:5566\"); echo \$s ? \"open\" : \"no\"; for (\$i = 0; \$i < 55; \$i++) sleep(1);' > $DA/door.php; chown web-$A: $DA/door.php"
vsh "systemd-run --quiet curl -s -m 200 -H 'Host: php-a.vpanel.test' 'http://127.0.0.1/door.php?[1-3]'"
check  "a port it opens is reported"                health_has "mở port: 5566"
expect "the incident is in the log"                 "\"key\":\"sec:php:$A\"" "$(papi GET '/api/health/incidents?limit=50')"
vsh "rm -f $DA/door.php"
# Its PHP stops: told by its service at once, by opening the website later on.
vsh "systemctl stop vpanel-php-$A"
check  "a website's PHP that stopped is reported"   health_has "\"key\":\"svc:php:$A\",\"group\":\"services\",\"where\":\"PHP của php-a.vpanel.test\",\"title\":\"Không chạy\""

# ---------------------------------------------------------------------------
step "A project that gets hacked"
# Its own Redis user: only its own keys, no wiping, no listing.
papi elevate >/dev/null
RU="$(papi POST /api/redis/users '{"name":"demo","set_env":true}')"
expect "a project gets its own Redis user"          '"prefix":"demo:"' "$RU"
DPW="$(grep -oE '"password":"[A-Za-z0-9]+"' <<<"$RU" | head -1 | cut -d'"' -f4)"
CLI="$(vsh 'command -v redis-cli || command -v valkey-cli')"
rc() { vsh "$CLI --no-auth-warning --user demo --pass '$DPW' -h 127.0.0.1 $*" 2>&1; }
expect "it uses its own keys"                      "OK" "$(rc SET demo:k 1)"
expect "not another project's"                     "NOPERM" "$(rc SET shop:k 1)"
expect "cannot wipe Redis"                         "NOPERM" "$(rc FLUSHALL)"
expect "cannot list every key"                     "NOPERM" "$(rc KEYS '\*')"
expect "cannot change Redis's settings"            "NOPERM" "$(rc CONFIG SET maxmemory 1)"
# Its keys on the panel: found, read, deleted, never another's.
# Redis was installed anew since: another password.
RPW="$(papi GET /api/redis | grep -oE '"password":"[^"]+"' | head -1 | cut -d'"' -f4)"
ra() { vsh "REDISCLI_AUTH='$RPW' $CLI -h 127.0.0.1 $*" 2>&1; }
expect "another program writes keys too"           "OK" "$(ra SET other:1 keep)"; ra -n 1 SET other:2 keep >/dev/null
rc MSET demo:cache:1 a demo:cache:2 b demo:cart:1 c >/dev/null
rc -n 1 SET demo:cache:3 d >/dev/null
rc HSET demo:user name An age 3 >/dev/null
RL="$(papi POST /api/redis/keys '{"project":"demo","match":"cache:*"}')"
expect "the panel finds a project's keys by pattern" '"total":3,"complete":true' "$RL"
expect "in every database"                         '"name":"demo:cache:3"' "$RL"
expect "with their size"                           '"type":"string","ttl":-1,"bytes":' "$RL"
RID() { printf '%s' "$1" | base64 -w0 | tr '+/' '-_' | tr -d '='; }
expect "and reads one"                             '{"field":"name","value":"An","cut":false}' \
  "$(papi POST /api/redis/value "{\"project\":\"demo\",\"db\":0,\"id\":\"$(RID demo:user)\"}")"
expect "but not another's through the project"     '"code":"invalid"' \
  "$(papi POST /api/redis/value "{\"project\":\"demo\",\"db\":0,\"id\":\"$(RID other:1)\"}")"
papi POST /api/redis/keys/ttl "{\"project\":\"demo\",\"db\":0,\"id\":\"$(RID demo:cart:1)\",\"ttl\":600}" >/dev/null
expect "a key gets a time to live"                 '"ttl":' "$(papi POST /api/redis/keys '{"project":"demo","match":"cart:1"}')"
absent "that ends"                                 '"ttl":-1' "$(papi POST /api/redis/keys '{"project":"demo","match":"cart:1"}')"
expect "deleting by pattern"                       '"deleted":3,"complete":true' "$(papi POST /api/redis/keys/delete '{"project":"demo","match":"cache:*"}')"
expect "leaves the others"                         "c" "$(rc GET demo:cart:1)"
expect "the whole server's prefixes are measured"  '"prefix":"other:","keys":2' "$(papi GET /api/redis/overview)"
expect "clearing a project's cache"                '"deleted":3' "$(papi POST /api/redis/keys/delete '{"project":"demo","match":"*"}')"
expect "touches nobody else's keys"                "keep" "$(ra -n 1 GET other:2)"
expect "a project's prefix is not a website's"     '"code":"invalid"' "$(papi POST "/api/sites/php-a-vpanel-test/redis-prefix" '{"prefix":"demo:"}')"
expect "a website without a prefix has no keys"    '"code":"invalid"' "$(papi POST /api/redis/keys/delete "{\"site\":\"php-a-vpanel-test\",\"match\":\"*\"}")"
expect "a website gets its prefix"                 '"redis_prefix":"other:"' "$(papi POST "/api/sites/php-a-vpanel-test/redis-prefix" '{"prefix":"other:"}')"
expect "and its cache is cleared"                  '"deleted":2' "$(papi POST /api/redis/keys/delete "{\"site\":\"php-a-vpanel-test\",\"match\":\"*\"}")"
papi POST "/api/sites/php-a-vpanel-test/redis-prefix" '{"prefix":""}' >/dev/null
ra SET other:1 x >/dev/null
expect "a pattern cannot empty all of Redis"       '"code":"invalid"' "$(papi POST /api/redis/keys/delete '{"match":"*"}')"
absent "the button for that does"                  '"code"' "$(papi POST /api/redis/flush '{}')"
expect "Redis is empty"                            "0" "$(ra DBSIZE)"
expect "its connection is in the project's environment" 'REDIS_URL' "$(papi GET /api/projects/demo)"
expect "the project restarted with it and answers" "testapp v2" "$(app /)"
vsh 'systemctl restart redis-server 2>/dev/null || systemctl restart valkey-server'
sleep 2
expect "the user survives a Redis restart"         "OK" "$(rc SET demo:k 2)"
absent "its password is not in Redis's config"     "$DPW" "$(vsh 'cat /etc/redis/vpanel.conf /etc/valkey/vpanel.conf 2>/dev/null')"

# What a taken-over project does shows up on the health page.
check  "a clean project shows no sign"              health_has '"key":"sec:app:demo","group":"security","where":"Project demo","title":"Không có dấu hiệu bất thường","level":"ok"'
expect "the app starts another program"            "ok" "$(app /spawn)"
expect "and opens a backdoor port"                 "ok" "$(app '/listen?port=4444')"
check  "the other program is reported"             health_has 'đang chạy chương trình khác: sleep'
check  "and the extra port"                        health_has 'mở thêm port: 4444'
vsh "cp /root/vpanel/testapp-v1 $D/server.new && mv -f $D/server.new $D/server"
check  "a program file changed behind the panel is reported" health_has 'file chạy bị thay đổi ngoài panel'
papi POST /api/projects/demo/action '{"action":"restart"}' >/dev/null
check  "restarting from the panel accepts the new file" health_has '"key":"sec:app:demo","group":"security","where":"Project demo","title":"Không có dấu hiệu bất thường","level":"ok"'
expect "the incident is in the log"                '"key":"sec:app:demo"' "$(papi GET '/api/health/incidents?limit=50')"
vsh "cp /root/vpanel/testapp-v2 $D/server.new && mv -f $D/server.new $D/server"
papi POST /api/projects/demo/action '{"action":"restart"}' >/dev/null

# The website whose PHP was stopped above (each is opened every 5 minutes).
# Its first page is in the page cache, which must not hide that.
TRIES=90 check "a website that does not answer is reported" health_has "\"key\":\"web:down:$A\""
expect "with what it answers"                      '"value":"lỗi 502"' "$H"
vsh "systemctl start vpanel-php-$A"
site_back() { for _ in $(seq 1 30); do papi GET /api/health 2>/dev/null | grep -qF "\"key\":\"web:down:$A\"" || return 0; sleep 5; done; return 1; }
check  "and no more once it answers again"         site_back
absent "the panel's own visits are not counted as traffic" 'VPanel-Check' "$(papi GET "/api/traffic/site?name=$A&window=60")"

# The project's port taken by something else, then by a leftover of itself.
papi POST /api/projects/demo/action '{"action":"stop"}' >/dev/null
vsh 'systemd-run --quiet --unit rogue-listener nc -lk 127.0.0.1 8090'; sleep 1
PB="$(papi POST /api/projects/demo/action '{"action":"start"}')"
expect "starting refuses a port another program holds" '"code":"port_busy"' "$PB"
expect "and says what holds it"                    'rogue-listener.service' "$PB"
expect "the project page shows it too"             '"port_busy":"' "$(papi GET /api/projects/demo)"
papi elevate >/dev/null
expect "freeing the port starts the project"       '"state":"' "$(papi POST /api/projects/demo/free-port '{}')"
refute "the other program was stopped"             vsh 'systemctl is-active --quiet rogue-listener'
sleep 2
expect "the project answers on its port"           "testapp v2" "$(app /)"
papi POST /api/projects/demo/action '{"action":"stop"}' >/dev/null
vsh "systemd-run --quiet --unit stray-demo --uid=app-demo -E PORT=8090 $D/server"; sleep 1
expect "a leftover of the project itself is cleared without asking" '"state":"' "$(papi POST /api/projects/demo/action '{"action":"start"}')"
refute "the leftover is gone"                      vsh 'systemctl is-active --quiet stray-demo'
sleep 2
expect "and the project runs"                      "testapp v2" "$(app /)"
expect "freeing a port is audited"                 'project.free_port' "$(api '/api/audit?q=free_port')"

# ---------------------------------------------------------------------------
step "Python projects"
# job_ok <description> <job id>: the job ends done; if not, its error and the
# end of its log go into the failure (CI logs are not readable from outside).
job_ok() {
  local st; st="$(job_wait "$2" 2>/dev/null)"
  if [[ "$st" == "done" ]]; then ok "$1"; else
    bad "$1 ($st: $(papi GET "/api/jobs/$2" | tr -d '\n' | grep -oE '"(error|lines)":.*' | tail -c 1800))"
  fi
}
papi elevate >/dev/null
expect "Python versions are offered before anything is installed" '"available":["3.14"' "$(papi GET /api/python)"
J="$(papi POST /api/python/install '{"version":"3.13"}' | job_id)"
job_ok "Python 3.13 is installed by the panel" "$J"
PI="$(papi GET /api/python)"
expect "with the pinned uv"                        '"uv":"0.' "$PI"
expect "and listed"                                '"minor":"3.13"' "$PI"
check  "in the panel's own folder"                 vsh 'ls -d /opt/vpanel/python/cpython-3.13.*-linux-*-gnu'
refute "without putting python on the PATH"        vsh 'ls /root/.local/bin/python3.13 /usr/local/bin/python3.13'
refute "nor in place of Ubuntu's python3"          vsh 'readlink -f /usr/bin/python3 | grep -q /opt/vpanel'
vsh 'mkdir -p /www/wwwroot/flaskapp && cat > /www/wwwroot/flaskapp/app.py <<EOF
import sys
from flask import Flask, request
app = Flask(__name__)
@app.get("/")
def index():
    return "flask ok " + sys.version.split()[0]
@app.get("/write")
def write():
    try:
        with open(request.args.get("path", ""), "w") as f:
            f.write("x")
        return "written"
    except OSError as e:
        return "refused " + type(e).__name__
EOF
echo "flask>=3.1,<4" > /www/wwwroot/flaskapp/requirements.txt
echo SECRET=1 > /www/wwwroot/flaskapp/.env'
P="$(papi POST /api/projects '{"name":"flaskapp","runtime":"python","python":"3.13","dir":"/www/wwwroot/flaskapp","port":8095,"app":"app:app"}')"
expect "a Python project is created"               '"runtime":"python"' "$P"
expect "it waits for its packages"                 '"state":"no_binary"' "$P"
[[ "$(papi GET /api/projects)" != *flaskapp* ]] && ok "the Go project list does not show it" || bad "the Go project list shows the Python project"
expect "the Python list does"                      '"name":"flaskapp"' "$(papi GET '/api/projects?runtime=python')"
J="$(papi POST /api/projects/flaskapp/python-install | job_id)"
job_ok "its packages are installed" "$J"
expect "into its own Python 3.13 environment"      '"venv_python":"3.13' "$(papi GET /api/projects/flaskapp)"
expect "owned by the project's user"               "app-flaskapp" "$(vps stat -c %U /www/wwwroot/flaskapp/.venv)"
for _ in $(seq 1 20); do vsh "curl -s -m 2 http://127.0.0.1:8095/" | grep -q 'flask ok' && break; sleep 1; done
expect "gunicorn serves the app"                   "flask ok 3.13" "$(vsh "curl -s -m 5 http://127.0.0.1:8095/")"
expect "the app cannot change its own code"        "refused" "$(vsh "curl -s -m 5 'http://127.0.0.1:8095/write?path=/www/wwwroot/flaskapp/app.py'")"
expect "nor its environment"                       "refused" "$(vsh "curl -s -m 5 'http://127.0.0.1:8095/write?path=/www/wwwroot/flaskapp/.venv/bin/x'")"
expect "but writes its data folder"                "written" "$(vsh "curl -s -m 5 'http://127.0.0.1:8095/write?path=/www/wwwroot/flaskapp/data/x'")"
check  "its workers are not taken for intruders"   health_has '"key":"sec:app:flaskapp","group":"security","where":"Project flaskapp","title":"Không có dấu hiệu bất thường","level":"ok"'
vsh 'kill -9 "$(systemctl show -p MainPID --value vpanel-app-flaskapp)"'
for _ in $(seq 1 20); do vsh "curl -s -m 2 http://127.0.0.1:8095/" | grep -q 'flask ok' && break; sleep 1; done
expect "a killed app comes back"                   "flask ok" "$(vsh "curl -s -m 5 http://127.0.0.1:8095/")"
expect "a Python project gets a domain"            '"target":"http://127.0.0.1:8095"' "$(papi POST /api/sites '{"name":"py","domains":["py.vpanel.test"],"kind":"project","project":"flaskapp"}')"
expect "nginx sends requests to it"                "flask ok" "$(vsh "curl -s -m 5 -H 'Host: py.vpanel.test' http://127.0.0.1/")"
expect "one project cannot read another's .env"    "denied" "$(app '/read?path=/www/wwwroot/flaskapp/.env')"
expect "nor its code"                              "denied" "$(app '/read?path=/www/wwwroot/flaskapp/app.py')"
expect "a Python version in use cannot be removed" 'flaskapp' "$(papi POST /api/python/uninstall '{"version":"3.13"}')"
expect "Python changes are audited"                'python.install' "$(api '/api/audit?q=python')"

# ---------------------------------------------------------------------------
step "Node.js projects"
papi elevate >/dev/null
expect "Node.js versions are offered"              '"available":["' "$(papi GET /api/node)"
J="$(papi POST /api/node/install '{"version":"24"}' | job_id)"
job_ok "Node.js 24 is installed by the panel" "$J"
expect "and listed"                                '"major":"24"' "$(papi GET /api/node)"
check  "in the panel's own folder"                 vsh '/opt/vpanel/node/24/bin/node --version | grep -q ^v24.'
refute "nor in place of Ubuntu's"                  vsh 'ls /usr/bin/node'
expect "the shell runs it as node and npm"         "/opt/vpanel/node/24/bin/node" "$(vsh 'readlink /usr/local/bin/node; bash -lc "npm --version" >/dev/null && echo npm-ok')"
check  "npm works in the shell"                    vsh 'bash -lc "npm --version && npx --version"'
expect "the page says which version the shell uses" '"default":"24"' "$(papi GET /api/node)"
# A built app with one package; "start" as an npm script, listening where
# HOST and PORT say.
vsh 'mkdir -p /www/wwwroot/nodeapp && cd /www/wwwroot/nodeapp && cat > server.js <<EOF
const http = require("http"), fs = require("fs"), ms = require("ms")
http.createServer((q, r) => {
  const u = new URL(q.url, "http://x")
  if (u.pathname === "/write") {
    try { fs.writeFileSync(u.searchParams.get("path"), "x"); return r.end("written") }
    catch (e) { return r.end("refused " + e.code) }
  }
  r.end("node ok " + process.version + " " + ms(60000) + " " + process.env.NODE_ENV)
}).listen(process.env.PORT, process.env.HOST)
EOF
echo "{\"name\":\"nodeapp\",\"scripts\":{\"start\":\"node server.js\"},\"dependencies\":{\"ms\":\"2.1.3\"}}" > package.json'
P="$(papi POST /api/projects '{"name":"nodeapp","runtime":"node","node":"24","dir":"/www/wwwroot/nodeapp","port":8096,"app":"start","memory_max_mb":256}')"
expect "a Node.js project is created"              '"runtime":"node"' "$P"
expect "it is not started without its packages"    '"state":"stopped"' "$P"
expect "the Node.js list shows it"                 '"name":"nodeapp"' "$(papi GET '/api/projects?runtime=node')"
J="$(papi POST /api/projects/nodeapp/node-install | job_id)"
job_ok "its packages are installed" "$J"
expect "as the project's user"                     "app-nodeapp" "$(vps stat -c %U /www/wwwroot/nodeapp/node_modules/ms)"
for _ in $(seq 1 20); do vsh "curl -s -m 2 http://127.0.0.1:8096/" | grep -q 'node ok' && break; sleep 1; done
expect "the script serves the app"                 "node ok v24" "$(vsh "curl -s -m 5 http://127.0.0.1:8096/; journalctl -u vpanel-app-nodeapp -n 20 --no-pager -o cat | tail -c 600")"
expect "with its package, in production mode"      "1m production" "$(vsh "curl -s -m 5 http://127.0.0.1:8096/")"
expect "the app cannot change its own code"        "refused" "$(vsh "curl -s -m 5 'http://127.0.0.1:8096/write?path=/www/wwwroot/nodeapp/server.js'")"
expect "nor its packages"                          "refused" "$(vsh "curl -s -m 5 'http://127.0.0.1:8096/write?path=/www/wwwroot/nodeapp/node_modules/x'")"
expect "but writes its data folder"                "written" "$(vsh "curl -s -m 5 'http://127.0.0.1:8096/write?path=/www/wwwroot/nodeapp/data/x'")"
check  "its processes are not taken for intruders ($(papi GET /api/health | grep -oE '"key":"sec:app:nodeapp".{0,300}'))" health_has '"key":"sec:app:nodeapp","group":"security","where":"Project nodeapp","title":"Không có dấu hiệu bất thường","level":"ok"'
vsh 'kill -9 "$(systemctl show -p MainPID --value vpanel-app-nodeapp)"'
sleep 2
for _ in $(seq 1 20); do vsh "curl -s -m 2 http://127.0.0.1:8096/" | grep -q 'node ok' && break; sleep 1; done
expect "a killed app comes back"                   "node ok" "$(vsh "curl -s -m 5 http://127.0.0.1:8096/")"
# Packages that cannot be installed: the working ones stay.
vsh 'cd /www/wwwroot/nodeapp && cp package.json /root/nodeapp.json && sed -i "s/2.1.3/99.0.0/" package.json'
[[ "$(job_wait "$(papi POST /api/projects/nodeapp/node-install | job_id)")" == "failed" ]] && ok "a failed install is reported" || bad "a failed install is reported"
check  "and the previous packages are kept"        vps test -f /www/wwwroot/nodeapp/node_modules/ms/package.json
vsh 'cat /root/nodeapp.json > /www/wwwroot/nodeapp/package.json'
expect "a Node.js project gets a domain"           '"target":"http://127.0.0.1:8096"' "$(papi POST /api/sites '{"name":"nodesite","domains":["node.vpanel.test"],"kind":"project","project":"nodeapp"}')"
expect "nginx sends requests to it"                "node ok" "$(vsh "curl -s -m 5 -H 'Host: node.vpanel.test' http://127.0.0.1/")"
# Any command: a project built and started with what the administrator typed.
papi elevate >/dev/null
vsh 'mkdir -p /www/wwwroot/cmdapp/src && cd /www/wwwroot/cmdapp && cat > src/main.js <<EOF
require("http").createServer((q, r) => r.end("cmd ok " + process.argv[2])).listen(process.argv[2], "127.0.0.1")
EOF
echo "{\"scripts\":{\"build\":\"mkdir -p dist && cp src/main.js dist/main.js\"}}" > package.json'
P="$(papi POST /api/projects '{"name":"cmdapp","runtime":"node","node":"24","start":"shell","command":"node dist/main.js $PORT","build_cmd":"npm install && npm run build","dir":"/www/wwwroot/cmdapp","port":8097}')"
expect "a project with its own command is created" '"start":"shell"' "$P"
expect "it waits for the administrator"            '"state":"stopped"' "$P"
# The line the project's page gives for the Terminal.
B="$(vsh "chown -R app-cmdapp:app-cmdapp /www/wwwroot/cmdapp && cd /www/wwwroot/cmdapp && runuser -u app-cmdapp -- env HOME=/www/wwwroot/cmdapp/.cache PATH=/opt/vpanel/node/24/bin:/usr/local/bin:/usr/bin:/bin bash -c 'npm install && npm run build' 2>&1")"
expect "the build line works, as the project's user" "app-cmdapp" "$(vps stat -c %U /www/wwwroot/cmdapp/dist/main.js; echo "$B" | tail -c 500)"
papi POST /api/projects/cmdapp/action '{"action":"start"}' >/dev/null
for _ in $(seq 1 20); do vsh "curl -s -m 2 http://127.0.0.1:8097/" | grep -q 'cmd ok' && break; sleep 1; done
expect "the command runs, with \$PORT filled in"   "cmd ok 8097" "$(vsh "curl -s -m 5 http://127.0.0.1:8097/; journalctl -u vpanel-app-cmdapp -n 20 --no-pager -o cat | tail -c 600")"
check  "nor is it taken for an intruder"           health_has '"key":"sec:app:cmdapp","group":"security","where":"Project cmdapp","title":"Không có dấu hiệu bất thường","level":"ok"'
expect "a Node.js version in use cannot be removed" 'nodeapp' "$(papi POST /api/node/uninstall '{"version":"24"}')"
expect "Node.js changes are audited"               'node.install' "$(api '/api/audit?q=node')"

# ---------------------------------------------------------------------------
step "Attack from another machine"
# 1. Scanning for the panel without knowing the entrance.
att "for i in \$(seq 1 45); do curl -sk -m 3 -o /dev/null https://$IP:$PORT/admin\$i; done; true"
sleep 13   # the web tier reports probes in batches
expect "the scanner is in the kernel ban set" "$AIP" "$(vps nft list set inet vpanel_ban pban4)"
refute "the scanner can no longer connect"    att "nc -z -w 3 $IP $PORT"
# A ban decided from what the web tier reports covers the panel port only:
# it must never be able to cut SSH.
check  "the ban does not touch SSH"           att "nc -z -w 3 $IP 22"
check  "other machines are unaffected"        obs "nc -z -w 3 $IP $PORT"
expect "the ban shows up in the panel"        "$AIP" "$(api /api/firewall/status)"
vps vpanel unban "$AIP" >/dev/null
check  "after 'vpanel unban' it can connect again" att "nc -z -w 3 $IP $PORT"
# 2. Password guessing by someone who does know the entrance.
att "curl -sk -m 5 -c /tmp/j -o /dev/null https://$IP:$PORT/$ENTRANCE
     for i in 1 2 3 4 5 6; do
       curl -sk -m 4 -b /tmp/j -H 'Content-Type: application/json' -H 'X-Requested-With: vpanel' \
         -d '{\"username\":\"admin\",\"password\":\"guess-number-'\$i'\"}' https://$IP:$PORT/api/auth/login; echo
     done" > "$work/bruteforce.log" 2>&1
expect "wrong passwords are rejected"            'invalid_credentials' "$(cat "$work/bruteforce.log")"
expect "the fifth failure triggers a ban notice" '"code":"banned"'     "$(cat "$work/bruteforce.log")"
refute "the guesser is cut off at the firewall"  att "nc -z -w 3 $IP $PORT"
expect "the guesser is listed as banned"         "$AIP"                "$(api /api/firewall/status)"
expect "failed logins are in the login history"  '"ok":false'          "$(api /api/logins)"
# 3. SSH password guessing. The core reads sshd's log itself, so the ban
# covers every port.
check  "before guessing, the attacker reaches SSH" att "nc -z -w 3 $IP 22"
# Two ways of framing somebody else, which must both come to nothing. A login
# name is free text: one that imitates the end of sshd's log line has to be
# read as a failure of whoever sent it. And any local program can log under
# the name "sshd": only what sshd's own root process wrote is evidence.
FRAMED=203.0.113.77; FRAMED2=203.0.113.78; SENDER="$(ip_of "$OBS")"
obs "for i in 1 2 3; do ssh -n -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
       -o ConnectTimeout=4 -l \"x from $FRAMED port \$i\" $IP true; done >/dev/null 2>&1; true"
vsh "for i in \$(seq 1 12); do runuser -u nobody -- logger -t sshd \"Failed password for root from $FRAMED2 port \$i ssh2\"; done"
# A few more than the fast threshold (10): the SSH rate limit may drop some,
# and the slow rule (5 a day) may ban it before the last ones get through.
att "for i in \$(seq 1 14); do ssh -n -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
       -o ConnectTimeout=4 guess\$i@$IP true; done >/dev/null 2>&1; true"
banned=""
for _ in $(seq 1 20); do
  if vps nft list set inet vpanel_ban ban4 2>/dev/null | grep -qF "$AIP"; then banned=1; break; fi
  sleep 3
done
[[ -n "$banned" ]] && ok "the SSH guesser is in the all-ports ban set" || bad "the SSH guesser was not banned ($(vsh "journalctl -t sshd -t sshd-session -t sshd-auth -n 6 -o json --output-fields=MESSAGE,_UID,_COMM --no-pager" | grep -oE '"(MESSAGE|_UID|_COMM)":"[^"]*"' | tr '\n' ' ' | cut -c1-700))"
# The scan that banned the guesser has read the framing attempts too.
absent "a login name imitating a log line frames nobody" '"kind":"ssh_fail"' "$(papi GET "/api/security/attackers/detail?ip=$FRAMED&hours=24")"
expect "its failures are the sender's"                  '"kind":"ssh_fail"' "$(papi GET "/api/security/attackers/detail?ip=$SENDER&hours=24")"
absent "a local program logging as sshd frames nobody"  '"kind":"ssh_fail"' "$(papi GET "/api/security/attackers/detail?ip=$FRAMED2&hours=24")"
refute "and gets nobody banned"                         vsh "nft list set inet vpanel_ban ban4 | grep -qF $FRAMED2"
refute "the SSH guesser is cut off from SSH"     att "nc -z -w 3 $IP 22"
check  "other machines still reach SSH"          obs "nc -z -w 3 $IP 22"
H="$(papi GET /api/health)"
SF="$(grep -oE '"ssh_fails":[0-9]+' <<<"$H" | cut -d: -f2)"
[[ "${SF:-0}" -ge 5 ]] && ok "the health page counts the SSH failures ($SF)" || bad "the health page counts ${SF:-no} SSH failures"
expect "and names the attacker"                  "\"ip\":\"$AIP\"" "$H"
expect "the reason is in the ban list"           'SSH' "$(api /api/firewall/status)"
expect "the ban list finds it by address"        "\"ip\":\"$AIP\"" "$(api "/api/firewall/bans?q=$AIP")"
expect "and by reason"                           "\"ip\":\"$AIP\"" "$(api '/api/firewall/bans?q=SSH&limit=200')"
expect "an address not banned is not listed"     '"total":0' "$(api '/api/firewall/bans?q=192.0.2.250')"

# ---------------------------------------------------------------------------
step "Crash recovery"
vps kill -9 "$WPID"; sleep 5
NW="$(mainpid vpanel-web)"
[[ -n "$NW" && "$NW" != 0 && "$NW" != "$WPID" ]] && ok "systemd restarted the web tier after kill -9" || bad "web tier was not restarted"
wait_panel && ok "panel answers again" || bad "panel does not answer after the web tier restart"
vps kill -9 "$CPID"; sleep 5
NC="$(mainpid vpanel-core)"
[[ -n "$NC" && "$NC" != 0 && "$NC" != "$CPID" ]] && ok "systemd restarted the core after kill -9" || bad "core was not restarted"
expect "the session survived the core restart" '"stage":"full"' "$(api /api/auth/me)"
expect "the ban survived the core restart"     "$AIP" "$(vps nft list set inet vpanel_ban pban4)"

# ---------------------------------------------------------------------------
step "Rescue CLI"
expect "'vpanel info' shows the address" ":${PORT}/${ENTRANCE}" "$(vps vpanel info)"
check  "'vpanel doctor' passes on a healthy install" vps vpanel doctor
vps vpanel firewall apply --confirm 8 >/dev/null
check  "an unconfirmed firewall change is pending"   vps test -f /etc/vpanel/nftables.nft.pending
check  "its rollback timer is armed"                 vsh 'systemctl is-active --quiet "$(cat /etc/vpanel/nftables.nft.pending.timer).timer"' 
sleep 13
refute "the change rolled back by itself"            vps test -f /etc/vpanel/nftables.nft.pending
expect "the rollback is in the audit log"            'firewall.rollback' "$(api '/api/audit?q=firewall.rollback')"
expect "the firewall is still loaded after rollback" "policy drop" "$(vps nft list table inet vpanel)"
vps vpanel firewall apply --confirm 60 >/dev/null
vps vpanel firewall confirm >/dev/null
refute "a confirmed change is no longer pending"     vps test -f /etc/vpanel/nftables.nft.pending
refute "confirming cancels the rollback timer"       vsh 'systemctl list-timers --all --no-legend | grep -q vpanel-fw-rollback' 
vps vpanel set-port 38444 >/dev/null
wait_panel 38444 && ok "set-port: panel moved to 38444" || bad "set-port: panel is not on 38444"
check  "set-port: new port is open from outside"     obs "nc -z -w 3 $IP 38444"
refute "set-port: old port is closed"                obs "nc -z -w 3 $IP $PORT"
vps vpanel set-port "$PORT" >/dev/null; wait_panel || bad "panel did not return to $PORT"
NEWPASS="$(vps vpanel reset-password | grep -oE '[A-Za-z0-9]{20}[[:space:]]*$' | grep -oE '[A-Za-z0-9]{20}' | head -1)"
expect "reset-password ends existing sessions" 'unauthorized' "$(api /api/auth/me)"
ov="$(vps bash /root/vpanel/inside.sh "$PORT" "$ENTRANCE" "$NEWPASS" 2>&1)" && ok "sign-in with the new password and existing 2FA" || bad "sign-in after reset-password failed: $ov"
refute "the old password no longer works" vps bash /root/vpanel/inside.sh "$PORT" "$ENTRANCE" "$PASS"
vps vpanel reset-2fa >/dev/null
ov="$(vps bash /root/vpanel/inside.sh "$PORT" "$ENTRANCE" "$NEWPASS" 2>&1)" && ok "after reset-2fa the next sign-in enrols again" || bad "sign-in after reset-2fa failed: $ov"
vps vpanel set-entrance >/dev/null; wait_panel
expect "set-entrance: the old entrance is dead" '404' "$(vsh "curl -sk -o /dev/null -w '%{http_code}' https://127.0.0.1:${PORT}/${ENTRANCE}")"
vps vpanel set-entrance "$ENTRANCE" >/dev/null; wait_panel

# ---------------------------------------------------------------------------
step "Reboot"
docker restart "$VPS" >/dev/null
wait_boot || bad "systemd did not come back after the reboot"
wait_panel && ok "panel is back after the reboot" || bad "panel is not back after the reboot"
check  "core active after reboot"     vps systemctl is-active --quiet vpanel-core
check  "web active after reboot"      vps systemctl is-active --quiet vpanel-web
check  "firewall active after reboot" vps systemctl is-active --quiet vpanel-firewall
expect "ruleset loaded at boot"       "policy drop" "$(vps nft list table inet vpanel 2>&1)"
expect "ban restored after reboot"    "$AIP" "$(vps nft list set inet vpanel_ban ban4 2>&1)"
refute "the attacker is still locked out" att "nc -z -w 3 $IP $PORT"
check  "everyone else can still connect"  obs "nc -z -w 3 $IP $PORT"
ov="$(vps bash /root/vpanel/inside.sh "$PORT" "$ENTRANCE" "$NEWPASS" 2>&1)" && ok "sign-in works after the reboot" || bad "sign-in after reboot failed: $ov"
expect "audit chain is still intact" '"ok":true' "$(api /api/audit/verify)"

# why <unit>: on CI, the state and the last lines of a unit that is not up.
why() {
  vps systemctl is-active --quiet "$1" && return
  local w; w="$(vsh "systemctl show $1 -p ActiveState,SubState,Result,ExecMainStatus,NRestarts; journalctl -u $1 --no-pager -n 45 -o short-monotonic; free -m; df -h / /tmp /run" 2>&1)"
  sed 's/^/   | /' <<<"$w"
  [[ "${GITHUB_ACTIONS:-}" == "true" ]] && echo "::warning title=$1 is not running ($2, Ubuntu ${UBUNTU})::$(annot <<<"$w")"
}
why mariadb "after the reboot"
check  "MariaDB is running again after the reboot"   vps systemctl is-active --quiet mariadb
expect "with the data"                              "42" "$(vsh "MYSQL_PWD='$NEWPW' mariadb -h 127.0.0.1 -u shop -N -B shop -e 'SELECT id FROM t'")"
check  "Redis is running again after the reboot"    vsh 'systemctl is-active --quiet redis-server || systemctl is-active --quiet valkey-server'
check  "the Go project is running again after the reboot" vps systemctl is-active --quiet vpanel-app-demo.service
expect "and answers"                                "testapp v2" "$(vsh "curl -s -m 5 http://127.0.0.1:8090/")"
check  "the Python project too"                     vps systemctl is-active --quiet vpanel-app-flaskapp.service
expect "and answers"                                "flask ok 3.13" "$(vsh "curl -s -m 5 http://127.0.0.1:8095/")"
check  "the Node.js project too"                    vps systemctl is-active --quiet vpanel-app-nodeapp.service
expect "and answers"                                "node ok v24" "$(vsh "curl -s -m 5 http://127.0.0.1:8096/")"
papi() { vps bash /root/vpanel/papi.sh "$PORT" "$@"; }
check  "nginx is running again after the reboot"    vps systemctl is-active --quiet nginx
expect "HTTPS still works after the reboot"         "hello-from-vpanel" "$(vsh "curl -sk -m 5 --resolve site.vpanel.test:443:127.0.0.1 https://site.vpanel.test/")"
expect "and the project's domain"                   "testapp v2" "$(vsh "curl -s -m 5 -H 'Host: app.vpanel.test' http://127.0.0.1/")"
papi elevate >/dev/null
expect "a project a website uses cannot be deleted" '"code":"invalid"' "$(papi POST /api/projects/demo/delete)"
expect "the website is deleted"                     '{}' "$(papi POST /api/sites/app/delete '{}')"
absent "its nginx file is gone"                     "app.vpanel.test" "$(vsh 'cat /etc/nginx/vpanel/*.conf')"
expect "project deleted"                            '{}' "$(papi POST /api/projects/demo/delete)"
refute "its service is gone"                        vps systemctl is-active --quiet vpanel-app-demo.service
refute "its unit file is gone"                      vps test -e /etc/systemd/system/vpanel-app-demo.service
refute "its system user is gone"                    vps id app-demo
check  "its files are kept"                         vps test -f /www/wwwroot/demo/server
expect "and handed to root, open again"             "root 755" "$(vps stat -c '%U %a' /www/wwwroot/demo)"
refute "its group is gone, though nginx was in it"  vps getent group app-demo

# ---------------------------------------------------------------------------
step "System logs, root password, firewall editing"
expect "the unit list has the panel"               '"name":"vpanel-core.service"' "$(papi GET /api/logs/units)"
expect "a unit's journal can be read"              '"unit":"vpanel-core.service"' "$(papi GET '/api/logs/system?source=unit&unit=vpanel-core.service&lines=20')"
obs "ssh -n -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=4 logcheck@$IP true >/dev/null 2>&1; true"
sleep 1
expect "the auth log has the SSH attempt"          'logcheck' "$(papi GET '/api/logs/system?source=auth&q=logcheck&lines=50')"
expect "errors only"                               '"entries":' "$(papi GET '/api/logs/system?priority=3&lines=20')"
expect "an unknown unit is refused"                '"code":"invalid"' "$(papi GET '/api/logs/system?source=unit&unit=../../etc.service')"
expect "the request log shows panel changes"       '"method":"POST"' "$(papi GET '/api/logs/requests?lines=200')"
expect "and can be searched"                       '/api/auth/elevate' "$(papi GET '/api/logs/requests?q=elevate')"
before="$(vsh 'grep ^root: /etc/shadow | cut -d: -f2')"
papi elevate >/dev/null
expect "a weak root password is refused"           '"code":"invalid"' "$(papi POST /api/system/root/password '{"password":"short"}')"
R="$(papi POST /api/system/root/password '{"generate":true}')"
RPW2="$(grep -oE '"password":"[A-Za-z0-9]{24}"' <<<"$R" | cut -d'"' -f4)"
[[ -n "$RPW2" ]] && ok "a generated root password is shown once" || bad "no generated root password ($R)"
[[ "$(vsh 'grep ^root: /etc/shadow | cut -d: -f2')" != "$before" ]] && ok "the root password changed" || bad "the root password did not change"
expect "root's password is usable"                 '"status":"P"' "$(papi GET /api/system/root)"
absent "the password is not in the audit log"      "$RPW2" "$(api '/api/audit?q=root')"
FW="$(papi GET /api/firewall/rules)"
expect "the firewall rules can be read"            '"ssh_ports":[22]' "$FW"
OIP="$(ip_of "$OBS")"
papi elevate >/dev/null
expect "a rule change goes live, pending"          '"pending":true' \
  "$(papi POST /api/firewall/rules "{\"web_ports\":[80,443],\"ssh_rate_limit\":true,\"panel_allow\":[],\"deny\":[\"$OIP\"],\"extra\":[{\"proto\":\"tcp\",\"port\":7443,\"port_end\":0,\"source\":\"\",\"comment\":\"thử\"}]}")"
expect "the new port is in the ruleset"            "7443" "$(vps nft list table inet vpanel)"
refute "a denied address is cut off"               obs "nc -z -w 3 $IP 22"
expect "undo puts the old rules back"              '"pending":false' "$(papi POST /api/firewall/rollback)"
check  "and the address is let in again"           obs "nc -z -w 3 $IP 22"
absent "the extra port is gone"                    "7443" "$(vps nft list table inet vpanel)"
papi POST /api/firewall/rules '{"web_ports":[80,443],"ssh_rate_limit":true,"panel_allow":[],"deny":[],"extra":[{"proto":"tcp","port":7443,"port_end":0,"source":"","comment":"thử"}]}' >/dev/null
expect "a confirmed change stays"                  '"pending":false' "$(papi POST /api/firewall/confirm)"
expect "and is kept"                               '"port":7443' "$(papi GET /api/firewall/rules)"
check  "no rollback timer is left"                 vsh '! systemctl list-timers --all --no-legend | grep -q vpanel-fw-rollback'
expect "/0 cannot be denied"                       '"code":"invalid"' \
  "$(papi POST /api/firewall/rules '{"web_ports":[80,443],"ssh_rate_limit":true,"panel_allow":[],"deny":["0.0.0.0/0"],"extra":[]}')"
expect "an address can be banned by hand"         '{}' "$(papi POST /api/firewall/ban "{\"ip\":\"$OIP\",\"hours\":1,\"reason\":\"thử chặn\"}")"
refute "the banned address is cut off"             obs "nc -z -w 3 $IP 22"
papi POST /api/firewall/unban "{\"ip\":\"$OIP\"}" >/dev/null
check  "and let in again after unban"              obs "nc -z -w 3 $IP 22"
papi POST /api/firewall/rules '{"web_ports":[80,443],"ssh_rate_limit":true,"panel_allow":[],"deny":[],"extra":[]}' >/dev/null
papi POST /api/firewall/confirm >/dev/null
AT="$(papi GET '/api/security/attackers?hours=24')"
expect "the attacker list has the SSH guesser"     "\"ip\":\"$AIP\"" "$AT"
expect "with what it tried"                        'guess' "$AT"
expect "and its ban"                               '"banned":true' "$AT"
expect "its history can be opened"                 '"kind":"ssh_fail"' "$(papi GET "/api/security/attackers/detail?ip=$AIP&hours=24")"
papi elevate >/dev/null
BM="$(papi POST /api/firewall/ban-many "{\"ips\":[\"$OIP\",\"127.0.0.1\",\"bad\"],\"hours\":1,\"reason\":\"thử chặn hàng loạt\"}")"
expect "several addresses can be banned at once"   '"done":1' "$BM"
expect "with a reason for each refusal"            '"ok":false' "$BM"
refute "the bulk-banned address is cut off"        obs "nc -z -w 3 $IP 22"
expect "and unbanned at once"                      '"done":1' "$(papi POST /api/firewall/unban-many "{\"ips\":[\"$OIP\"]}")"
check  "it can connect again"                      obs "nc -z -w 3 $IP 22"
# The thresholds of the automatic bans: a slow SSH scanner that stays under
# the fast rule is caught by a slower one.
expect "the ban thresholds can be read"            '"window":1440' "$(papi GET /api/security/guard)"
papi elevate >/dev/null
expect "a threshold that bans on a typo is refused" '"code":"invalid"' \
  "$(papi POST /api/security/guard '{"ssh":[{"fails":1,"window":10,"ban":15}],"panel":[{"fails":5,"window":15,"ban":15}],"probe":[{"fails":30,"window":10,"ban":15}]}')"
expect "new thresholds are saved"                  '"fails":3,"window":60,"ban":2' \
  "$(papi POST /api/security/guard '{"ssh":[{"fails":10,"window":10,"ban":15},{"fails":3,"window":60,"ban":2}],"panel":[{"fails":5,"window":15,"ban":15}],"probe":[{"fails":30,"window":10,"ban":15}]}')"
expect "and audited"                               'security.guard_settings' "$(api '/api/audit?q=guard')"
obs "for i in 1 2 3; do ssh -n -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
       -o ConnectTimeout=4 slow\$i@$IP true; sleep 4; done >/dev/null 2>&1; true"
banned=""
for _ in $(seq 1 20); do
  if vps nft list set inet vpanel_ban ban4 2>/dev/null | grep -qF "$OIP"; then banned=1; break; fi
  sleep 3
done
[[ -n "$banned" ]] && ok "a slow SSH scanner is banned by the slower rule" || bad "the slow SSH scanner was not banned"
expect "the reason names the rule"                 'trong 1 giờ' "$(api "/api/firewall/bans?q=$OIP")"
papi POST /api/firewall/unban "{\"ip\":\"$OIP\"}" >/dev/null
check  "and it can connect again after unban"      obs "nc -z -w 3 $IP 22"
papi POST /api/security/guard '{"ssh":[{"fails":10,"window":10,"ban":15},{"fails":5,"window":1440,"ban":1440}],"panel":[{"fails":5,"window":15,"ban":15},{"fails":10,"window":1440,"ban":1440}],"probe":[{"fails":30,"window":10,"ban":15},{"fails":100,"window":1440,"ban":1440}]}' >/dev/null

# ---------------------------------------------------------------------------
step "Operating system updates and reboot"
SU="$(papi GET /api/system/updates)"
expect "the system page knows the OS"              '"os":"Ubuntu' "$SU"
expect "and the running kernel"                    '"kernel_running":"' "$SU"
J="$(papi POST /api/system/updates/check | job_id)"
expect "package lists can be refreshed"            "done" "$(job_wait "$J")"
SU="$(papi GET /api/system/updates)"
grep -qE '"lists_at":[1-9]' <<<"$SU" && ok "the refresh time is known" || bad "no lists time ($(cut -c1-200 <<<"$SU"))"
papi elevate >/dev/null
expect "security updates can be installed"         '{}' "$(papi POST /api/system/upgrade '{"security_only":true}')"
for _ in $(seq 1 180); do
  SU="$(papi GET /api/system/updates 2>/dev/null)"
  grep -q '"running":false' <<<"$SU" && grep -qE '"finished":[1-9]' <<<"$SU" && break
  sleep 5
done
expect "the upgrade finished well"                 '"mode":"security"' "$SU"
if grep -q '"ok":true' <<<"$SU"; then ok "it succeeded"; else
  bad "the upgrade failed: $(grep -oE '"error":".{0,300}' <<<"$SU")"
  why mariadb "after the upgrade"
  [[ "${GITHUB_ACTIONS:-}" == "true" ]] && echo "::warning title=upgrade log (Ubuntu ${UBUNTU})::$(papi GET '/api/system/upgrade/log?lines=60' | sed 's/\\n/\n/g' | annot)"
fi
expect "its log is in the panel"                   'apt-get' "$(papi GET '/api/system/upgrade/log?lines=2000')"
expect "it ran outside the panel"                  'system.upgrade' "$(api '/api/audit?q=system.upgrade')"
check  "the panel is still up"                     vps systemctl is-active --quiet vpanel-core
grep -qE '"reboot_at":[1-9]' <<<"$(papi POST /api/system/reboot '{"delay_sec":900}')" \
  && ok "a reboot can be scheduled" || bad "no reboot scheduled"
check  "with a timer outside the panel"            vsh 'systemctl list-timers --all --no-legend | grep -q vpanel-reboot'
papi POST /api/system/reboot/cancel >/dev/null
refute "and cancelled"                             vsh 'systemctl list-timers --all --no-legend | grep -q vpanel-reboot'
expect "the schedule is gone"                      '"reboot_at":0' "$(papi GET /api/system/updates)"

# ---------------------------------------------------------------------------
step "Updating the panel from the panel"
# A local folder stands in for GitHub: the core reads releases from it when
# VPANEL_UPDATE_DIR is set in its unit (which only root can do).
vsh 'R=/root/fake-release; mkdir -p $R/v0.0.2-it $R/v0.0.3-it
     install -m 755 /root/vpanel/vpanel-next $R/v0.0.2-it/vpanel-linux-amd64
     echo "0000000000000000000000000000000000000000000000000000000000000000  vpanel-linux-amd64" > $R/v0.0.2-it/SHA256SUMS
     echo v0.0.2-it > $R/latest
     mkdir -p /etc/systemd/system/vpanel-core.service.d
     printf "[Service]\nEnvironment=VPANEL_UPDATE_DIR=$R\n" > /etc/systemd/system/vpanel-core.service.d/90-test-updates.conf
     systemctl daemon-reload && systemctl restart vpanel-core'
wait_panel || bad "panel did not come back after the core restart"
# upd_wait <job>: done/failed, or "restarted" when the panel restarted before
# the job could be read (jobs live in the core's memory).
upd_wait() {
  local r st
  for _ in $(seq 1 180); do
    r="$(papi GET "/api/jobs/$1" 2>/dev/null)"
    st="$(grep -oE '"state":"[a-z]+"' <<<"$r" | head -1 | cut -d'"' -f4)"
    if [[ -n "$st" && "$st" != "running" ]]; then echo "$st"; return; fi
    if grep -q '"code":"not_found"' <<<"$r"; then echo "restarted"; return; fi
    sleep 1
  done
  echo "timeout"
}
for _ in $(seq 1 30); do
  U="$(papi GET '/api/update?refresh=1' 2>/dev/null)"
  grep -q '"current"' <<<"$U" && break
  sleep 1   # the web tier is up before the core is
done
expect "the panel sees the newer release"          '"current":"0.0.1-it","latest":"v0.0.2-it","available":true' "$U"
expect "and can update itself"                     '"supported":true' "$U"
papi elevate >/dev/null
J="$(papi POST /api/update/apply '{"version":"v0.0.2-it"}' | job_id)"
expect "a release whose checksum does not match is refused" "failed" "$(job_wait "$J" 2>/dev/null)"
expect "with the reason"                           'SHA-256' "$(papi GET "/api/jobs/$J")"
expect "and nothing was installed"                 "0.0.1-it" "$(vps vpanel version)"
vsh 'cd /root/fake-release/v0.0.2-it && sha256sum vpanel-linux-amd64 > SHA256SUMS'
J="$(papi POST /api/update/apply '{"version":"v0.0.2-it"}' | job_id)"
st="$(upd_wait "$J")"
[[ "$st" == "done" || "$st" == "restarted" ]] && ok "the update downloads, checks and installs the release ($st)" || bad "update job: $st ($(papi GET "/api/jobs/$J" | tail -c 400))"
U=""
for _ in $(seq 1 60); do
  U="$(papi GET /api/update 2>/dev/null)"
  grep -q '"current":"0.0.2-it"' <<<"$U" && grep -q '"finished":[1-9]' <<<"$U" && break
  sleep 3
done
expect "the panel restarted on the new version"    '"current":"0.0.2-it"' "$U"
expect "and the update reports success"            '"ok":true' "$U"
expect "the new binary is installed"               "0.0.2-it" "$(vps vpanel version)"
expect "the previous one is kept for a rollback"   "0.0.1-it" "$(vps /usr/local/bin/vpanel.prev version)"
check  "core active after the update"              vps systemctl is-active --quiet vpanel-core
check  "web active after the update"               vps systemctl is-active --quiet vpanel-web
expect "the session survived the update"           '"stage":"full"' "$(api /api/auth/me)"
expect "the update is in the audit log"            'panel.update' "$(api '/api/audit?q=panel.update')"
# A release that installs but does not run: the previous version must come back.
vsh 'R=/root/fake-release; printf "#!/bin/sh\necho 0.0.3-it\n" > $R/v0.0.3-it/vpanel-linux-amd64
     chmod 755 $R/v0.0.3-it/vpanel-linux-amd64
     (cd $R/v0.0.3-it && sha256sum vpanel-linux-amd64 > SHA256SUMS); echo v0.0.3-it > $R/latest'
expect "a broken newer release is offered"         '"latest":"v0.0.3-it","available":true' "$(papi GET '/api/update?refresh=1')"
papi elevate >/dev/null
J="$(papi POST /api/update/apply '{"version":"v0.0.3-it"}' | job_id)"
st="$(upd_wait "$J")"
[[ "$st" == "done" || "$st" == "restarted" ]] && ok "it is installed like any other ($st)" || bad "update job: $st ($(papi GET "/api/jobs/$J" | tail -c 400))"
U=""
for _ in $(seq 1 90); do
  U="$(papi GET /api/update 2>/dev/null)"
  grep -q '"rolled_back":true' <<<"$U" && break
  sleep 3
done
expect "it did not come up, so it was rolled back" '"rolled_back":true' "$U"
expect "the panel runs the previous version"       '"current":"0.0.2-it"' "$U"
expect "the binary on disk is the previous one"    "0.0.2-it" "$(vps vpanel version)"
check  "core active after the rollback"            vps systemctl is-active --quiet vpanel-core
check  "web active after the rollback"             vps systemctl is-active --quiet vpanel-web
expect "the health page reports the failed update" '"key":"sys:panel-update"' "$(papi GET /api/health)"
expect "the failure is in the audit log"           'đã quay lại bản cũ' "$(api '/api/audit?q=panel.update')"
vsh 'rm -f /etc/systemd/system/vpanel-core.service.d/90-test-updates.conf; systemctl daemon-reload'

# ---------------------------------------------------------------------------
step "Footprint"
# Counted: anonymous memory (heap, stacks), what the panel really takes from
# the VPS. VmRSS also counts pages of the binary itself (code, the embedded
# UI), which are shared, file-backed and dropped first under pressure; it is
# printed, not judged.
total=0
for u in vpanel-core vpanel-web; do
  read -r anon rss <<<"$(vsh "awk '/RssAnon/{a=\$2} /VmRSS/{r=\$2} END{print a, r}' /proc/\$(systemctl show -p MainPID --value $u)/status" | tr -d '\r')"
  printf '   %-12s %6s kB own memory, %6s kB resident with the binary\n' "$u" "$anon" "$rss"
  total=$((total + anon))
done
[[ $total -lt 60000 ]] && ok "both tiers together: $((total / 1024)) MB of own memory (target < ~40-60 MB)" || bad "panel uses $((total / 1024)) MB of own memory"

# ---------------------------------------------------------------------------
# On GitHub Actions, surface the outcome as annotations: they can be read
# without opening the log (one line per message, %0A for line breaks).
if [[ "${GITHUB_ACTIONS:-}" == "true" ]]; then
  echo "::notice title=vpanel doctor on Ubuntu ${UBUNTU}::$(vps vpanel doctor 2>&1 | annot)"
  echo "::notice title=MariaDB option files on Ubuntu ${UBUNTU}::$(vsh 'echo "my.cnf -> $(readlink -f /etc/mysql/my.cnf)"; grep -hvE "^[#;]|^$" /etc/mysql/my.cnf | head -8; ls -l /etc/mysql/mariadb.conf.d/ /etc/mysql/conf.d/ 2>&1 | grep -v "^total"; update-alternatives --query my.cnf 2>&1 | grep -E "^(Value|Best)"; echo "--- mariadbd --print-defaults:"; mariadbd --print-defaults 2>&1 | tr " " "\n" | grep -iE "buffer_pool|infile|secure|bind|connect_errors" | tr "\n" " "; echo; systemctl cat mariadb 2>/dev/null | grep -E "^(ExecStart|Environment|User)="' 2>&1 | annot)"
  if [[ $FAILED -gt 0 ]]; then
    echo "::error title=Integration on Ubuntu ${UBUNTU} - ${FAILED} check(s) failed::${FAILS}"
    echo "::warning title=service logs (Ubuntu ${UBUNTU})::$(vsh 'journalctl -u vpanel-core -u vpanel-web -u vpanel-firewall --no-pager -n 40 -o cat' 2>&1 | annot)"
    echo "::warning title=installer output (Ubuntu ${UBUNTU})::$(printf '%s' "${log:-}" | annot)"
  fi
fi

echo
if [[ $FAILED -eq 0 ]]; then echo "ALL CHECKS PASSED"; else echo "$FAILED CHECK(S) FAILED"; fi
exit $(( FAILED > 0 ))
