#!/bin/bash
# Seeding helpers for the local screenshot server. Source it.
S="${SCREENS_WORK:?set SCREENS_WORK to the stack work directory; run.sh does}"
B=http://localhost:8090

# setaddr BROWSER CLIENT ADDRS: what the proxy stamps and substitutes.
setaddr() { curl -s "$B/__screens?browser=$1&client=$2&addrs=$3" >/dev/null; }

# login USER: a session for USER in $S/jars/USER.
login() {
  local jar=$S/jars/$1
  rm -f "$jar"
  local authz
  authz=$(curl -s -c "$jar" -b "$jar" -o /dev/null -w '%{redirect_url}' "$B/auth/login?return_to=/dashboard")
  local cb
  cb=$(curl -s -o /dev/null -w '%{redirect_url}' -X POST --data-urlencode "username=$1" "$authz")
  curl -s -c "$jar" -b "$jar" -o /dev/null -w '%{http_code}\n' -L "$cb"
}

# api USER METHOD PATH [JSON]
api() {
  local jar=$S/jars/$1
  if [ -n "${4:-}" ]; then
    curl -s -b "$jar" -c "$jar" -X "$2" -H 'Content-Type: application/json' -H 'Sec-Fetch-Site: same-origin' -H 'Origin: http://localhost:8090' --data "$4" "$B$3"
  else
    curl -s -b "$jar" -c "$jar" -X "$2" -H 'Sec-Fetch-Site: same-origin' -H 'Origin: http://localhost:8090' "$B$3"
  fi
}

# cli ARGS...: the real client in a throwaway HOME, backgrounded; prints the request id.
cli() {
  local out=$S/cli/run.$$.$RANDOM
  env -u SSH_AUTH_SOCK HOME=$S/cli "$S/bin/ssoossh" -c "$S/cli/ssoossh.yaml" "$@" > "$out" 2>&1 &
  for _ in $(seq 1 50); do
    if grep -q '/approve/' "$out"; then grep -o '/approve/[0-9a-f-]*' "$out" | head -1 | cut -d/ -f3; echo "$out" > "$S/cli/last"; return; fi
    sleep 0.2
  done
  cat "$out" >&2
}
