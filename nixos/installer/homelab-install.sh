#!/usr/bin/env bash
set -Eeuo pipefail

EXPECTED_MODEL="${EXPECTED_MODEL:-UMISRPEYJ512MML1QWQ}"
EXPECTED_SERIAL="${EXPECTED_SERIAL:-5CDFB805B1C0282D}"
PROTECTED_DATA_UUID="${PROTECTED_DATA_UUID:-1b56c28a-d39c-4677-847d-6d77b1c22979}"
DATA_DISK_FSTYPE="xfs"
TEMPLATE_DIR="/etc/nixos/nixos-homestead-template"
OFFLINE_NIXPKGS_DIR="/etc/nixos/nixpkgs-offline"
OFFLINE_NIXPKGS_PATH_FILE="/etc/nixos/nixpkgs-offline-path"
TARGET_REPO="/mnt/etc/nixos/nixos-homestead"

TARGET_DISK=""
CONFIRM_WIPE=""
LAN_IFACE=""
ADMIN_USER=""
ADMIN_PASS=""
ADMIN_UID="1000"
ADMIN_GID="1000"
WEB_PORT="80"
NET_MODE=""
STATIC_IP=""
NETMASK_INPUT=""
STATIC_PREFIX=""
STATIC_GATEWAY=""
DNS_INPUT=""
DNS_SERVERS=()
DRY_RUN=0
RECOVER=""
RECOVERY_HOST=homeserver
RECOVERY_SHARES='data = "data"; media = "media"; public = "public";'
RECOVERY_SHARES_RESTORED=0
RECOVERY_SCRATCH=""
RECOVERY_DEVICE=""
RECOVERY_MODE=""
RECOVERY_DISK_ID=""
RECOVERY_EXT_SUMMARY=""

usage() {
  cat <<'EOF'
Usage: sudo homelab-install [options]
  --recover /path/nas.zip  Recover using a trusted HarborDesk backup, original data disk and blank replacement disk
  --disk /dev/XXX          Target system disk to wipe and partition (auto-detects --expected-model/--expected-serial)
  --expected-model MODEL   Expected target system disk model (env: EXPECTED_MODEL, default: UMISRPEYJ512MML1QWQ)
  --expected-serial SERIAL Expected target system disk serial (env: EXPECTED_SERIAL, default: 5CDFB805B1C0282D)
  --protected-uuid UUID    Protected data disk UUID that must never be wiped (env: PROTECTED_DATA_UUID)
  --iface IFACE            LAN interface for network, Samba & HarborDesk firewall (auto-detected if omitted)
  --user NAME              Username for SSH/sudo, Samba & HarborDesk (prompted interactively if omitted)
  --net-mode dhcp|static   Network mode (prompted interactively if omitted)
  --ip ADDRESS             Static IPv4 address (e.g. 192.168.1.50)
  --netmask MASK|PREFIX    Subnet mask or CIDR prefix (e.g. 255.255.255.0 or 24)
  --gateway ADDRESS        IPv4 default gateway (e.g. 192.168.1.1)
  --dns SERVERS            DNS servers, comma/space separated (e.g. 223.5.5.5,119.29.29.29)
  --uid UID                User UID (default: 1000)
  --gid GID                User GID (default: 1000)
  --web-port PORT          HarborDesk Web UI TCP port (default: 80)
  --confirm-wipe /dev/XXX  Skip interactive YES prompt (must exactly match target disk)
  --dry-run                Show detection, partition plan, and generated settings.nix without writing
  --help                   Show this help
EOF
}

die() { printf '[homelab-install] ERROR: %s\n' "$*" >&2; exit 1; }
log() { printf '[homelab-install] %s\n' "$*"; }

is_valid_username() {
  local name="$1"
  if ! [[ "$name" =~ ^[a-z_][a-z0-9_-]{0,31}$ ]]; then
    return 1
  fi
  case "$name" in
    root|harbordesk|nobody|nixos|messagebus|bin|daemon|sshd|nscd|polkituser|systemd-*)
      return 1
      ;;
  esac
  return 0
}

escape_env_value() {
  local val="$1"
  val="${val//\\/\\\\}"
  val="${val//\"/\\\"}"
  printf '%s' "$val"
}

