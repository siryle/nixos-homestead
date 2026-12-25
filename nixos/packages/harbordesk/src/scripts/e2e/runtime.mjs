import fs from 'node:fs';
import path from 'node:path';
import assert from 'node:assert/strict';
import { remote, copy, config } from './vm.mjs';

const session=JSON.parse(fs.readFileSync('bin/e2e-session.json','utf8'));
const secrets=JSON.parse(fs.readFileSync(path.join('bin','e2e-secrets.json'),'utf8'));
const payloadFile='bin/e2e-login-payload.json';
fs.writeFileSync(payloadFile,JSON.stringify({username:secrets.adminUser,password:secrets.adminPass}),{mode:0o600});
const payloadTarget='/tmp/harbordesk-e2e-login-'+config.runId+'.json';
const attempt=Date.now().toString();
copy(payloadFile,payloadTarget);
const report=remote(`set -euo pipefail
root='${config.root}'
unit='harbordesk-e2e-${config.runId}'
restored='/srv/data-ssd/harbordesk-e2e-${config.runId}/restored-${attempt}'
stacks='/tmp/harbordesk-e2e-restored-stacks-${config.runId}-${attempt}'
chmod 0600 '${payloadTarget}'
trap 'systemctl start "$unit"; rm -f "${payloadTarget}"' EXIT
systemctl stop "$unit"
systemd-run --quiet --wait --pipe --collect --unit=harbordesk-e2e-backup-${config.runId} --property=User=harbordesk --property=Group=harbordesk --property='SupplementaryGroups=docker' --setenv=PATH=/run/current-system/sw/bin --setenv="HARBORDESK_DATA_DIR=$root/data" --setenv="HARBORDESK_STACKS_DIR=$root/stacks" "$root/bin/harbordesk" --backup "$root/evidence/workspace-${attempt}.zip"
install -d -m 0750 -o harbordesk -g harbordesk "$restored" "$stacks"
systemd-run --quiet --wait --pipe --collect --unit=harbordesk-e2e-restore-${config.runId} --property=User=harbordesk --property=Group=harbordesk --setenv=PATH=/run/current-system/sw/bin --setenv="HARBORDESK_DATA_DIR=$restored" --setenv="HARBORDESK_STACKS_DIR=$stacks" "$root/bin/harbordesk" --restore "$root/evidence/workspace-${attempt}.zip"
printf 'RESTORE_FILESYSTEMS\\n'
stat -c '%d %n' "$root/data" "$restored" "$stacks"
test -f "$restored/harbordesk.db"
test -f "$stacks/hd-e2e-094/compose.yaml"
cmp "$root/stacks/hd-e2e-094/compose.yaml" "$stacks/hd-e2e-094/compose.yaml"
systemd-run --quiet --unit=harbordesk-e2e-restored-${config.runId} --property=User=harbordesk --property=Group=harbordesk --property='SupplementaryGroups=docker' --property="WorkingDirectory=$restored" --setenv=PATH=/run/current-system/sw/bin --setenv=HOST=127.0.0.1 --setenv=PORT=18091 --setenv="HARBORDESK_DATA_DIR=$restored" --setenv="HARBORDESK_STACKS_DIR=$stacks" --setenv="HARBORDESK_AUTO_MNT_DIR=$root/mounts" --setenv=DOCKER_HOST=unix:///var/run/docker.sock --setenv="HOME=$root/home" "$root/bin/harbordesk"
for attempt in {1..30}; do if curl -fsS http://127.0.0.1:18091/healthz >/dev/null; then break; fi; sleep .2; done
code=$(curl -sS -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' --data-binary @'${payloadTarget}' http://127.0.0.1:18091/api/auth/login)
test "$code" = 200
printf 'RESTORED_ACCOUNT_LOGIN_OK\\n'
systemctl stop harbordesk-e2e-restored-${config.runId}
systemctl start "$unit"
for attempt in {1..30}; do if curl -fsS http://127.0.0.1:${config.port}/healthz >/dev/null; then break; fi; sleep .2; done
systemctl is-active "$unit"
printf 'SYSTEMD_RESTART_OK\\n'
`);
const me=await fetch(session.url+'/api/auth/me',{headers:{Cookie:session.cookie}});
assert.equal(me.status,200);
assert.equal((await me.json()).user.username,secrets.adminUser);
fs.writeFileSync('docs/validation/linux-runtime.log',report+'SESSION_SURVIVES_SYSTEMD_RESTART_OK\n');
console.log(report+'SESSION_SURVIVES_SYSTEMD_RESTART_OK');
