import fs from 'node:fs';
import cp from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
export const config = JSON.parse(fs.readFileSync(process.env.HARBORDESK_E2E_CONFIG || path.join(repo, 'bin/e2e-config.json'), 'utf8'));
const sshArgs = ['-o', 'BatchMode=yes', '-o', 'IdentitiesOnly=yes', '-o', 'ConnectTimeout=8', '-o', `UserKnownHostsFile=${config.knownHosts}`, '-i', config.key];
export function remote(script) {
  const result = cp.spawnSync('ssh.exe', ['-T', ...sshArgs, `${config.user}@${config.host}`, 'sudo -n bash -se'], {
    input: script.replace(/\r\n/g, '\n'), encoding: 'utf8', windowsHide: true, maxBuffer: 16 * 1024 * 1024,
  });
  if (result.status !== 0) throw new Error(`Remote command failed (${result.status})\n${result.stdout}\n${result.stderr}`);
  return result.stdout;
}
export function copy(local, destination) {
  const result = cp.spawnSync('scp.exe', [...sshArgs, local, `${config.user}@${config.host}:${destination}`], { encoding: 'utf8', windowsHide: true });
  if (result.status !== 0) throw new Error(`Copy failed: ${result.stderr}`);
}
export function tunnel() {
  return cp.spawn('ssh.exe', ['-N', ...sshArgs, '-o', 'ExitOnForwardFailure=yes', '-L', `127.0.0.1:${config.localPort}:127.0.0.1:${config.port}`, `${config.user}@${config.host}`], { windowsHide: true, detached: true, stdio: 'ignore' });
}
if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const filename = process.argv[2];
  const script = filename ? fs.readFileSync(filename, 'utf8') : fs.readFileSync(0, 'utf8');
  process.stdout.write(remote(script));
}
