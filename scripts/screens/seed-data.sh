#!/bin/bash
# Seeds a fresh screenshot stack with the data the user-docs pictures show,
# then records the ids the shot list opens in $SCREENS_WORK/ids.env.
# run.sh calls it once, against an empty database, with every service up.
set -euo pipefail

source "$(dirname "$0")/seed.sh"
mkdir -p "$S/cli/svc" "$S/nss" "$S/pam" "$S/jars"

CLIENV=(env -u SSH_AUTH_SOCK "HOME=$S/cli")
ME=198.51.100.23   # the approver's browser
SOC=198.51.100.61  # jdoe's browser

# json PATH: reads a field from the JSON on stdin, e.g. json data.key.id
json() { python3 -c 'import json,sys
v=json.load(sys.stdin)
for k in sys.argv[1].split("."): v=v[k]
print(v)' "$1"; }

# approve USER ID BODY: fails loudly, since a refusal here leaves a gap in the pictures.
approve() {
  local r; r=$(api "$1" POST "/api/certs/requests/$2/approve" "$3")
  grep -q '"error":null' <<<"$r" || { echo "approve $2 by $1: $r" >&2; exit 1; }
}

# code_from_last: the enrollment code the last `cli service enroll` printed.
code_from_last() {
  local f; f=$(cat "$S/cli/last")
  for _ in $(seq 1 25); do
    grep -q 'enrollment code is:' "$f" && break; sleep 0.2
  done
  grep -o 'enrollment code is: [0-9a-f-]*' "$f" | awk '{print $4}'
}

# wait_for WHAT CMD...: polls CMD every 5s for up to 3 minutes, the time two
# NSS syncs take at the stack's intervals.
wait_for() {
  local what=$1; shift
  for _ in $(seq 1 36); do "$@" && return; sleep 5; done
  echo "seed: gave up waiting for $what; see $S/srv/ssoosshd.log" >&2
  exit 1
}
has_tbrown() { api mnestor GET '/api/admin/nss/users?q=tbrown' | grep -q '"name":"tbrown"'; }
tbrown_pending() { api mnestor GET /api/admin/nss/pending-id-changes | grep -q tbrown; }

# retrieve CODE KEY FROM: one service retrieval, seen by the server as FROM.
retrieve() {
  setaddr "$ME" "$3" x
  "${CLIENV[@]}" "$S/bin/ssoossh" -c "$S/cli/ssoossh.yaml" service retrieve \
    --code "$1" --key "$2" --force >/dev/null 2>&1 || true
  sleep 1
}

echo "== sign in everyone, so the Users page has six rows"
setaddr "$ME" x x; login mnestor >/dev/null
for u in jdoe asmith rpatel kchen lgarcia; do
  setaddr "198.51.100.$((RANDOM % 200 + 10))" x x; login "$u" >/dev/null
done

echo "== user certificates, and one denied request"
setaddr "$ME" 203.0.113.25 "203.0.113.25/24,2001:db8:4f2a:10::25/64"
for spec in 'mnestor|["mnestor","root"]' 'jdoe|["jdoe","deploy"]' 'asmith|["asmith"]' \
            'mnestor|["mnestor"]' 'rpatel|["rpatel"]'; do
  id=$(cli ssh login --force)
  approve "${spec%%|*}" "$id" "{\"principals\":${spec#*|}}"
  sleep 1
done
id=$(cli ssh login --force)
api lgarcia POST "/api/certs/requests/$id/deny" >/dev/null

echo "== svc-backup: pinned and locked to 203.0.113.0/24, four retrievals and one refused"
setaddr "$ME" 203.0.113.40 "203.0.113.40/24,2001:db8:4f2a:10::40/64"
id=$(cli service enroll --key "$S/cli/svc/id_backup" --extensions permit-pty)
approve mnestor "$id" '{"service_account":"svc-backup","notification_email":"backup-oncall@example.com","source_address_pin":["203.0.113.40/32","2001:db8:4f2a:10::40/128"],"retrieval_networks":["203.0.113.0/24"]}'
BACKUP=$(code_from_last)
for from in 203.0.113.40 203.0.113.41 203.0.113.40 203.0.113.40 192.0.2.77; do
  retrieve "$BACKUP" "$S/cli/svc/id_backup" "$from"
done

echo "== svc-deploy, and svc-monitor approved by jdoe"
setaddr "$ME" 203.0.113.52 "203.0.113.52/24,2001:db8:4f2a:20::52/64"
id=$(cli service enroll --key "$S/cli/svc/id_deploy")
approve mnestor "$id" '{"service_account":"svc-deploy","notification_email":"deploy-team@example.com"}'
DEPLOY=$(code_from_last)
retrieve "$DEPLOY" "$S/cli/svc/id_deploy" 203.0.113.52
retrieve "$DEPLOY" "$S/cli/svc/id_deploy" 203.0.113.52
setaddr "$SOC" 203.0.113.70 "203.0.113.70/24"
id=$(cli service enroll --key "$S/cli/svc/id_monitor")
approve jdoe "$id" '{"service_account":"svc-monitor","source_address_pin":["203.0.113.0/24"]}'
sleep 2

echo "== fleet keys by kchen, with lookups, and web-fleet mid-rotation"
setaddr "$ME" x x
for spec in "web-fleet|ops|Web servers in the DMZ" "db-fleet|dba|Postgres hosts" "build-runners|devs|CI runners"; do
  n=${spec%%|*}; rest=${spec#*|}; g=${rest%%|*}; d=${rest#*|}
  api kchen POST /api/nss/keys "{\"name\":\"$n\",\"group_name\":\"$g\",\"description\":\"$d\",\"notification_email\":\"ops@example.com\"}" > "$S/nss/$n.json"
  json data.secret < "$S/nss/$n.json" > "$S/nss/$n.secret"
done
kid() { json data.key.id < "$S/nss/$1.json"; }
# look KEY SECRETFILE PATH: one host lookup with a fleet key.
look() {
  curl -s -o /dev/null -H "X-Ssoossh-Key-Id: $1" -H "X-Ssoossh-Key-Secret: $(cat "$2")" "$B$3"
}
WEB=$(kid web-fleet); DB=$(kid db-fleet)
for h in 10 11 12 13; do
  setaddr "203.0.113.$h" x x
  for u in jdoe asmith mnestor nobody; do look "$WEB" "$S/nss/web-fleet.secret" "/api/nss/user/name/$u"; done
  look "$WEB" "$S/nss/web-fleet.secret" /api/nss/group/name/ops
done
for h in 30 31; do
  setaddr "203.0.113.$h" x x
  for u in rpatel svc-backup; do look "$DB" "$S/nss/db-fleet.secret" "/api/nss/user/name/$u"; done
  look "$DB" "$S/nss/db-fleet.secret" /api/nss/group/gid/20004
done
setaddr "$ME" x x
cp "$S/nss/web-fleet.secret" "$S/nss/web-fleet.old"
api kchen POST "/api/nss/keys/$WEB/rotate" '{}' | json data.secret > "$S/nss/web-fleet.secret"
# .10 and .11 switch, .12 stays on the old secret, .13 goes quiet: one host per report bucket.
for h in 10 11; do
  setaddr "203.0.113.$h" x x
  look "$WEB" "$S/nss/web-fleet.secret" /api/nss/user/name/jdoe
  look "$WEB" "$S/nss/web-fleet.secret" /api/nss/group/name/ops
done
setaddr 203.0.113.12 x x; look "$WEB" "$S/nss/web-fleet.old" /api/nss/user/name/jdoe
setaddr "$ME" x x

echo "== lgarcia disabled and svc-monitor expired, both by jdoe"
setaddr "$SOC" x x
LG=$(api jdoe GET '/api/admin/users?q=lgarcia' | python3 -c 'import json,sys
print([u for u in json.load(sys.stdin)["data"]["users"] if u["username"]=="lgarcia"][0]["id"])')
api jdoe PATCH "/api/admin/users/$LG/disable" '{"reason":"Laptop reported stolen, ticket SEC-1042"}' >/dev/null
MON=$(api jdoe GET /api/admin/enrollments | python3 -c 'import json,sys
d=json.load(sys.stdin)["data"]; l=d.get("enrollments", d)
print([e for e in l if e.get("service_account")=="svc-monitor"][0]["id"])')
api jdoe PATCH "/api/admin/enrollments/$MON/expire" '{"reason":"Monitoring agent replaced by the new collector"}' >/dev/null
setaddr "$ME" x x

echo "== a PAM certificate (sudo on web01) and a console one (kiosk03)"
[ -f "$S/pam/k" ] || ssh-keygen -q -t ecdsa -b 384 -N '' -f "$S/pam/k"
PK=$(cat "$S/pam/k.pub")
pam_body() { python3 -c 'import json,sys; d=json.loads(sys.argv[2]); d["public_key"]=sys.argv[1]; print(json.dumps(d))' "$PK" "$1"; }
setaddr "$ME" 203.0.113.15 x
id=$(curl -s -A 'ssoossh/1.8.0' -H 'Content-Type: application/json' --data "$(pam_body '{"username":"mnestor","hostname":"web01.example.com","pam_service":"sudo","tty":"/dev/pts/2","requesting_user":"mnestor","process":"sudo systemctl restart nginx","client":"pam_ssoossh-c/v1.2.0","machine_id":"4c1f0e9b2a7d4e5f8a6b3c2d1e0f9a8b","os":"linux","mode":"browser"}')" "$B/api/certs/pam" | json data.request_id)
setaddr "$ME" x x; approve mnestor "$id" '{}'
setaddr "$ME" 203.0.113.33 x
r=$(curl -s -A 'ssoossh/1.8.0' -H 'Content-Type: application/json' --data "$(pam_body '{"username":"mnestor","hostname":"kiosk03.example.com","pam_service":"login","tty":"/dev/tty1","client":"pam_ssoossh-c/v1.2.0","machine_id":"9a8b7c6d5e4f30211203f4e5d6c7b8a9","os":"linux","mode":"console"}')" "$B/api/certs/console")
setaddr "$ME" x x
api mnestor POST /api/certs/requests/resolve-code "{\"code\":\"$(json data.user_code <<<"$r")\"}" >/dev/null
approve mnestor "$(json data.request_id <<<"$r")" '{}'

echo "== pending uid change for tbrown (waits for the NSS sync)"
wait_for "the NSS sync to store tbrown" has_tbrown
stored=$(api mnestor GET '/api/admin/nss/users?q=tbrown' | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["accounts"][0]["uid"])')
# The pending change only appears for a row already stored, so flip whatever uid it has.
new=$([ "$stored" = 10007 ] && echo 10107 || echo 10007)
docker exec -i "${SCREENS_LDAP:?set by run.sh}" ldapmodify -x -H ldap://localhost -D cn=admin,dc=example,dc=com -w test >/dev/null <<EOF
dn: uid=tbrown,ou=people,dc=example,dc=com
changetype: modify
replace: uidNumber
uidNumber: $new
EOF
wait_for "the pending uid change" tbrown_pending

echo "== a manual LDAP sync, so the Directory page has a last pass"
api mnestor POST /api/admin/ldap/sync '{"dry_run":false,"reason":"Weekly check after the contractor import"}' >/dev/null

echo "== two fresh user certificates, so the dashboard leads with them"
setaddr "$ME" 203.0.113.25 "203.0.113.25/24,2001:db8:4f2a:10::25/64"
for p in '["mnestor"]' '["mnestor","deploy"]'; do
  id=$(cli ssh login --force); approve mnestor "$id" "{\"principals\":$p}"; sleep 2
done
setaddr "$ME" x x

# The shot lists open these pages; shots/run.sh fills them in.
DB="$S/srv/ssoossh.db"
{
  echo "PAMCERT=$(sqlite3 "$DB" "select id from certificates where type='pam' limit 1")"
  echo "BACKUPENR=$(sqlite3 "$DB" "select id from enrollments where service_account='svc-backup' limit 1")"
  echo "JDOE=$(sqlite3 "$DB" "select id from users where username='jdoe'")"
  echo "WEBKEY=$WEB"
} > "$S/ids.env"
if grep -q '=$' "$S/ids.env"; then echo "an id is missing:" >&2; cat "$S/ids.env" >&2; exit 1; fi

echo "seeded."
