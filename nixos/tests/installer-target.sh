#!/usr/bin/env bash
# Run as root in a Linux test VM. Only a fresh sparse file is formatted.
set -euo pipefail
installer=$(realpath "$(dirname "$0")/../installer/homelab-install.sh")
cd "${TMPDIR:-/tmp}"
diskfile=$(mktemp ./image.XXXXXX)
dir=$(mktemp -d ./mnt.XXXXXX)
truncate -s 64M "$diskfile"
mkfs.ext4 -q "$diskfile"
TARGET_DISK=$(losetup --find --show "$diskfile")
[[ "$TARGET_DISK" == /dev/loop* ]]
cleanup(){
  if mountpoint -q "$dir"; then umount "$dir"; fi
  losetup -d "$TARGET_DISK"
  rm -f -- "$diskfile"
  rmdir "$dir"
}
trap cleanup EXIT
udevadm settle
die(){ echo "guard: $*"; exit 42; }
# shellcheck disable=SC2034
DRY_RUN=0
PROTECTED_DATA_UUID=not-a-match
# shellcheck disable=SC1090
source <(sed -n '/^disk_sequence() {/,/^}/p; /^check_target() {/,/^}/p' "$installer")
target_seq=$(disk_sequence)
check_target
echo 'unmounted loop target OK'
expect_block(){
  local rc=0
  (check_target) || rc=$?
  [[ $rc == 42 ]] || exit 1
}
PROTECTED_DATA_UUID=$(blkid -s UUID -o value "$TARGET_DISK")
expect_block
# shellcheck disable=SC2034
PROTECTED_DATA_UUID=not-a-match
mount "$TARGET_DISK" "$dir"
expect_block
umount "$dir"
# check_target invokes this stub from the sourced guard functions.
# shellcheck disable=SC2329
(lsblk(){ return 1; }; expect_block)
# shellcheck disable=SC2034
target_seq=0
expect_block

# Verify cleanup_install_mounts unmounts $RECOVERY_SCRATCH/original and preserves its files.
RECOVERY_SCRATCH=$(mktemp -d ./recovery-scratch.XXXXXX)
mkdir -p "$RECOVERY_SCRATCH/original"
mount "$TARGET_DISK" "$RECOVERY_SCRATCH/original"
echo "precious-data" > "$RECOVERY_SCRATCH/original/keep.txt"
# shellcheck disable=SC1090
source <(sed -n '/^cleanup_install_mounts() {/,/^}/p' "$installer")
# shellcheck disable=SC2034
part2="/dev/null"
(set +e; false; cleanup_install_mounts)
! mountpoint -q "$RECOVERY_SCRATCH/original" 2>/dev/null
mount "$TARGET_DISK" "$dir"
[[ "$(cat "$dir/keep.txt")" == "precious-data" ]]
umount "$dir"
echo 'DISK GUARDS PASS'
