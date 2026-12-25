import { config, remote } from './vm.mjs';
if (!/^[0-9-]+$/.test(config.runId) || config.root !== '/srv/storage/harbordesk-e2e-' + config.runId) throw new Error('Refusing cleanup outside the isolated test workspace');
console.log(remote(`set -euo pipefail
root='${config.root}'
ssd='/srv/data-ssd/harbordesk-e2e-${config.runId}'
test "$(realpath -m "$root")" = "$root"
test "$(realpath -m "$ssd")" = "$ssd"
docker_cmd() { docker --host unix:///var/run/docker.sock "$@"; }
for id in $(docker_cmd ps -aq --filter label=com.docker.compose.project=hd-e2e-094); do
  working=$(docker_cmd inspect --format '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$id")
  test "$working" = "$root/stacks/hd-e2e-094"
done
if test -f "$root/stacks/hd-e2e-094/compose.yaml"; then
  docker_cmd compose --project-directory "$root/stacks/hd-e2e-094" -p hd-e2e-094 -f "$root/stacks/hd-e2e-094/compose.yaml" down --remove-orphans
fi
for name in hd-e2e-094-data hd-e2e-094-adapter-volume; do
  if docker_cmd volume inspect "$name" >/dev/null 2>&1; then docker_cmd volume rm "$name"; fi
done
for name in hd-e2e-094-net hd-e2e-094-adapter-network; do
  if docker_cmd network inspect "$name" >/dev/null 2>&1; then docker_cmd network rm "$name"; fi
done
for unit in harbordesk-e2e-${config.runId} harbordesk-e2e-smb-${config.runId} harbordesk-e2e-restored-${config.runId}; do
  if systemctl is-active --quiet "$unit"; then systemctl stop "$unit"; fi
done
rm -f '/run/systemd/system/harbordesk-e2e-${config.runId}.service' '/run/systemd/system/harbordesk-e2e-smb-${config.runId}.service'
systemctl daemon-reload
if test -d "$root"; then rm -rf -- "$root"; fi
if test -d "$ssd"; then rm -rf -- "$ssd"; fi
for dir in /tmp/harbordesk-e2e-restored-stacks-${config.runId}-*; do
  if test -d "$dir" && ! test -L "$dir"; then rm -rf -- "$dir"; fi
done
rm -f /tmp/harbordesk-e2e-transfer-test /tmp/harbordesk-e2e-${config.runId}.next /tmp/harbordesk-e2e-094-final-tests.tar.gz
echo ISOLATED_RESOURCES_REMOVED
systemctl is-active harbordesk
curl -fsS http://127.0.0.1:8090/healthz
`));
