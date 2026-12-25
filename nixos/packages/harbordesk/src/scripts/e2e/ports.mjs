import fs from 'node:fs';
import crypto from 'node:crypto';
import {copy,remote} from './vm.mjs';

const root='/srv/storage/harbordesk-ports-20261224-097';
const unit='harbordesk-ports-097';
const container='hd-ports-097-keepalive';
const owner='io.harbordesk.validation=ports097';
const image='alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab';
const account=JSON.stringify({username:'ports-admin',password:crypto.randomBytes(24).toString('hex')});
let prepared=false;
try {
  remote(`test ! -e '${root}'
test ! -e '/run/systemd/system/${unit}.service'
! docker inspect '${container}' >/dev/null 2>&1
install -d -m 0755 -o admin -g users '${root}'
`);
  prepared=true;
  copy('bin/harbordesk-linux-amd64',`${root}/harbordesk`);
  copy('bin/ports-097-server.test',`${root}/server.test`);
  const output=remote(`set -euo pipefail
root='${root}'
chmod 0755 "$root/harbordesk" "$root/server.test"
runuser -u harbordesk -- "$root/server.test" -test.run 'TestManagement|TestRuntimeRestart' -test.v
install -d -m 0750 -o harbordesk -g harbordesk "$root/data" "$root/stacks" "$root/mounts" "$root/home"
cat > /run/systemd/system/${unit}.service <<EOF
[Unit]
Description=HarborDesk disposable HTTP port and restart validation
[Service]
User=harbordesk
Group=harbordesk
SupplementaryGroups=docker
WorkingDirectory=$root
Environment=HOST=127.0.0.1
Environment=PORT=18097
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
for attempt in $(seq 1 80); do
  if curl --fail --silent http://127.0.0.1:18097/healthz >/dev/null; then break; fi
  sleep 0.1
done
umask 077
printf '%s' '${account}' > "$root/account.json"
curl --fail --silent -c "$root/cookies" -H 'Content-Type: application/json' --data-binary "@$root/account.json" http://127.0.0.1:18097/api/auth/setup >/dev/null
docker run -d --name '${container}' --network none --label '${owner}' '${image}' sh -c 'while true; do sleep 30; done' >/dev/null
docker inspect -f '{{.State.StartedAt}}' '${container}' > "$root/container-start"
pid=$(systemctl show '${unit}' -p MainPID --value)
curl --fail --silent -b "$root/cookies" -X PUT -H 'Content-Type: application/json' -d '{"httpPort":18098}' http://127.0.0.1:18097/api/harbordesk/settings/management > "$root/pending.json"
grep -q '"runningPort":18097' "$root/pending.json"
grep -q '"restartRequired":true' "$root/pending.json"
runuser -u harbordesk -- env HOST=127.0.0.1 PORT=18097 HARBORDESK_DATA_DIR="$root/data" "$root/harbordesk" --healthcheck
echo PENDING_PORT_HEALTHCHECK_PASSED
curl --fail --silent -b "$root/cookies" -X POST -H 'Content-Type: application/json' -d '{"confirm":"RESTART"}' http://127.0.0.1:18097/api/harbordesk/restart >/dev/null
for attempt in $(seq 1 100); do
  if curl --fail --silent -b "$root/cookies" http://127.0.0.1:18098/api/harbordesk/settings/management > "$root/after.json"; then break; fi
  sleep 0.1
done
grep -q '"runningPort":18098' "$root/after.json"
grep -q '"restartRequired":false' "$root/after.json"
test "$pid" = "$(systemctl show '${unit}' -p MainPID --value)"
echo NEW_PORT_SAME_SYSTEMD_PID
runuser -u harbordesk -- env HOST=127.0.0.1 PORT=18097 HARBORDESK_DATA_DIR="$root/data" "$root/harbordesk" --healthcheck
echo SAVED_PORT_HEALTHCHECK_PASSED
if curl --fail --silent --connect-timeout 1 http://127.0.0.1:18097/healthz >/dev/null; then
  echo OLD_PORT_UNEXPECTEDLY_OPEN; exit 1
fi
cp "$root/after.json" "$root/before-second.json"
curl --fail --silent -b "$root/cookies" -X POST -H 'Content-Type: application/json' -d '{"confirm":"RESTART"}' http://127.0.0.1:18098/api/harbordesk/restart >/dev/null
for attempt in $(seq 1 100); do
  if curl --fail --silent -b "$root/cookies" http://127.0.0.1:18098/api/harbordesk/settings/management > "$root/after-second.json" && ! cmp -s "$root/before-second.json" "$root/after-second.json"; then break; fi
  sleep 0.1
done
grep -q '"runningPort":18098' "$root/after-second.json"
! cmp -s "$root/before-second.json" "$root/after-second.json"
test "$pid" = "$(systemctl show '${unit}' -p MainPID --value)"
echo SAME_PORT_RESTART_PASSED
systemctl restart '${unit}'
for attempt in $(seq 1 100); do
  if curl --fail --silent -b "$root/cookies" http://127.0.0.1:18098/api/auth/me >/dev/null; then break; fi
  sleep 0.1
done
curl --fail --silent -b "$root/cookies" http://127.0.0.1:18098/api/auth/me >/dev/null
echo SAVED_PORT_AND_SESSION_SURVIVE_SYSTEMD_RESTART
test "$(docker inspect -f '{{.State.Running}}' '${container}')" = true
docker inspect -f '{{.State.StartedAt}}' '${container}' > "$root/container-after"
cmp "$root/container-start" "$root/container-after"
echo APPLICATION_CONTAINER_UNINTERRUPTED
systemctl is-active '${unit}'
curl --fail --silent http://127.0.0.1:18098/api/harbordesk/status
`);
  const status=JSON.parse(output.slice(output.lastIndexOf('\n{')+1));
  if(status.version!=='0.9.7'||status.webPort!=='18098'||!Object.values(status.services).every(s=>s.healthy))throw Error('Final status mismatch');
  fs.writeFileSync('docs/validation/ports-v0.9.7-linux.log',output);
  console.log(output);
} finally {
  if(prepared){
    const result=remote(`set -euo pipefail
root='${root}'
test "$root" = /srv/storage/harbordesk-ports-20261224-097
systemctl stop '${unit}' 2>/dev/null || true
rm -f '/run/systemd/system/${unit}.service'
systemctl daemon-reload
if docker inspect '${container}' >/dev/null 2>&1; then
  test "$(docker inspect -f '{{index .Config.Labels "io.harbordesk.validation"}}' '${container}')" = ports097
  docker rm -f '${container}' >/dev/null
fi
rm -rf -- "$root"
echo PORT_VALIDATION_RESOURCES_REMOVED
systemctl is-active harbordesk
curl --fail --silent http://127.0.0.1:8090/healthz
`);
    fs.writeFileSync('docs/validation/ports-v0.9.7-cleanup.log',result);
    process.stdout.write(result);
  }
}
