#!/bin/sh
set -eu
conf=/etc/ldap/screens.conf; data=/var/lib/ldap-screens
mkdir -p "$data" /run/slapd
cat >"$conf" <<EOC
include /etc/ldap/schema/core.schema
include /etc/ldap/schema/cosine.schema
include /etc/ldap/schema/nis.schema
include /etc/ldap/schema/inetorgperson.schema
pidfile /run/slapd/s.pid
modulepath /usr/lib/ldap
moduleload back_mdb
database mdb
maxsize 104857600
suffix "dc=example,dc=com"
rootdn "cn=admin,dc=example,dc=com"
rootpw test
directory $data
index objectClass eq
index uid,uidNumber,gidNumber,memberUid eq
EOC
acct() { # name uid display mail [extra...]
  n=$1; u=$2; d=$3; m=$4; shift 4
  printf 'dn: uid=%s,ou=people,dc=example,dc=com\nobjectClass: inetOrgPerson\nobjectClass: posixAccount\nuid: %s\ncn: %s\nsn: %s\ndisplayName: %s\nuidNumber: %s\ngidNumber: %s\nhomeDirectory: /home/%s\nloginShell: /bin/bash\n' "$n" "$n" "$d" "$n" "$d" "$u" "$u" "$n"
  [ -n "$m" ] && printf 'mail: %s\n' "$m"
  for l in "$@"; do echo "$l"; done; echo
}
grp() { # name gid members...
  n=$1; g=$2; shift 2
  printf 'dn: cn=%s,ou=groups,dc=example,dc=com\nobjectClass: posixGroup\ncn: %s\ngidNumber: %s\n' "$n" "$n" "$g"
  for m in "$@"; do echo "memberUid: $m"; done; echo
}
{
printf 'dn: dc=example,dc=com\nobjectClass: dcObject\nobjectClass: organization\ndc: example\no: Example Corp\n\n'
printf 'dn: ou=people,dc=example,dc=com\nobjectClass: organizationalUnit\nou: people\n\n'
printf 'dn: ou=groups,dc=example,dc=com\nobjectClass: organizationalUnit\nou: groups\n\n'
acct mnestor 10001 "Mike Nestor" mike@example.com
acct jdoe 10002 "Jane Doe" jane@example.com
acct asmith 10003 "Alex Smith" alex@example.com
acct rpatel 10004 "Riya Patel" riya@example.com
acct kchen 10005 "Kai Chen" kai@example.com
acct lgarcia 10006 "Luis Garcia" luis@example.com
acct tbrown 10007 "Tom Brown" tom@example.com
acct mwilson 10008 "Mia Wilson" mia@example.com "employeeType: disabled"
acct svc-backup 15001 "Backup service" ""
acct svc-deploy 15002 "Deploy pipeline" ""
acct svc-monitor 15003 "Monitoring agent" ""
acct contractor1 10050 "Contractor One" ""
acct contractor2 10050 "Contractor Two" ""
grp ssh-users 20001 mnestor jdoe asmith rpatel kchen lgarcia tbrown
grp devs 20002 mnestor asmith lgarcia svc-deploy
grp ops 20003 mnestor jdoe kchen svc-backup svc-monitor
grp dba 20004 rpatel svc-backup
grp ssoossh-admins 20010 mnestor
grp soc 20011 jdoe
grp auditors 20012 rpatel
grp nss-key-admins 20013 kchen
} >/tmp/seed.ldif
slapadd -q -f "$conf" -l /tmp/seed.ldif
exec slapd -f "$conf" -h "ldap:///" -d 0
