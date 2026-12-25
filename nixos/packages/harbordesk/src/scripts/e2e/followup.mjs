import fs from 'node:fs';
import crypto from 'node:crypto';
import { copy, remote } from './vm.mjs';

// Focused follow-up. Never use the production service, database or Samba share.
const root = '/srv/storage/harbordesk-audit-20261224-096';
const unit = 'harbordesk-audit-smb-096';
const password = crypto.randomBytes(24).toString('hex');
const smbConfig = JSON.stringify({host:'127.0.0.1',port:1446,share:'audit',username:'harbordesk',password});
const suites = ['fsops','smbclient','storage'];
let prepared = false;
try {
  remote(`test ! -e '${root}'
test ! -e '/run/systemd/system/${unit}.service'
install -d -m 0755 -o admin -g users '${root}'
`);
  prepared = true;
  for (const suite of suites) copy(`bin/audit-096-${suite}.test`, `${root}/${suite}.test`);
  const output = remote(`set -euo pipefail
root='${root}'
samba=$(dirname "$(readlink /proc/$(systemctl show samba-smbd -p MainPID --value)/exe)")
install -d -m 0700 "$root/smb" "$root/smb/private" "$root/smb/lock" "$root/smb/state" "$root/smb/cache" "$root/smb/run"
install -d -m 0770 -o harbordesk -g harbordesk "$root/share"
cat > "$root/smb/smb.conf" <<EOF
[global]
workgroup = WORKGROUP
security = user
server min protocol = SMB3
interfaces = 127.0.0.1
bind interfaces only = yes
smb ports = 1446
passdb backend = tdbsam:$root/smb/private/passdb.tdb
private dir = $root/smb/private
lock directory = $root/smb/lock
state directory = $root/smb/state
cache directory = $root/smb/cache
pid directory = $root/smb/run
log file = $root/smb/log.%m
[audit]
path = $root/share
read only = no
valid users = harbordesk
EOF
printf '%s\\n' '${password}' '${password}' | "$samba/smbpasswd" -s -a harbordesk -c "$root/smb/smb.conf" >/dev/null
cat > /run/systemd/system/${unit}.service <<EOF
[Unit]
Description=HarborDesk disposable archive regression test
[Service]
Type=simple
ExecStart=$samba/smbd --foreground --no-process-group --configfile=$root/smb/smb.conf
EOF
systemctl daemon-reload
systemctl start '${unit}'
for attempt in $(seq 1 50); do
  if (echo > /dev/tcp/127.0.0.1/1446) 2>/dev/null; then break; fi
  sleep 0.1
done
chmod 0755 "$root"/*.test
for suite in fsops smbclient storage; do
  echo "SUITE $suite"
  runuser -u harbordesk -- env HARBORDESK_TEST_SMB_CONFIG='${smbConfig}' "$root/$suite.test" -test.v
done
systemctl is-active harbordesk
curl --fail --silent http://127.0.0.1:8090/healthz
`);
  fs.writeFileSync('docs/validation/followup-linux-tests.log', output);
  process.stdout.write(output);
} finally {
  if (prepared) {
    const result = remote(`set -euo pipefail
root='${root}'
test "$root" = /srv/storage/harbordesk-audit-20261224-096
systemctl stop '${unit}' 2>/dev/null || true
rm -f '/run/systemd/system/${unit}.service'
systemctl daemon-reload
rm -rf -- "$root"
rm -f /tmp/harbordesk-audit-096-fsops-before.test
echo FOLLOWUP_RESOURCES_REMOVED
systemctl is-active harbordesk
curl --fail --silent http://127.0.0.1:8090/healthz
`);
    fs.writeFileSync('docs/validation/followup-cleanup.log', result);
    process.stdout.write(result);
  }
}
