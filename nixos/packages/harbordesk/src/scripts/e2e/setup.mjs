import fs from 'node:fs';
import crypto from 'node:crypto';
import { config, remote, tunnel } from './vm.mjs';

const secretFile = 'bin/e2e-secrets.json';
const secrets = fs.existsSync(secretFile) ? JSON.parse(fs.readFileSync(secretFile, 'utf8')) : {
  adminUser: 'e2e-admin', adminPass: crypto.randomBytes(24).toString('hex'),
  smbUser: 'harbordesk', smbPass: crypto.randomBytes(24).toString('hex'),
};
fs.writeFileSync(secretFile, JSON.stringify(secrets) + '\n', { mode: 0o600 });
const output = remote(`set -euo pipefail
root='${config.root}'
samba=$(dirname "$(readlink /proc/$(systemctl show samba-smbd -p MainPID --value)/exe)")
install -d -m 0700 "$root/smb" "$root/smb/private" "$root/smb/lock" "$root/smb/state" "$root/smb/cache" "$root/smb/run"
install -d -m 0770 -o harbordesk -g harbordesk "$root/smb/data"
cat > "$root/smb/smb.conf" <<EOF
[global]
workgroup = WORKGROUP
security = user
server min protocol = SMB3
interfaces = 127.0.0.1
bind interfaces only = yes
smb ports = 1445
passdb backend = tdbsam:$root/smb/private/passdb.tdb
private dir = $root/smb/private
lock directory = $root/smb/lock
state directory = $root/smb/state
cache directory = $root/smb/cache
pid directory = $root/smb/run
log file = $root/smb/log.%m
[e2e]
path = $root/smb/data
read only = no
valid users = harbordesk
create mask = 0660
directory mask = 0770
EOF
printf '%s\\n' '${secrets.smbPass}' '${secrets.smbPass}' | "$samba/smbpasswd" -s -a harbordesk -c "$root/smb/smb.conf" >/dev/null
cat > /run/systemd/system/harbordesk-e2e-smb-${config.runId}.service <<EOF
[Unit]
Description=HarborDesk isolated SMB validation
[Service]
Type=simple
ExecStart=$samba/smbd --foreground --no-process-group --configfile=$root/smb/smb.conf
EOF
chown root:harbordesk "$root/smb"
chmod 0750 "$root/smb"
systemctl daemon-reload
systemctl start harbordesk-e2e-smb-${config.runId}
systemctl is-active harbordesk-e2e-smb-${config.runId}
cat > /run/systemd/system/harbordesk-e2e-${config.runId}.service <<EOF
[Unit]
Description=HarborDesk isolated end-to-end validation
After=docker.service
[Service]
Type=simple
User=harbordesk
Group=harbordesk
SupplementaryGroups=docker
WorkingDirectory=$root
Environment=HOST=127.0.0.1
Environment=PORT=${config.port}
Environment=HARBORDESK_DATA_DIR=$root/data
Environment=HARBORDESK_STACKS_DIR=$root/stacks
Environment=HARBORDESK_AUTO_MNT_DIR=$root/mounts
Environment=DOCKER_CONFIG=$root/data/docker
Environment=DOCKER_HOST=unix:///var/run/docker.sock
Environment=HOME=$root/home
Environment=PATH=/run/current-system/sw/bin
ExecStart=$root/bin/harbordesk
UMask=0027
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
EOF
systemctl daemon-reload
systemctl start harbordesk-e2e-${config.runId}
`);
process.stdout.write(output);
const url = `http://127.0.0.1:${config.localPort}`;
try { await fetch(url + '/healthz'); } catch {
  const child = tunnel();
  child.unref();
  let ready = false;
  for (let attempt = 0; attempt < 40; attempt++) {
    try { await fetch(url + '/healthz'); ready = true; break; } catch { await new Promise(resolve => setTimeout(resolve, 100)); }
  }
  if (!ready) throw new Error('SSH tunnel did not become ready');
  fs.writeFileSync('bin/e2e-tunnel.pid', String(child.pid));
}
const info = await fetch(url + '/api/system/info').then(r => r.json());
const endpoint = info.needsSetup ? '/api/auth/setup' : '/api/auth/login';
const response = await fetch(url + endpoint, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username: secrets.adminUser, password: secrets.adminPass }) });
if (!response.ok) throw new Error(`Isolated test login failed: ${response.status}`);
const cookie = response.headers.get('set-cookie').split(';')[0];
fs.writeFileSync('bin/e2e-session.json', JSON.stringify({ cookie, url }) + '\n', { mode: 0o600 });
console.log('Isolated SMB3 service, SSH tunnel and HarborDesk test account ready. Credentials saved only under ignored bin/.');
