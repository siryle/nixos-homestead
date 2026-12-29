#!/usr/bin/env bash
# Root-only regression test for a disposable VMware guest.
# Formats only sparse image files under the supplied test directory.
set -euo pipefail
work=$(realpath "${1:?test workspace required}")
bins=$(realpath "${2:?directory containing compiled Go tests required}")
snapraid_script=$(realpath "${3:?built snapraid sync script required}")
[[ "$work" == /srv/data-ssd/hd-audit-144.* ]]
[[ -x "$bins/server" && -x "$bins/webdav" && -x "$bins/fsops" && -x "$bins/httpx" ]]
if [[ "${HD_AUDIT_NAMESPACE:-}" != 1 ]]; then
  export HD_AUDIT_NAMESPACE=1
  exec unshare --mount --propagation private bash "$0" "$work" "$bins" "$snapraid_script"
fi

source_mount=/mnt/hd-audit-source
target_mount=/mnt/hd-000000000000000000000144
[[ ! -e "$source_mount" && ! -e "$target_mount" ]]
fixture=$(mktemp -d "$work/volumes.XXXXXXXX")
mkdir "$source_mount" "$target_mount"
loops=()
cleanup() {
  local device
  for mount_path in "$source_mount" "$target_mount"; do
    if mountpoint -q "$mount_path"; then umount "$mount_path"; fi
    rmdir "$mount_path"
  done
  for device in "${loops[@]}"; do
    losetup -d "$device"
  done
}
trap cleanup EXIT
for name in source target replacement; do
  truncate -s 192M "$fixture/$name.img"
  mkfs.ext4 -q "$fixture/$name.img"
  loops+=("$(losetup --find --show "$fixture/$name.img")")
done
mount "${loops[0]}" "$source_mount"
mount "${loops[1]}" "$target_mount"

export HD_AUDIT_MOUNT="$target_mount" HD_AUDIT_SOURCE="$source_mount"
export HD_AUDIT_REPLACEMENT_DEVICE="${loops[2]}"
"$bins/server" -test.run '^TestVMBackupMountAndSyncFailure$' -test.v
"$bins/webdav" -test.run 'TestRevocationRejectsDelayedCachePublication' -test.v
"$bins/httpx" -test.run 'TestSafeTransportDoesNotForwardThroughEnvironmentProxy' -test.v
"$bins/fsops" -test.run 'TestUpload(PreflightsChunkAndAssemblySpace|SessionLimitsAndFreeSpaceCheck)' -test.count 20

# Execute the generated SnapRAID guard and queue writer. The output queue is
# redirected into this fixture. No parity sync or production notification runs.
mkdir "$fixture/queue"
export queue_fixture="$fixture/queue"
# Keep queue_fixture literal until the sourced function runs.
# shellcheck disable=SC1090,SC2016
source <(sed -n '/^[[:space:]]*emit_alert() {/,/^[[:space:]]*}/p' "$snapraid_script" |
  sed 's@local qdir=.*@local qdir="$queue_fixture"@')
# shellcheck disable=SC1090
source <(sed -n '/^[[:space:]]*check_mounts() {/,/^[[:space:]]*}/p' "$snapraid_script")
write_status() { :; }
# Freeze the filename timestamp to catch same-second recovery overwrites.
date() { echo '20261229T000000Z'; }
missing=1
findmnt() {
  if [[ "$missing" == 1 ]]; then echo /; else command findmnt "$@"; fi
}
if check_mounts sync; then
  echo 'Missing mount was accepted' >&2
  exit 1
fi
missing=0
check_mounts sync
emit_alert info sync-complete 'done' snapraid:sync true
count=$(find "$queue_fixture" -maxdepth 1 -name '*.json' | wc -l)
[[ "$count" == 3 ]]
jq -e -s 'any(.[]; .dedupKey=="snapraid:mount" and .resolve==false) and any(.[]; .dedupKey=="snapraid:mount" and .resolve==true)' "$queue_fixture"/*.json
echo 'VMWARE BACKUP AND ALERT REGRESSIONS PASS'
