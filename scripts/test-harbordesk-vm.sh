#!/usr/bin/env bash
# Linux VM smoke test. Only exercise an isolated, loopback-only instance.
set -euo pipefail
umask 077
bin=$(realpath "${1:?Pass the built harbordesk executable}")
test -x "$bin"
command -v node >/dev/null
run=$(mktemp -d)
pid=
cleanup() {
  local rc=$?
  if [[ "$rc" -ne 0 && -r "$run/server.log" ]]; then
    echo "=== harbordesk server.log (last 80 lines) ===" >&2
    tail -n 80 "$run/server.log" >&2 || :
  fi
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null || :
    wait "$pid" || :
  fi
  rm -rf -- "$run"
}
trap cleanup EXIT
mkdir -p "$run"/{sandbox,mnt,data}
export HARBORDESK_DATA_DIR="$run/data" HARBORDESK_MOUNTS="qa:$run/sandbox:rw"
export HARBORDESK_AUTO_MNT_DIR="$run/mnt" HARBORDESK_DEMO=true
export HARBORDESK_SYSHELPER_SOCKET="$run/none.sock" DOCKER_HOST="unix://$run/none.sock"
unset HARBORDESK_STATIC_DIR HARBORDESK_STACKS_DIR HD_FIREWALL_PID HARBORDESK_COOKIE_SECURE
PORT=$(node -e 'const s=require("net").createServer().listen(0,"127.0.0.1",()=>{console.log(s.address().port);s.close()})')
HARBORDESK_ADMIN_PASS=$(cat /proc/sys/kernel/random/uuid)
export HOST=127.0.0.1 PORT HARBORDESK_ADMIN_USER=qa HARBORDESK_ADMIN_PASS
"$bin" >"$run/server.log" 2>&1 &
pid=$!
for _ in {1..60}; do
  kill -0 "$pid" || exit 1
  if "$bin" --healthcheck 2>/dev/null; then break; fi
  sleep .25
done
"$bin" --check-release
node --input-type=module <<'JS'
import assert from 'node:assert/strict';
const origin = 'http://127.0.0.1:' + process.env.PORT;
let cookie = '';
async function call(path, body, method = body ? 'POST' : 'GET', want = 200) {
  const raw = Buffer.isBuffer(body);
  const res = await fetch(origin + '/api/' + path, {
    method,
    headers: {
      origin,
      cookie,
      'content-type': raw ? 'application/octet-stream' : 'application/json',
    },
    body: raw ? body : JSON.stringify(body),
    redirect: 'error',
  });
  if (path === 'auth/login')
    cookie = res.headers
      .getSetCookie()
      .map((s) => s.split(';')[0])
      .join('; ');
  assert.equal(res.status, want, path + ' status ' + res.status);
  return res.headers.get('content-type')?.includes('application/json')
    ? res.json()
    : Buffer.from(await res.arrayBuffer());
}
await call('auth/login', { username: 'qa', password: process.env.HARBORDESK_ADMIN_PASS });
assert.ok(cookie);
const mountId = (await call('mounts')).mounts.find((m) => m.name === 'qa').id;
const init = { mountId, path: '断点测试.txt', totalSize: 6, chunkSize: 4 };
const { uploadId } = (await call('upload/init', init)).session;
const chunk = 'upload/chunk/' + uploadId + '/';
await call(chunk + '0', Buffer.from('abcd'), 'PUT');
const resumed = await call('upload/init', { ...init, resumeId: uploadId });
assert.equal(resumed.session.uploadId, uploadId);
assert.deepEqual(resumed.uploadedChunks, [0]);
await call(chunk + '1', Buffer.from('e'), 'PUT', 400);
await call(chunk + '1', Buffer.from('ef'), 'PUT');
await call('upload/complete', { mountId, uploadId });
const buf = await call(
  'files/raw?mountId=' + mountId + '&path=' + encodeURIComponent(init.path) + '&download=1',
);
assert.equal(buf.toString(), 'abcdef');
const zip = await call('files/zip', { mountId, paths: [init.path] });
assert.equal(zip.readUInt32LE(), 0x04034b50);
const cancel = (await call('upload/init', { ...init, path: '取消.txt' })).session.uploadId;
assert.equal((await call('upload/' + cancel, undefined, 'DELETE')).ok, true);
assert.deepEqual(await call('harbordesk/tasks/limits', { concurrent: 2, rate: 3 }), {
  concurrent: 2,
  rate: 3,
});
const tasks = await call('harbordesk/tasks');
assert.ok(
  tasks.some((t) => t.id === 'task:' + uploadId && t.status === 'success' && t.doneBytes === 6),
);
assert.ok(tasks.some((t) => t.id === 'task:' + cancel && t.status === 'canceled'));
for (const n of [6, zip.length])
  assert.ok(
    tasks.some((t) => t.type === 'download' && t.status === 'success' && t.doneBytes === n),
  );
console.log(
  'PASS login, partial upload, resume, short chunk retry, publish, download, ZIP, abort, limits and task history',
);
JS
