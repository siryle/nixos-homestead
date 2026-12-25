import fs from 'node:fs';
import crypto from 'node:crypto';
import {copy, remote} from './vm.mjs';

const root = '/srv/storage/harbordesk-audit-20261224-096-smoke';
const unit = 'harbordesk-audit-096-smoke';
const account = JSON.stringify({username:'audit-admin',password:crypto.randomBytes(24).toString('hex')});
let prepared = false;
try {
  remote(`test ! -e '${root}'
test ! -e '/run/systemd/system/${unit}.service'
install -d -m 0755 -o admin -g users '${root}'
`);
  prepared = true;
  copy('bin/harbordesk-linux-amd64', `${root}/harbordesk`);
  const output = remote(`set -euo pipefail
root='${root}'
install -d -m 0750 -o harbordesk -g harbordesk "$root/data" "$root/stacks" "$root/mounts" "$root/home"
chmod 0755 "$root/harbordesk"
cat > /run/systemd/system/${unit}.service <<EOF
[Unit]
Description=HarborDesk final amd64 package smoke test
[Service]
User=harbordesk
Group=harbordesk
SupplementaryGroups=docker
WorkingDirectory=$root
Environment=HOST=127.0.0.1
Environment=PORT=18096
Environment=HARBORDESK_DATA_DIR=$root/data
Environment=HARBORDESK_STACKS_DIR=$root/stacks
Environment=HARBORDESK_AUTO_MNT_DIR=$root/mounts
Environment=DOCKER_HOST=unix:///var/run/docker.sock
Environment=HOME=$root/home
Environment=PATH=/run/current-system/sw/bin
ExecStart=$root/harbordesk
UMask=0027
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
EOF
systemctl daemon-reload
systemctl start '${unit}'
for attempt in $(seq 1 60); do
  if curl --fail --silent http://127.0.0.1:18096/healthz >/dev/null; then break; fi
  sleep 0.1
done
umask 077
printf '%s' '${account}' > "$root/account.json"
curl --fail --silent -c "$root/cookies" -H 'Content-Type: application/json' --data-binary "@$root/account.json" http://127.0.0.1:18096/api/auth/setup > /dev/null
curl --fail --silent -b "$root/cookies" http://127.0.0.1:18096/api/docker/state > "$root/docker-state.json"
grep -q '"connected":true' "$root/docker-state.json"
echo DOCKER_CONNECTED
systemctl restart '${unit}'
for attempt in $(seq 1 60); do
  if curl --fail --silent http://127.0.0.1:18096/healthz >/dev/null; then break; fi
  sleep 0.1
done
runuser -u harbordesk -- env HOST=127.0.0.1 PORT=18096 "$root/harbordesk" --healthcheck
echo HEALTHCHECK_PASSED_AFTER_RESTART
curl --fail --silent -b "$root/cookies" http://127.0.0.1:18096/api/auth/me > /dev/null
echo SESSION_PERSISTED
curl --fail --silent http://127.0.0.1:18096/api/harbordesk/status
`);
  const status = JSON.parse(output.slice(output.indexOf('{')));
  if (status.version !== '0.9.6' || status.arch !== 'amd64' || status.demo || !Object.values(status.services).every(s=>s.configured&&s.healthy)) {
    throw new Error('Final package status mismatch');
  }
  fs.writeFileSync('docs/validation/followup-smoke.json',JSON.stringify({version:status.version,arch:status.arch,os:status.os,mode:status.mode,engines:status.services,dockerConnected:true,restart:true,sessionPersisted:true,healthcheck:true},null,2)+'\n');
  console.log('v0.9.6 linux/amd64: all engines initialized; Docker connected; systemd restart, healthcheck and session persistence passed.');
} finally {
  if (prepared) {
    const result = remote(`set -euo pipefail
root='${root}'
test "$root" = /srv/storage/harbordesk-audit-20261224-096-smoke
systemctl stop '${unit}' 2>/dev/null || true
rm -f '/run/systemd/system/${unit}.service'
systemctl daemon-reload
rm -rf -- "$root"
echo SMOKE_RESOURCES_REMOVED
systemctl is-active harbordesk
curl --fail --silent http://127.0.0.1:8090/healthz
`);
    fs.appendFileSync('docs/validation/followup-cleanup.log',result);
    process.stdout.write(result);
  }
}
