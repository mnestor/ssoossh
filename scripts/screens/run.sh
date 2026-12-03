#!/usr/bin/env bash
#
# Retakes the user-docs screenshots: builds the stack, starts it on fixed
# loopback ports, seeds it, captures every shot in shots.json into user-docs/,
# and stops it again. See README.md in this directory.
#
# Usage: scripts/screens/run.sh
#   ONLY=dashboard,history scripts/screens/run.sh   # some shots only
#   SCREENS_WORK=/path scripts/screens/run.sh       # reuse a seeded work dir
#   KEEP=1 scripts/screens/run.sh                   # leave the stack running
#   SCREENS_DOCS=/tmp/docs scripts/screens/run.sh   # write somewhere else
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
work=${SCREENS_WORK:-$(mktemp -d "${TMPDIR:-/tmp}/ssoossh-screens.XXXXXX")}
work=$(cd "$work" && pwd -P)
export SCREENS_WORK=$work
ldap=ssoossh-screens-ldap
export SCREENS_LDAP=$ldap
docs=${SCREENS_DOCS:-$repo/user-docs}

for tool in docker sqlite3 ssh-keygen curl python3; do
  command -v "$tool" >/dev/null || { echo "run.sh: $tool is required" >&2; exit 1; }
done
# The ports are fixed: the redaction rules and the seeded URLs name them.
for port in 8081 8090 9000 2525 3389; do
  if lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1; then
    echo "run.sh: port $port is in use; stop whatever holds it first" >&2
    exit 1
  fi
done

echo "== build (work dir $work)"
mkdir -p "$work"/{bin,srv,cli,mail,jars,nss,pam}
# A stale bundle would picture old markup, so rebuild it when its sources changed.
make -C "$repo" --no-print-directory server/frontend/dist/index.html
version=$(git -C "$repo" describe --tags --abbrev=0 2>/dev/null || echo v0.0.0)
ld="-X github.com/mnestor/ssoossh/internal/version.Version=${version#v} -X github.com/mnestor/ssoossh/internal/version.Commit=$(git -C "$repo" rev-parse --short HEAD)"
(cd "$repo" && go build -ldflags "$ld" -o "$work/bin/" ./cmd/ssoosshd ./cmd/ssoossh)
(cd "$repo" && go build -tags screens -o "$work/bin/" ./scripts/screens/cmd/...)
docker build -q -t "$ldap" "$here/ldap" >/dev/null

sed "s|__STACK__|$work|g" "$here/ssoosshd.yaml.in" > "$work/srv/ssoosshd.yaml"
cp "$here/ssoossh.yaml" "$work/cli/ssoossh.yaml"
[ -f "$work/srv/ca" ] || ssh-keygen -q -t ed25519 -N '' -C screens-ca -f "$work/srv/ca"

pids=()
stop() {
  if [ "${KEEP:-}" = 1 ]; then
    echo "== left running (KEEP=1): pids ${pids[*]}, container $ldap"
    return
  fi
  for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done
  docker rm -f "$ldap" >/dev/null 2>&1 || true
}
trap stop EXIT

echo "== start"
docker rm -f "$ldap" >/dev/null 2>&1 || true
docker run -d --name "$ldap" -p 127.0.0.1:3389:389 "$ldap" >/dev/null
"$work/bin/idp" -listen 127.0.0.1:9000 -people "$here/people.json" >"$work/idp.log" 2>&1 &
pids+=($!)
"$work/bin/proxy" -listen 127.0.0.1:8090 -root "$work" >"$work/proxy.log" 2>&1 &
pids+=($!)
"$work/bin/smtpsink" -listen 127.0.0.1:2525 -dir "$work/mail" >"$work/smtp.log" 2>&1 &
pids+=($!)
# slapd takes a moment to load the seed; ssoosshd's first sync needs it.
for _ in $(seq 1 30); do
  docker exec "$ldap" ldapsearch -x -H ldap://localhost -b dc=example,dc=com -s base >/dev/null 2>&1 && break
  sleep 1
done
"$work/bin/ssoosshd" --config "$work/srv/ssoosshd.yaml" >>"$work/srv/ssoosshd.log" 2>&1 &
pids+=($!)
for _ in $(seq 1 60); do
  curl -sf http://localhost:8090/readyz >/dev/null && break
  sleep 1
done
curl -sf http://localhost:8090/readyz >/dev/null || { echo "run.sh: ssoosshd is not ready; see $work/srv/ssoosshd.log" >&2; exit 1; }

if [ -f "$work/ids.env" ]; then
  echo "== seed: already seeded"
else
  echo "== seed"
  "$here/seed-data.sh"
fi

echo "== pending requests for the approval pages"
# Approval links expire in minutes, so these are made fresh on every run.
source "$here/seed.sh"
setaddr 198.51.100.23 203.0.113.25 "203.0.113.25/24,2001:db8:4f2a:10::25/64"
userreq=$(cli ssh login --force)
setaddr 198.51.100.23 203.0.113.40 "203.0.113.40/24,2001:db8:4f2a:10::40/64,2001:db8:4f2a:10:5c1e:9b27:3d4a:8f10/64,2001:db8:4f2a:10:a3f2:61c0:7e9d:2b45/64,2001:db8:4f2a:10:18d4:c7e2:905f:6a3b/64,2001:db8:4f2a:10:e07b:4c19:b2d6:5f81/64"
rm -f "$work/cli/svc/id_reports" "$work/cli/svc/id_reports.pub"
svcreq=$(cli service enroll --key "$work/cli/svc/id_reports" --extensions permit-pty)
setaddr 198.51.100.23 x x
printf 'USERREQ=%s\nSVCREQ=%s\n' "$userreq" "$svcreq" > "$work/pending.env"

echo "== capture"
"$work/bin/shots" -shots "$here/shots.json" -ids "$work/ids.env" -ids "$work/pending.env" \
  -docs "$docs" -root "$work" ${ONLY:+-only "$ONLY"}
echo "== done. Work dir kept for retakes: SCREENS_WORK=$work"