is_valid_ipv4() {
  local ip="$1"
  if ! [[ "$ip" =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})$ ]]; then
    return 1
  fi
  local o
  for o in "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}" "${BASH_REMATCH[4]}"; do
    if ((10#$o > 255)); then
      return 1
    fi
  done
  return 0
}

mask_to_prefix() {
  local raw="${1#/}"
  if [[ "$raw" =~ ^[0-9]+$ ]]; then
    if ((10#$raw >= 1 && 10#$raw <= 32)); then
      printf '%d' "$((10#$raw))"
      return 0
    fi
    return 1
  fi
  if ! is_valid_ipv4 "$raw"; then
    return 1
  fi
  local o bits="" val bit
  IFS='.' read -r -a octets <<<"$raw"
  for o in "${octets[@]}"; do
    val=$((10#$o))
    for ((bit = 7; bit >= 0; bit--)); do
      if (((val >> bit) & 1)); then
        bits+="1"
      else
        bits+="0"
      fi
    done
  done
  if ! [[ "$bits" =~ ^1+0*$ ]]; then
    return 1
  fi
  local ones="${bits%%0*}"
  printf '%d' "${#ones}"
}

prefix_to_mask() {
  local prefix="$1"
  local mask_octets=()
  local rem="$prefix"
  local _ val
  for _ in 1 2 3 4; do
    if ((rem >= 8)); then
      val=255
      rem=$((rem - 8))
    elif ((rem > 0)); then
      val=$((256 - (1 << (8 - rem))))
      rem=0
    else
      val=0
    fi
    mask_octets+=("$val")
  done
  printf '%s.%s.%s.%s' "${mask_octets[0]}" "${mask_octets[1]}" "${mask_octets[2]}" "${mask_octets[3]}"
}

parse_dns_list() {
  local raw="$1"
  local cleaned entry
  DNS_SERVERS=()
  cleaned="${raw//,/ }"
  for entry in $cleaned; do
    if ! is_valid_ipv4 "$entry"; then
      return 1
    fi
    DNS_SERVERS+=("$entry")
  done
  if ((${#DNS_SERVERS[@]} == 0)); then
    return 1
  fi
  return 0
}

prompt_ipv4() {
  local label="$1"
  local default_val="$2"
  local val=""
  while true; do
    if [[ -n "$default_val" ]]; then
      read -r -p "$label [$default_val]: " val
      val="${val:-$default_val}"
    else
      read -r -p "$label: " val
    fi
    if is_valid_ipv4 "$val"; then
      printf '%s' "$val"
      return 0
    fi
    echo "  Invalid IPv4 address: $val (example: 192.168.1.50)" >&2
  done
}

while (($#)); do
  case "$1" in
    --recover) (($# >= 2)) && [[ -n "$2" ]] || die "Missing trusted backup"; RECOVER="$2"; shift 2 ;;
    --disk) (($# >= 2)) || die "Missing value for --disk"; TARGET_DISK="$2"; shift 2 ;;
    --expected-model) (($# >= 2)) || die "Missing value for --expected-model"; EXPECTED_MODEL="$2"; shift 2 ;;
    --expected-serial) (($# >= 2)) || die "Missing value for --expected-serial"; EXPECTED_SERIAL="$2"; shift 2 ;;
    --protected-uuid) (($# >= 2)) || die "Missing value for --protected-uuid"; PROTECTED_DATA_UUID="$2"; shift 2 ;;
    --iface) (($# >= 2)) || die "Missing value for --iface"; LAN_IFACE="$2"; shift 2 ;;
    --user) (($# >= 2)) || die "Missing value for --user"; ADMIN_USER="$2"; shift 2 ;;
    --net-mode) (($# >= 2)) || die "Missing value for --net-mode"; NET_MODE="$2"; shift 2 ;;
    --ip) (($# >= 2)) || die "Missing value for --ip"; STATIC_IP="$2"; shift 2 ;;
    --netmask) (($# >= 2)) || die "Missing value for --netmask"; NETMASK_INPUT="$2"; shift 2 ;;
    --gateway) (($# >= 2)) || die "Missing value for --gateway"; STATIC_GATEWAY="$2"; shift 2 ;;
    --dns) (($# >= 2)) || die "Missing value for --dns"; DNS_INPUT="$2"; shift 2 ;;
    --uid) (($# >= 2)) || die "Missing value for --uid"; ADMIN_UID="$2"; shift 2 ;;
    --gid) (($# >= 2)) || die "Missing value for --gid"; ADMIN_GID="$2"; shift 2 ;;
    --web-port) (($# >= 2)) || die "Missing value for --web-port"; WEB_PORT="$2"; shift 2 ;;
    --confirm-wipe) (($# >= 2)) || die "Missing value for --confirm-wipe"; CONFIRM_WIPE="$2"; shift 2 ;;
    --dry-run) DRY_RUN=1; shift ;;
    --help|-h) usage; exit 0 ;;
    *) die "Unknown argument: $1" ;;
  esac
done

if [[ -n "$RECOVER" ]]; then
  [[ "$RECOVER" == /* && -f "$RECOVER" && -r "$RECOVER" ]] || die "Use an absolute path to a trusted backup"
  [[ -z "$CONFIRM_WIPE" ]] || die "Recovery requires interactive wipe confirmation"
  RECOVERY_SCRATCH="$(mktemp -d)"
  cleanup_recovery() {
    if mountpoint -q "$RECOVERY_SCRATCH/original"; then
      umount "$RECOVERY_SCRATCH/original" || return 1
    fi
    if [[ -d "$RECOVERY_SCRATCH/original" ]]; then rmdir "$RECOVERY_SCRATCH/original" || return 1; fi
    rm -rf --one-file-system -- "$RECOVERY_SCRATCH"
  }
  trap cleanup_recovery EXIT
  # Validate the small, declarative subset before using any value. Never source a backup.
  # Read up to 1 MiB + 1 byte without triggering SIGPIPE under set -o pipefail.
  { unzip -p "$RECOVER" manifest.json || [[ $? -eq 141 ]]; } | head -c 1048577 > "$RECOVERY_SCRATCH/manifest"
  (( $(stat -c %s "$RECOVERY_SCRATCH/manifest") <= 1048576 )) || die "Oversized recovery manifest"
  jq -se '
    select(length==1) | .[0] |
    select(.format=="harbordesk/workspace-v1" and .dataDir=="/srv/storage/system/harbordesk" and .stacksDir=="/srv/storage/stacks") |
    .recovery | select(.version==1 and .storage.mountPoint=="/srv/storage" and
    (.storage.uuid|test("^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$")) and
    (.storage.fsType=="xfs" or .storage.fsType=="ext4" or .storage.fsType=="btrfs") and
    (.hostName|test("^[a-zA-Z0-9][a-zA-Z0-9-]{0,62}$")) and
    (.admin.uid>=1000 and .admin.gid>=1000) and
    (.shares|type=="object" and length>0 and all(to_entries[];
      (.key|test("^[A-Za-z0-9_-]+$")) and (.value|test("^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$")) and
      (.value|test("^(system|syshelper)(/|$)")|not))))' "$RECOVERY_SCRATCH/manifest" > "$RECOVERY_SCRATCH/profile" || die "Unsupported NAS backup, layout or share paths"
  profile() { jq -r "$1" "$RECOVERY_SCRATCH/profile"; }
  ADMIN_USER="$(profile .admin.name)"
  [[ -n "$ADMIN_USER" ]] || die "Invalid recovery administrator"
  ADMIN_UID="$(profile .admin.uid)"
  ADMIN_GID="$(profile .admin.gid)"
  WEB_PORT="$(profile .port)"
  PROTECTED_DATA_UUID="$(profile .storage.uuid)"
  DATA_DISK_FSTYPE="$(profile .storage.fsType)"
  RECOVERY_HOST="$(profile .hostName)"
  RECOVERY_SHARES="$(profile '.shares|to_entries[]|(.key|@json)+" = "+(.value|@json)+";"')"
  RECOVERY_SHARES_RESTORED=1
  if [[ -z "$NET_MODE" ]]; then
    if [[ -n "$STATIC_IP" || -n "$NETMASK_INPUT" || -n "$STATIC_GATEWAY" || -n "$DNS_INPUT" ]]; then
      NET_MODE="static"
    else
      NET_MODE="$(profile '.network.mode // ""')"
    fi
  fi
  if [[ "$NET_MODE" == "static" ]]; then
    [[ -n "$STATIC_IP" ]] || STATIC_IP="$(profile '.network.address // ""')"
    [[ -n "$NETMASK_INPUT" ]] || NETMASK_INPUT="$(profile '.network.prefixLength // ""')"
    [[ -n "$STATIC_GATEWAY" ]] || STATIC_GATEWAY="$(profile '.network.gateway // ""')"
    [[ -n "$DNS_INPUT" ]] || DNS_INPUT="$(profile '(.network.dns // []) | join(",")')"
  fi
  RECOVERY_EXT_SUMMARY="$(jq -r '
    def b(v): if v == null then "unknown" elif v then "enabled" else "disabled" end;
    def s(v): if v == null or v == "" then "none" else (v | tostring) end;
    [
      "flakeAttr=" + ((.harbordesk.flakeAttr // "homeserver") | tostring),
      "dataDir=" + s(.harbordesk.dataDir),
      "cookieSecure=" + b(.harbordesk.cookieSecure),
      "ssd=" + (if .ssd == null or ((.ssd.uuid // "") == "" and (.ssd.mountPoint // "") == "") then "none" else ((.ssd.mountPoint // "unset") + "(" + (.ssd.fsType // "unknown") + ",uuid=" + (if (.ssd.uuid // "") == "" then "unset" else .ssd.uuid end) + ")") end),
      "lecooEcHwmon=" + b(.hardware.lecooEcHwmon),
      "dataBackup=" + b(.extensions.dataBackup),
      "ups=" + b(.extensions.ups.enable) + (if .extensions.ups.enable == true then "(" + (.extensions.ups.mode // "unknown") + ")" else "" end),
      "snapraid=" + b(.extensions.snapraid.enable) + (if .extensions.snapraid.enable == true then "(scrub=" + b(.extensions.snapraid.scrubEnable) + ")" else "" end)
    ] | join(", ")
  ' "$RECOVERY_SCRATCH/profile")"
  log "Recovery profile: $RECOVERY_HOST, primary disk $PROTECTED_DATA_UUID. The old system SSD and its Docker volumes must be kept separately."
  log "Recovery settings snapshot (non-sensitive): $RECOVERY_EXT_SUMMARY"
  if [[ "$(profile .inventoryComplete)" != true ]]; then log "Warning: Docker inventory missing or incomplete"; fi
  profile '.containers[]? | [.name, .image, ([.mounts[]?.Source]|join(",")), .depends] | @tsv'
fi

if ! [[ "$ADMIN_UID" =~ ^[0-9]+$ ]] || ! [[ "$ADMIN_GID" =~ ^[0-9]+$ ]]; then
  die "UID and GID must be integers"
fi
if ! [[ "$WEB_PORT" =~ ^[0-9]+$ ]] || ((WEB_PORT < 1 || WEB_PORT > 65535)); then
  die "Invalid --web-port"
fi
if [[ -n "$NET_MODE" && "$NET_MODE" != "dhcp" && "$NET_MODE" != "static" ]]; then
  die "Invalid --net-mode: $NET_MODE (must be dhcp or static)"
fi
if [[ -n "$ADMIN_USER" ]] && ! is_valid_username "$ADMIN_USER"; then
  die "Invalid username '$ADMIN_USER' (use lowercase letters, digits, '_', '-'; cannot be reserved)"
fi

if ((! DRY_RUN)); then
  [[ $EUID -eq 0 ]] || die "Please run as root: sudo homelab-install"
fi
[[ -d "$TEMPLATE_DIR" ]] || die "Missing embedded project template at $TEMPLATE_DIR"

for tool in lsblk jq parted mkfs.fat mkswap mkfs.ext4 mkfs.xfs blkid findmnt udevadm ip; do
  command -v "$tool" >/dev/null || die "Missing required tool: $tool"
done

trim_id() {
  printf '%s' "$1" | sed -E 's/[[:space:].]+$//' | sed -E 's/^[[:space:]]+//'
}

resolve_parent_disk() {
  local dev="$1" cur pk base slave s typ
  cur="$(readlink -f "$dev" 2>/dev/null || printf '%s' "$dev")"
  for _ in 1 2 3 4 5; do
    pk="$(lsblk -no PKNAME "$cur" 2>/dev/null | head -n1 || true)"
    if [[ -n "$pk" ]]; then
      cur="/dev/$pk"
      continue
    fi
    base="${cur##*/}"
    if [[ "$base" == dm-* && -d "/sys/block/$base/slaves" ]]; then
      slave=""
      for s in "/sys/block/$base/slaves"/*; do
        [[ -e "$s" ]] || continue
        slave="${s##*/}"
        break
      done
      if [[ -n "$slave" ]]; then
        cur="/dev/$slave"
        continue
      fi
    fi
    break
  done
  typ="$(lsblk -dnro TYPE "$cur" 2>/dev/null || true)"
  if [[ "$typ" == "disk" ]]; then
    printf '%s' "$cur"
  fi
}

boot_parent_disk=""
for mp in /iso /run/archiso /run/media; do
  src="$(findmnt -no SOURCE "$mp" 2>/dev/null || true)"
  if [[ -n "$src" && "$src" == /dev/* ]]; then
    resolved="$(resolve_parent_disk "$src" || true)"
    if [[ -n "$resolved" ]]; then
      boot_parent_disk="$resolved"
      break
    fi
  fi
done

echo "=== Detected block devices ==="
lsblk -o NAME,PATH,SIZE,TYPE,MODEL,SERIAL,FSTYPE,LABEL,UUID,MOUNTPOINTS
echo

declare -A candidate_seq=()
if [[ -z "$TARGET_DISK" ]]; then
  matched=()
  candidates=()
  while IFS= read -r row; do
    path="$(jq -r '.path' <<<"$row")"
    model="$(trim_id "$(jq -r '.model // ""' <<<"$row")")"
    serial="$(trim_id "$(jq -r '.serial // ""' <<<"$row")")"
    size="$(jq -r '.size // 0' <<<"$row")"
    if [[ -n "$boot_parent_disk" && "$path" == "$boot_parent_disk" ]]; then
      continue
    fi
    if [[ "$path" == /dev/loop* || "$path" == /dev/ram* || "$path" == /dev/sr* || "$path" == /dev/zram* ]]; then
      continue
    fi
    candidate_seq["$path"]=$(cat "/sys/class/block/${path##*/}/diskseq") || die "Cannot identify $path"
    candidates+=("$path|$size|$model|$serial")
    if [[ "$model" == *"$EXPECTED_MODEL"* || "$serial" == "$EXPECTED_SERIAL" ]]; then
      matched+=("$path")
    fi
  done < <(lsblk -J -b -d -o PATH,SIZE,TYPE,MODEL,SERIAL | jq -c '.blockdevices[] | select(.type=="disk")')

  if ((${#matched[@]} == 1)); then
    TARGET_DISK="${matched[0]}"
    log "Auto-selected target system disk: $TARGET_DISK (matched $EXPECTED_MODEL / $EXPECTED_SERIAL)"
  else
    ((${#candidates[@]} > 0)) || die "No candidate physical disks found"
    if ((DRY_RUN)); then
      TARGET_DISK="${candidates[0]%%|*}"
      log "[dry-run] No unique match for $EXPECTED_MODEL / $EXPECTED_SERIAL; previewing with first candidate $TARGET_DISK"
    else
      echo "Could not uniquely auto-match $EXPECTED_MODEL ($EXPECTED_SERIAL). Please choose target system disk:"
      idx=1
      for c in "${candidates[@]}"; do
        IFS='|' read -r cpath csize cmodel cserial <<<"$c"
        printf '  [%d] %s  (%s GiB, model=%s, serial=%s)\n' "$idx" "$cpath" "$(awk -v b="$csize" 'BEGIN{printf "%.1f", b/1073741824}')" "${cmodel:-unknown}" "${cserial:-unknown}"
        idx=$((idx + 1))
      done
      read -r -p "Enter disk number (or q to abort): " choice
      if ! [[ "$choice" =~ ^[0-9]+$ ]] || ((choice < 1 || choice > ${#candidates[@]})); then
        die "Aborted"
      fi
      TARGET_DISK="${candidates[$((choice - 1))]%%|*}"
    fi
  fi
fi

TARGET_DISK="$(readlink -f "$TARGET_DISK")"
[[ -b "$TARGET_DISK" ]] || die "Target disk is not a block device: $TARGET_DISK"
[[ "$(lsblk -dnro TYPE "$TARGET_DISK")" == "disk" ]] || die "Target must be a whole disk, not a partition: $TARGET_DISK"
if [[ -n "$boot_parent_disk" && "$TARGET_DISK" == "$boot_parent_disk" ]]; then
  die "Refusing to wipe the live boot device: $TARGET_DISK"
fi

disk_sequence() {
  local seq
  seq=$(cat "/sys/class/block/${TARGET_DISK##*/}/diskseq") || return 1
  [[ "$seq" =~ ^[0-9]+$ ]] || return 1
  printf '%s' "$seq"
}
target_seq=$(disk_sequence) || die "Cannot identify target disk"
[[ "${candidate_seq[$TARGET_DISK]:-$target_seq}" == "$target_seq" ]] || die "Selected disk changed"

check_target() {
  local uuids mounts seq
  seq=$(disk_sequence) || die "Target disappeared"
  [[ "$seq" == "$target_seq" ]] || die "Target disk was replaced"
  uuids=$(lsblk -rno UUID "$TARGET_DISK") || die "Cannot read target UUIDs"
  if grep -Fixq -- "$PROTECTED_DATA_UUID" <<<"$uuids"; then
    die "SAFETY ABORT: $TARGET_DISK contains protected data partition UUID $PROTECTED_DATA_UUID!"
  fi
  mounts=$(lsblk -rno MOUNTPOINTS "$TARGET_DISK") || die "Cannot inspect target mounts"
  if ((! DRY_RUN)) && [[ "$mounts" =~ [^[:space:]] ]]; then
    die "Target disk $TARGET_DISK has mounted partitions; unmount them first."
  fi
}

check_replacement() {
  local devices
  devices="$(lsblk -nrpo PATH "$TARGET_DISK")" || die "Unable to inspect target"
  [[ "$devices" == "$TARGET_DISK" ]] || die "Recovery requires a blank target without partitions"
  [[ -z "$(wipefs -n --noheadings --output TYPE "$TARGET_DISK" || echo unknown)" ]] || die "Recovery target contains signatures"
  [[ "$(stat -Lc '%t:%T' "$TARGET_DISK")" == "$RECOVERY_DISK_ID" ]] || die "Target changed during recovery"
  [[ "$(blkid -s UUID -o value "$RECOVERY_DEVICE")" == "$PROTECTED_DATA_UUID" ]] || die "Data disk changed"
  [[ "$(resolve_parent_disk "$RECOVERY_DEVICE")" != "$TARGET_DISK" ]] || die "Never overwrite original storage"
}

if [[ -n "$RECOVER" ]]; then
  RECOVERY_DEVICE="$(blkid -c /dev/null -t "UUID=$PROTECTED_DATA_UUID" -o device || true)"
  if ((DRY_RUN)); then
    if [[ -b "$RECOVERY_DEVICE" ]]; then
      actual_fs="$(blkid -s TYPE -o value "$RECOVERY_DEVICE" || true)"
      if [[ "$actual_fs" == "$DATA_DISK_FSTYPE" ]]; then
        log "[dry-run] Matched original data disk $RECOVERY_DEVICE ($actual_fs, UUID $PROTECTED_DATA_UUID)."
      else
        log "[dry-run] WARNING: Matching UUID device $RECOVERY_DEVICE has filesystem '${actual_fs:-unknown}' (expected '$DATA_DISK_FSTYPE')."
      fi
      if [[ "$(resolve_parent_disk "$RECOVERY_DEVICE" || true)" == "$TARGET_DISK" ]]; then
        die "Never overwrite original storage"
      fi
    else
      log "[dry-run] Original data disk (UUID $PROTECTED_DATA_UUID) is not currently visible; skipping device match check."
    fi
    RECOVERY_MODE=dry-run
    log "[dry-run] Skipping backup archive extraction and read-only mount inspection."
  else
    [[ -b "$RECOVERY_DEVICE" ]] || die "Connect exactly one matching original data disk"
    [[ "$(blkid -s TYPE -o value "$RECOVERY_DEVICE")" == "$DATA_DISK_FSTYPE" ]] || die "Unexpected data filesystem"
    RECOVERY_DISK_ID="$(stat -Lc '%t:%T' "$TARGET_DISK")"
    check_replacement
    # All backup validation and staging happen before the first destructive command.
    HARBORDESK_DATA_DIR="$RECOVERY_SCRATCH/data" HARBORDESK_STACKS_DIR="$RECOVERY_SCRATCH/stacks" \
      harbordesk -restore "$RECOVER" -restore-companion || die "Invalid workspace archive"
    original="$RECOVERY_SCRATCH/original"
    mkdir "$original"
    case "$DATA_DISK_FSTYPE" in
      ext4) ro_opts="ro,nosuid,nodev,noexec,noload" ;;
      btrfs) ro_opts="ro,nosuid,nodev,noexec,rescue=nologreplay" ;;
      *) ro_opts="ro,nosuid,nodev,noexec,norecovery" ;;
    esac
    mount -o "$ro_opts" "$RECOVERY_DEVICE" "$original"
    for item in system system/harbordesk stacks; do
      [[ ! -L "$original/$item" ]] || die "Refusing a symlink in a recovery path"
    done
    if [[ -f "$original/system/harbordesk/harbordesk.db" && -s "$original/system/harbordesk/secret.key" ]]; then
      RECOVERY_MODE=reuse
      log "Keeping the original workspace and stacks. Existing HarborDesk login remains unchanged."
    elif [[ ! -e "$original/system/harbordesk" && ! -e "$original/stacks" ]]; then
      RECOVERY_MODE=restore
      log "Workspace and stacks absent. Restore both to NEW directories from the validated ZIP."
    else
      die "Partial workspace found. Resolve it manually. No existing directories will be replaced."
    fi
    umount "$original"
  fi
fi

check_target

disk_bytes="$(lsblk -dnbo SIZE "$TARGET_DISK")"
disk_mib=$((disk_bytes / 1048576))
((disk_mib >= 12288)) || die "Target disk $TARGET_DISK is too small (${disk_mib} MiB; need >= 12288 MiB)"

if [[ "$TARGET_DISK" =~ [0-9]$ ]]; then
  part_prefix="${TARGET_DISK}p"
else
  part_prefix="${TARGET_DISK}"
fi
part1="${part_prefix}1"
part2="${part_prefix}2"
part3="${part_prefix}3"
part4="${part_prefix}4"

if ((disk_mib >= 153600)); then
  efi_mib=1024
  swap_mib=8192
  root_mib=98304
else
  efi_mib=1024
  swap_mib=2048
  root_mib=$((disk_mib / 2))
  ((root_mib < 8192)) && root_mib=8192
  ((root_mib > 65536)) && root_mib=65536
fi

efi_start=1
efi_end=$((efi_start + efi_mib))
swap_end=$((efi_end + swap_mib))
root_end=$((swap_end + root_mib))
ssd_mib=$((disk_mib - root_end))
((ssd_mib >= 1024)) || die "Insufficient remaining space for p4 data partition (${ssd_mib} MiB)"

is_interactive=0
if ((! DRY_RUN)) && [[ -z "$CONFIRM_WIPE" ]]; then
  is_interactive=1
fi

# Interactive account setup (shared by Linux/SSH/sudo, Samba, and HarborDesk).
if [[ -z "$ADMIN_USER" ]]; then
  if ((is_interactive)); then
    echo "=== Account Setup (shared by Linux/SSH, Samba & HarborDesk) ==="
    while true; do
      read -r -p "Username (lowercase, e.g. sean): " input_user
      if is_valid_username "$input_user"; then
        ADMIN_USER="$input_user"
        break
      fi
      echo "  Invalid username: '$input_user' (must match ^[a-z_][a-z0-9_-]{0,31}$ and not be reserved)" >&2
    done
  else
    ADMIN_USER="admin"
    if ((DRY_RUN)); then
      log "[dry-run] No --user supplied; previewing with placeholder '$ADMIN_USER'"
    fi
  fi
fi

if ((is_interactive)); then
  while true; do
    IFS= read -r -s -p "Password for '$ADMIN_USER' (min 6 chars): " ADMIN_PASS
    echo
    if ((${#ADMIN_PASS} < 6)); then
      echo "  Password must be at least 6 characters (required by HarborDesk)." >&2
      continue
    fi
    IFS= read -r -s -p "Confirm password for '$ADMIN_USER': " pass_confirm
    echo
    if [[ "$ADMIN_PASS" != "$pass_confirm" ]]; then
      echo "  Passwords do not match, please retry." >&2
      continue
    fi
    unset pass_confirm
    break
  done
  echo
fi

if [[ -z "$LAN_IFACE" ]]; then
  LAN_IFACE="$(ip -o route show default 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}' || true)"
  if [[ -z "$LAN_IFACE" ]]; then
    LAN_IFACE="$(ip -o link show up | awk -F': ' '{print $2}' | grep -vE '^(lo|docker|veth|br-|virbr|tun|tap)' | head -n1 || true)"
  fi
fi

if ((is_interactive)); then
  echo "=== Network Interface ==="
  ip -br link | grep -v '^lo ' || true
  read -r -p "LAN interface for network, Samba & HarborDesk [${LAN_IFACE:-enp3s0}]: " input_iface
  LAN_IFACE="${input_iface:-${LAN_IFACE:-enp3s0}}"
fi
[[ -n "$LAN_IFACE" ]] || die "Could not determine LAN interface; pass --iface"
if ! [[ "$LAN_IFACE" =~ ^[A-Za-z0-9_.:-]{1,15}$ ]]; then
  die "Invalid LAN interface name '$LAN_IFACE' (expected ^[A-Za-z0-9_.:-]{1,15}$)"
fi

# Detect current network values as convenient interactive defaults.
detected_cidr="$(ip -4 -o addr show dev "$LAN_IFACE" scope global 2>/dev/null | awk '{print $4; exit}' || true)"
detected_ip="${detected_cidr%%/*}"
detected_prefix=""
if [[ "$detected_cidr" == */* ]]; then
  detected_prefix="${detected_cidr#*/}"
fi
detected_gw="$(ip -4 route show default dev "$LAN_IFACE" 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="via"){print $(i+1); exit}}' || true)"
detected_dns=""
if [[ -r /etc/resolv.conf ]]; then
  while IFS= read -r ns; do
    if is_valid_ipv4 "$ns"; then
      if [[ -n "$detected_dns" ]]; then
        detected_dns+=",$ns"
      else
        detected_dns="$ns"
      fi
    fi
  done < <(awk '/^nameserver[[:space:]]+/{print $2}' /etc/resolv.conf || true)
fi

if [[ -z "$NET_MODE" ]]; then
  if ((is_interactive)); then
    echo
    echo "=== Network Configuration ($LAN_IFACE) ==="
    echo "  [1] Static IP (IP / Subnet Mask / Gateway / DNS)"
    echo "  [2] DHCP (automatic)"
    read -r -p "Choose [1/2] (default: 1): " net_choice
    net_choice="${net_choice:-1}"
    if [[ "$net_choice" == "1" ]]; then
      NET_MODE="static"
    elif [[ "$net_choice" == "2" ]]; then
      NET_MODE="dhcp"
    else
      die "Invalid network choice: $net_choice"
    fi
  else
    NET_MODE="dhcp"
  fi
fi

if [[ "$NET_MODE" == "static" ]]; then
  if ((is_interactive)); then
    if [[ -z "$STATIC_IP" ]]; then
      STATIC_IP="$(prompt_ipv4 "Static IPv4 address" "$detected_ip")"
    fi
    if [[ -z "$NETMASK_INPUT" ]]; then
      default_mask="255.255.255.0"
      if [[ -n "$detected_prefix" && "$detected_prefix" =~ ^[0-9]+$ ]]; then
        default_mask="$(prefix_to_mask "$detected_prefix")"
      fi
      while true; do
        read -r -p "Subnet mask or CIDR prefix [$default_mask]: " input_mask
        input_mask="${input_mask:-$default_mask}"
        if STATIC_PREFIX="$(mask_to_prefix "$input_mask")"; then
          NETMASK_INPUT="$input_mask"
          break
        fi
        echo "  Invalid subnet mask/prefix: $input_mask (example: 255.255.255.0 or 24)" >&2
      done
    fi
    if [[ -z "$STATIC_GATEWAY" ]]; then
      STATIC_GATEWAY="$(prompt_ipv4 "Default gateway" "$detected_gw")"
    fi
    if [[ -z "$DNS_INPUT" ]]; then
      default_dns="${detected_dns:-${STATIC_GATEWAY}}"
      while true; do
        read -r -p "DNS servers (comma/space separated) [$default_dns]: " input_dns
        input_dns="${input_dns:-$default_dns}"
        if parse_dns_list "$input_dns"; then
          DNS_INPUT="$input_dns"
          break
        fi
        echo "  Invalid DNS server list: $input_dns (example: 223.5.5.5,119.29.29.29)" >&2
      done
    fi
  fi

  if [[ -z "$STATIC_IP" ]] || ! is_valid_ipv4 "$STATIC_IP"; then
    die "Invalid or missing --ip for static mode: $STATIC_IP"
  fi
  if [[ -z "$NETMASK_INPUT" ]]; then
    die "Missing --netmask for static mode (example: 255.255.255.0 or 24)"
  fi
  if ! STATIC_PREFIX="$(mask_to_prefix "$NETMASK_INPUT")"; then
    die "Invalid --netmask: $NETMASK_INPUT (example: 255.255.255.0 or 24)"
  fi
  if [[ -z "$STATIC_GATEWAY" ]] || ! is_valid_ipv4 "$STATIC_GATEWAY"; then
    die "Invalid or missing --gateway for static mode: $STATIC_GATEWAY"
  fi
  if [[ -z "$DNS_INPUT" ]]; then
    DNS_INPUT="$STATIC_GATEWAY"
  fi
  if ! parse_dns_list "$DNS_INPUT"; then
    die "Invalid --dns list: $DNS_INPUT (example: 223.5.5.5,119.29.29.29)"
  fi
fi

offline_mode="online (cache.nixos.org)"
if [[ -d "$OFFLINE_NIXPKGS_DIR" ]]; then
  offline_mode="offline-capable (embedded store + nixpkgs)"
fi

render_dns_nix() {
  local items="" d
  for d in "${DNS_SERVERS[@]}"; do
    if [[ -n "$items" ]]; then
      items+=" "
    fi
    items+="\"$d\""
  done
  printf '[ %s ]' "$items"
}

render_settings() {
  local ssd_uuid="$1"
  cat <<NIX
{
  hostName = "${RECOVERY_HOST}";
  timeZone = "Asia/Shanghai";

  admin = {
    name = "${ADMIN_USER}";
    uid = ${ADMIN_UID};
    gid = ${ADMIN_GID};
    # Password login over SSH is enabled as configured during installation.
    allowPasswordAuth = true;
    authorizedKeys = [ ];
  };

NIX
  if [[ "$NET_MODE" == "static" ]]; then
    local dns_nix
    dns_nix="$(render_dns_nix)"
    cat <<NIX
  network = {
    mode = "static";
    interface = "${LAN_IFACE}";
    address = "${STATIC_IP}";
    prefixLength = ${STATIC_PREFIX};
    gateway = "${STATIC_GATEWAY}";
    dns = ${dns_nix};
  };

NIX
  else
    cat <<NIX
  network = {
    mode = "dhcp";
    interface = null;
    address = null;
    prefixLength = null;
    gateway = null;
    dns = [ ];
  };

NIX
  fi
  cat <<NIX
  storage = {
    # Primary data disk (auto-mounts on boot or hotplug via udev).
    enable = true;
    uuid = "${PROTECTED_DATA_UUID}";
    fsType = "${DATA_DISK_FSTYPE}";
    mountPoint = "/srv/storage";
  };

  ssdData = {
    # Remainder partition (${part4}) on the system disk: Docker data-root + HarborDesk-only files.
    enable = true;
    uuid = "${ssd_uuid}";
    fsType = "xfs";
    mountPoint = "/srv/data-ssd";
  };

  samba = {
    enable = true;
    trustedInterfaces = [ "${LAN_IFACE}" ];
    shares = {
      ${RECOVERY_SHARES}
    };
  };

  harbordesk = {
    enable = true;
    host = "0.0.0.0";
    port = ${WEB_PORT};
    openFirewall = true;
    enableFFmpeg = true;
  };
}
NIX
}

echo
echo "=== Installation Plan ==="
echo "  Install mode:                $offline_mode"
echo "  Target disk (WILL BE WIPED): $TARGET_DISK (${disk_mib} MiB)"
echo "    $part1: ${efi_mib} MiB  FAT32  NIXOS_EFI  -> /boot"
echo "    $part2: ${swap_mib} MiB  swap   NIXOS_SWAP -> [SWAP]"
echo "    $part3: ${root_mib} MiB  ext4   NIXOS_ROOT -> /"
echo "    $part4: ~${ssd_mib} MiB  xfs    SSD_DATA   -> /srv/data-ssd (Docker data-root + HarborDesk files)"
echo "  Protected data disk UUID:    $PROTECTED_DATA_UUID ($DATA_DISK_FSTYPE -> /srv/storage)"
echo "  Account (SSH/Samba/Web):     ${ADMIN_USER} (${ADMIN_UID}:${ADMIN_GID}, password set interactively)"
if [[ "$NET_MODE" == "static" ]]; then
  echo "  Network ($LAN_IFACE):        STATIC ${STATIC_IP}/${STATIC_PREFIX} (mask $(prefix_to_mask "$STATIC_PREFIX"))"
  echo "    Gateway / DNS:             ${STATIC_GATEWAY} / ${DNS_SERVERS[*]}"
else
  echo "  Network ($LAN_IFACE):        DHCP (automatic)"
fi
echo "  Samba shares:                $RECOVERY_SHARES (valid user: ${ADMIN_USER}, $LAN_IFACE)"
echo "  HarborDesk LAN access:       0.0.0.0:${WEB_PORT} (firewall open on $LAN_IFACE)"
echo "  HarborDesk Web UI firewall:  TCP ${WEB_PORT} (open on $LAN_IFACE)"
echo "  HarborDesk FFmpeg & mount:   enabled, default mount storage:/srv/storage:rw"
if [[ -n "$RECOVER" ]]; then
  echo "  Recovery module snapshot:    $RECOVERY_EXT_SUMMARY"
fi
echo

if ((DRY_RUN)); then
  echo "=== [dry-run] Generated settings.nix preview ==="
  render_settings "00000000-0000-4000-8000-000000000000"
  log "[dry-run] Completed with no disk changes."
  exit 0
fi

if [[ -n "$CONFIRM_WIPE" ]]; then
  confirm_canon="$(readlink -f "$CONFIRM_WIPE" 2>/dev/null || printf '%s' "$CONFIRM_WIPE")"
  [[ "$confirm_canon" == "$TARGET_DISK" ]] || die "--confirm-wipe ($CONFIRM_WIPE) does not match target disk ($TARGET_DISK)"
else
  read -r -p "ALL DATA ON $TARGET_DISK WILL BE ERASED. Type YES to continue: " confirm
  [[ "$confirm" == "YES" ]] || die "Aborted by user."
fi

if [[ -n "$RECOVER" ]]; then check_replacement; fi
check_target
log "Partitioning $TARGET_DISK..."
wipefs -af "$TARGET_DISK"
parted -s "$TARGET_DISK" mklabel gpt
parted -s "$TARGET_DISK" mkpart ESP fat32 "${efi_start}MiB" "${efi_end}MiB"
parted -s "$TARGET_DISK" set 1 esp on
parted -s "$TARGET_DISK" mkpart swap linux-swap "${efi_end}MiB" "${swap_end}MiB"
parted -s "$TARGET_DISK" mkpart root ext4 "${swap_end}MiB" "${root_end}MiB"
parted -s "$TARGET_DISK" mkpart ssddata xfs "${root_end}MiB" "100%"
partprobe "$TARGET_DISK" || die "Partition table refresh failed"
udevadm settle

check_target
for part in "$part1" "$part2" "$part3" "$part4"; do
  [[ -b "$part" && "$(lsblk -dnpro PKNAME "$part")" == "$TARGET_DISK" ]] || die "Unexpected partition $part"
done
log "Formatting partitions..."
mkfs.fat -F 32 -n NIXOS_EFI "$part1"
mkswap -L NIXOS_SWAP "$part2"
mkfs.ext4 -F -L NIXOS_ROOT "$part3"
mkfs.xfs -f -L SSD_DATA "$part4"
udevadm settle

SSD_UUID="$(blkid -s UUID -o value "$part4")"
[[ -n "$SSD_UUID" ]] || die "Failed to read UUID of $part4"
log "Formatted $part4 with XFS UUID $SSD_UUID"

log "Mounting target root and EFI partitions..."
cleanup_install_mounts() {
  local rc=$?
  if [[ "$rc" -ne 0 ]]; then
    echo "Installation aborted (exit $rc); cleaning up /mnt mounts and swap..." >&2
    umount -R /mnt 2>/dev/null || true
    swapoff "$part2" 2>/dev/null || true
  fi
  if [[ -n "${RECOVERY_SCRATCH:-}" ]]; then
    if mountpoint -q "$RECOVERY_SCRATCH/original" 2>/dev/null; then
      if ! umount "$RECOVERY_SCRATCH/original"; then
        echo "WARNING: Failed to unmount $RECOVERY_SCRATCH/original; skipping scratch cleanup to protect original data disk." >&2
        return 1
      fi
    fi
    rm -rf --one-file-system -- "$RECOVERY_SCRATCH" 2>/dev/null || true
  fi
}
trap cleanup_install_mounts EXIT
mount "$part3" /mnt
mkdir -p /mnt/boot
mount "$part1" /mnt/boot
swapon "$part2"

log "Copying NixOS Homestead project template to $TARGET_REPO..."
rm -rf "$TARGET_REPO"
mkdir -p "$TARGET_REPO/nixos"
cp -a "$TEMPLATE_DIR/." "$TARGET_REPO/nixos/"
chmod -R u+w "$TARGET_REPO/nixos"

log "Generating hardware-configuration.nix (only /, /boot, swap)..."
nixos-generate-config --root /mnt
cp /mnt/etc/nixos/hardware-configuration.nix "$TARGET_REPO/nixos/hosts/homeserver/hardware-configuration.nix"

if grep -iqE "$PROTECTED_DATA_UUID|$SSD_UUID" "$TARGET_REPO/nixos/hosts/homeserver/hardware-configuration.nix"; then
  die "hardware-configuration.nix unexpectedly references a data partition; inspect before continuing."
fi

log "Writing settings.nix..."
render_settings "$SSD_UUID" > "$TARGET_REPO/nixos/hosts/homeserver/settings.nix"

log "Installing NixOS (flake path:$TARGET_REPO/nixos#homeserver)..."
install_ok=0
offline_nixpkgs_real=""
if [[ -r "$OFFLINE_NIXPKGS_PATH_FILE" ]]; then
  IFS= read -r offline_nixpkgs_real < "$OFFLINE_NIXPKGS_PATH_FILE" || offline_nixpkgs_real=""
fi
if [[ -z "$offline_nixpkgs_real" && -e "$OFFLINE_NIXPKGS_DIR" ]]; then
  offline_nixpkgs_real="$(readlink -f "$OFFLINE_NIXPKGS_DIR" || true)"
fi
if [[ -n "$offline_nixpkgs_real" && -d "$offline_nixpkgs_real" && ! -L "$offline_nixpkgs_real" ]]; then
  log "Trying offline install from embedded Nix store ($offline_nixpkgs_real)..."
  # Build in the live host store first so Nix reuses embedded build-time tools
  # (nixos-install --flake uses --store /mnt, which misses host-store build inputs),
  # then install the resulting closure into /mnt.
  if offline_system="$(nix build \
      --offline \
      --no-link \
      --print-out-paths \
      --no-write-lock-file \
      --option experimental-features 'nix-command flakes' \
      --option flake-registry "" \
      --override-input nixpkgs "path:${offline_nixpkgs_real}" \
      "path:${TARGET_REPO}/nixos#nixosConfigurations.homeserver.config.system.build.toplevel")" \
    && [[ "$offline_system" == /nix/store/* && -e "$offline_system" ]] \
    && nixos-install --no-root-passwd \
      --no-channel-copy \
      --system "$offline_system" \
      --option experimental-features 'nix-command flakes' \
      --option substituters "auto?trusted=1"; then
    install_ok=1
  else
    log "Offline install did not complete; retrying online from cache.nixos.org..."
  fi
elif [[ -e "$OFFLINE_NIXPKGS_DIR" || -e "$OFFLINE_NIXPKGS_PATH_FILE" ]]; then
  log "WARNING: Could not resolve embedded nixpkgs directory; retrying online..."
fi

if ((! install_ok)); then
  nixos-install --no-root-passwd \
    --no-channel-copy \
    --option experimental-features 'nix-command flakes' \
    --flake "path:${TARGET_REPO}/nixos#homeserver"
fi

if [[ -n "$RECOVER" ]]; then
  if [[ "$RECOVERY_MODE" == restore ]]; then
    [[ "$(blkid -s UUID -o value "$RECOVERY_DEVICE")" == "$PROTECTED_DATA_UUID" ]] || die "Original disk changed"
    mount -o nosuid,nodev,noexec "$RECOVERY_DEVICE" "$original"
    [[ ! -L "$original/system" && ! -L "$original/stacks" && ! -L "$original/system/harbordesk" && ! -e "$original/system/harbordesk" && ! -e "$original/stacks" ]] || die "Recovery paths changed"
    mkdir -p "$original/system"
    chown -R "$ADMIN_UID:$ADMIN_GID" "$RECOVERY_SCRATCH/data" "$RECOVERY_SCRATCH/stacks"
    if [[ -d "$RECOVERY_SCRATCH/data/syshelper" ]]; then
      chown -R 0:0 "$RECOVERY_SCRATCH/data/syshelper"
    fi
    staged="$(mktemp -d "$original/.recovery-XXXXXXXX")"
    cp -a "$RECOVERY_SCRATCH/data" "$RECOVERY_SCRATCH/stacks" "$staged/"
    mv -T --update=none-fail "$staged/stacks" "$original/stacks"
    if ! mv -T --update=none-fail "$staged/data" "$original/system/harbordesk"; then
      mv -T --update=none-fail "$original/stacks" "$staged/stacks"
      die "Could not publish the restored workspace. Staged data remains in $staged"
    fi
    rmdir "$staged"
    umount "$original"
  fi
  install -D -m 0600 "$RECOVERY_SCRATCH/profile" /mnt/etc/homelab/recovery.pending
  log "Verify /var/log/homestead-recovery.log after the first boot. Docker volumes require separate recovery."
fi

if [[ -n "$ADMIN_PASS" ]]; then
  log "Configuring password for '$ADMIN_USER' (Linux/SSH/sudo)..."
  printf '%s:%s\n' "$ADMIN_USER" "$ADMIN_PASS" | nixos-enter --root /mnt -c chpasswd

  log "Writing one-time bootstrap credentials for Samba & HarborDesk (0600 root:root, auto-deleted after first start)..."
  install -d -m 0700 -o root -g root /mnt/etc/homelab
  (
    umask 077
    printf '%s\n' "$ADMIN_PASS" > /mnt/etc/homelab/samba-bootstrap.pass
    escaped_user="$(escape_env_value "$ADMIN_USER")"
    escaped_pass="$(escape_env_value "$ADMIN_PASS")"
    printf 'HARBORDESK_ADMIN_USER="%s"\nHARBORDESK_ADMIN_PASS="%s"\n' "$escaped_user" "$escaped_pass" > /mnt/etc/homelab/harbordesk-bootstrap.env
  )
  chmod 0600 /mnt/etc/homelab/samba-bootstrap.pass /mnt/etc/homelab/harbordesk-bootstrap.env
  unset ADMIN_PASS
elif [[ -n "$CONFIRM_WIPE" ]]; then
  echo
  log "WARNING: No password was set for '$ADMIN_USER' (non-interactive --confirm-wipe)."
  log "WARNING: SSH password login will NOT work until you set a password via local console"
  log "WARNING: or configure admin.authorizedKeys in $TARGET_REPO/nixos/hosts/homeserver/settings.nix."
fi

if ((is_interactive)); then
  echo
  log "Set password for 'root' (for local console recovery; SSH root password login is disabled by default unless admin.allowRootPasswordLogin = true):"
  nixos-enter --root /mnt -c 'passwd root'
fi

if ((is_interactive)); then
  log "Syncing and unmounting /mnt..."
  sync
  umount -R /mnt || true
  swapoff "$part2" || true
fi
trap - EXIT
if [[ -n "${RECOVERY_SCRATCH:-}" ]]; then
  rm -rf "$RECOVERY_SCRATCH" 2>/dev/null || true
fi

display_ip="<server-ip>"
if [[ "$NET_MODE" == "static" ]]; then
  display_ip="$STATIC_IP"
fi

echo
log "=== Installation Complete ==="
log "1. Reboot and remove the installer USB/ISO."
log "2. Log in via SSH: ssh ${ADMIN_USER}@${display_ip}"
log "3. Insert the ${DATA_DISK_FSTYPE^^} data disk (UUID $PROTECTED_DATA_UUID) at any time:"
log "   it will auto-mount to /srv/storage and initialize Samba & HarborDesk with user '${ADMIN_USER}' and your password."
log "4. Access HarborDesk on LAN at: http://${display_ip}:${WEB_PORT}"
if [[ "$RECOVERY_SHARES_RESTORED" -eq 1 ]]; then
  log "   Restored Samba shares from recovery backup (see settings.nix)"
else
  log "   Access Samba shares at: \\\\${display_ip}\\data, \\\\${display_ip}\\media, \\\\${display_ip}\\public"
fi
log "5. Reminder: on existing Unraid data, adjust 99:100 ownership to ${ADMIN_UID}:${ADMIN_GID} when ready."
if [[ -n "$RECOVER" ]]; then
  log "=== Recovery Extension Modules to Manually Verify ==="
  log "   Snapshot from backup: ${RECOVERY_EXT_SUMMARY:-unavailable}"
  log "   - harbordesk.flakeAttr / harbordesk.cookieSecure / harbordesk.dataDir"
  log "   - harbordesk.trustedProxies / harbordesk.defaultMounts"
  log "   - docker.allowBridgeHostAccess"
  log "   - hardware.lecooEcHwmon (kernel module compatibility)"
  log "   - dataBackup (Restic / Rclone repositories & runtime credentials)"
  log "   - ups (mode, device/host, and runtime passwordFile)"
  log "   - snapraid (parityFiles, contentFiles, dataDisks, exclude)"
  log "   - Docker volumes / old system SSD data and Compose stacks (/srv/storage/stacks)"
fi
if ((! is_interactive)); then
  log "6. Note: /mnt and $part2 swap were left active for inspection; run 'sync && umount -R /mnt && swapoff $part2' if not rebooting immediately."
fi
