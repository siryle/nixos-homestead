#!/usr/bin/env bash
# Run only in a disposable VM. No host device path is accepted as input.
set -euo pipefail
export HD_TEST_BIN="${1:?directory containing syshelper, api and server test binaries}"
for name in syshelper api server; do test -x "$HD_TEST_BIN/$name"; done
test "$(id -u)" = 0
test ! -e /sys/module/dummy_hcd && test ! -e /sys/module/g_mass_storage && test -z "$(ls -A /sys/class/udc 2>/dev/null)" || {
  echo 'USB gadget controller in use' >&2
  exit 1
}
HD_USB_FIXTURE=$(mktemp -d /var/tmp/hduXXXXXX)
export HD_USB_FIXTURE
cd "$HD_USB_FIXTURE"
cleanup() {
  if test -e /sys/module/g_mass_storage; then modprobe -r g_mass_storage; fi
  if test -e /sys/module/dummy_hcd; then modprobe -r dummy_hcd; fi
  cd /
  rm -rf --one-file-system -- "$HD_USB_FIXTURE"
}
trap cleanup EXIT
modprobe dummy_hcd
probe() {
  modprobe g_mass_storage file="$PWD/disk.img" iSerialNumber=484454455354 removable=1
  for _ in {1..60}; do
    udevadm settle
    if lsblk -dn -o SERIAL | grep -q 484454455354; then break; fi
    sleep 0.2
  done
  HD_USB_PHASE="$1" HD_USB_RECONNECT="${2:-0}" "$HD_TEST_BIN/syshelper" -test.run '^TestVirtualUSB$' -test.v
  modprobe -r g_mass_storage
  udevadm settle
}
for phase in preview replace vfat exfat ntfs; do
  truncate -s 0 disk.img
  # Keep room for the 256 MiB upload safety reserve.
  truncate -s 512M disk.img
  case "$phase" in
    vfat) mkfs.vfat -F 32 disk.img ;;
    exfat) mkfs.exfat disk.img; cp disk.img clone.img ;;
    ntfs) mkfs.ntfs -F -Q disk.img ;;
  esac
  probe "$phase"
  if test "$phase" = exfat; then probe exfat 1; fi
done
