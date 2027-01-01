#!/usr/bin/env bash
# Exercise a fresh workbench and a restored copy on three loopback-only ports.
set -euo pipefail
umask 077
bin=$(realpath "${1:?Pass the built harbordesk executable}")
test -x "$bin"
test "$(systemd-detect-virt --vm)" = vmware || { echo "VMware only" >&2; exit 1; }
if (( EUID == 0 )); then
  export TMPDIR=/var/tmp
  script=$(realpath "${BASH_SOURCE[0]}")
  cd /var/tmp
  exec setpriv --reuid=nobody --regid=nogroup --clear-groups bash -s -- "$bin" < "$script"
fi
run=$(mktemp -d)
export HOME="$run"
pid=
stop_instance() {
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null || :
    wait "$pid" || :
    pid=
  fi
}
cleanup() {
  stop_instance
  rm -rf -- "$run"
}
trap cleanup EXIT
mkdir -p "$run"/{data,stacks,files,mnt}
printf 'recovery-probe' > "$run/files/probe.txt"
read -r port share drop < <(node -e '
  const open = () => require("node:net").createServer().listen(0, "127.0.0.1");
  const a = open(), b = open(), c=open();
  c.on("listening", () => { console.log(a.address().port, b.address().port,c.address().port); a.close(); b.close(); c.close() });
')
export PORT="$port" HOST=127.0.0.1 HD_SHARE_LISTEN="127.0.0.1:$share" HD_DROP_LISTEN="127.0.0.1:$drop"
export HARBORDESK_DATA_DIR="$run/data" HARBORDESK_STACKS_DIR="$run/stacks"
export HARBORDESK_MOUNTS="qa:$run/files:rw" HARBORDESK_AUTO_MNT_DIR="$run/mnt"
export HARBORDESK_SYSHELPER_SOCKET="$run/none.sock" DOCKER_HOST="unix://$run/none.sock"
export HARBORDESK_DEMO=false HARBORDESK_ADMIN_USER=qa
QA_PASS="$(cat /proc/sys/kernel/random/uuid)"
export QA_PASS
export HARBORDESK_ADMIN_PASS="$QA_PASS"
unset HD_RECOVERY HD_ALERT_QUEUE_DIR HD_FIREWALL_PID HARBORDESK_STATIC_DIR HARBORDESK_COOKIE_SECURE HD_APNS_CERT HD_APNS_KEY
start_instance() {
  "$bin" >"$run/server.log" 2>&1 &
  pid=$!
  for _ in {1..60}; do
    kill -0 "$pid" || return 1
    if "$bin" --healthcheck 2>/dev/null; then return 0; fi
    sleep .25
  done
  return 1
}
test_instance() {
  PHASE="$1" node --input-type=module <<'JS'
import assert from 'node:assert/strict';
const origin = 'http://127.0.0.1:' + process.env.PORT;
const share = 'http://' + process.env.HD_SHARE_LISTEN;
const drop = 'http://' + process.env.HD_DROP_LISTEN;
let cookie = '';
async function call(path, body) {
  const res = await fetch(origin + '/api/' + path, {
    method: body ? 'POST' : 'GET',
    headers: { origin, cookie, 'content-type': 'application/json' },
    body: JSON.stringify(body),
    redirect: 'error',
  });
  assert.equal(res.status, 200, path + ' status ' + res.status);
  if (path === 'auth/login') cookie = res.headers.getSetCookie().map(s => s.split(';')[0]).join('; ');
  return res.json();
}
await call('auth/login', {username:'qa', password:process.env.QA_PASS});
assert.ok(cookie);
const mountId = (await call('mounts')).mounts.find(m => m.name === 'qa').id;
const personal = 'host/nas/personal';
const rule = {Trigger:'activity',Action:'hold',Target:'',Enabled:false,Minutes:60};
if (process.env.PHASE === 'fresh') {
  await call(personal, {Action:'trial',Rules:[rule]});
  await call(personal, {Action:'rules',Rules:[rule]});
  await call(personal,{Action:'metadata',Name:'hd:tabs',Value:'[{"mount":"1","folder":"docs"}]'});
  await call(personal,{Action:'plan',Plan:{Start:23,End:6,Rate:3,Paused:true}});
}
assert.equal((await call(personal,{Action:'operations'})).plan.Rate,3);
assert.equal(JSON.parse((await call(personal,{Action:'metadata'}))['hd:tabs'])[0].folder,'docs');
assert.ok((await call(personal,{Action:'systemPlan'})).kernel);
const report = await call(personal, {Action:'overview'});
assert.deepEqual(report.rules,[rule]);
assert.equal(report.hold,false);
assert.ok(report.coverage.some(row => row.Kind === '文件空间'));
const {share:{token}} = await call('shares',{mountId,path:'probe.txt',expireHours:1});
assert.match(token,/^[a-f0-9]{32}$/);
assert.equal((await fetch(drop+'/api/public/shares/'+token+'/')).status,404);
const {share:inbox}=await call('shares',{mountId,path:'',expireHours:1,collect:true,password:process.env.QA_PASS});
assert.equal((await fetch(drop+'/api/public/shares/'+inbox.token+'/')).status,200);
assert.equal((await fetch(drop+'/api/public/shares/'+inbox.token+'/raw')).status,404);
assert.equal((await fetch(share+'/api/public/shares/'+inbox.token+'/collect',{method:'POST'})).status,404);
const page = await fetch(share + '/s/' + token);
assert.equal(page.status,200);
const assets = [...(await page.text()).matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)];
assert.ok(assets.length);
for (const [,path] of assets) {
  const asset = await fetch(share + path);
  assert.equal(asset.status,200,path);
  assert.ok((await asset.arrayBuffer()).byteLength > 0);
}
const raw = await fetch(share + '/api/public/shares/' + token + '/raw');
assert.equal(await raw.text(),'recovery-probe');
for (const path of ['/api/auth/me','/api/host/nas/personal','/api/docker/','/']) {
  assert.equal((await fetch(drop + path,{headers:{cookie}})).status,404,path);
  const res = await fetch(share + path,{headers:{cookie}});
  assert.equal(res.status,404,path);
  await res.text();
}
console.log('PASS',process.env.PHASE,'login, mount, rules, overview, public download, assets and listener isolation');
JS
}
start_instance
test_instance fresh
stop_instance
"$bin" --backup "$run/workspace.zip"
unset HARBORDESK_ADMIN_USER HARBORDESK_ADMIN_PASS HARBORDESK_MOUNTS
export HARBORDESK_DATA_DIR="$run/restored" HARBORDESK_STACKS_DIR="$run/restored-stacks"
"$bin" --restore "$run/workspace.zip"
cmp "$run/data/secret.key" "$run/restored/secret.key"
start_instance
test_instance restored
