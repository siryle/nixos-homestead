#!/usr/bin/env bash
# One-click release script for nixos-homestead.
# Core rule: try VMware builder first -> if unreachable, fall back to local Nix
# (or WSL Nix) -> NEVER build on production.

set -euo pipefail

VM_HOST="192.168.80.129"
VM_USER="root"
VM_KEY=""
VM_KNOWN_HOSTS=""
PROD_HOST="10.10.10.10"
PROD_USER="sean"
PROD_KEY=""
PROD_KNOWN_HOSTS=""
FLAKE_ATTR="homeserver-prod"
PROD_REPO="/etc/nixos/nixos-homestead"
VM_REPO="/etc/nixos/nixos-homestead"
BUILD_ISO=0
SKIP_PROD=0
SKIP_LEGACY_DB_CHECK=0
AUTO_ROLLBACK=0
DRY_RUN=0
SUDO_PASSWORD_FILE=""
EXPORT_ISO_DIRS=()

sq() {
  printf "'%s'" "${1//\'/\'\\\'\'}"
}

usage() {
  cat <<'EOF'
Usage: deploy-from-vm.sh [options]

Options:
  --vm-host HOST            VMware builder host (default: 192.168.80.129)
  --vm-user USER            VMware builder SSH user (default: root)
  --vm-key PATH             Optional SSH private key for VMware builder
  --vm-known-hosts PATH     Optional known_hosts file for VMware builder
  --prod-host HOST          Production host (default: 10.10.10.10)
  --prod-user USER          Production SSH user (default: sean)
  --prod-key PATH           Optional SSH private key for production host
  --prod-known-hosts PATH   Optional known_hosts file for production host
  --flake-attr ATTR         Flake nixosConfigurations attribute (default: homeserver-prod)
  --build-iso               Also build packages.x86_64-linux.installerIso and verify SHA-256
  --export-iso-dir DIR      Directory to export ISO and .sha256 into (repeatable)
  --skip-prod               Build (and optionally export ISO) without deploying to production
  --skip-legacy-db-check    Skip the legacy HarborDesk DB path safety check
  --auto-rollback           Automatically roll back system profile and Git HEAD on switch/healthcheck failure
  --dry-run                 Show selected builder and plan without making changes
  --sudo-password-file PATH Optional file with prod sudo password (passed via stdin, never logged)
  -h, --help                Show this help message
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --vm-host)
      VM_HOST="${2:?missing value for --vm-host}"
      shift 2
      ;;
    --vm-user)
      VM_USER="${2:?missing value for --vm-user}"
      shift 2
      ;;
    --vm-key)
      VM_KEY="${2:?missing value for --vm-key}"
      shift 2
      ;;
    --vm-known-hosts)
      VM_KNOWN_HOSTS="${2:?missing value for --vm-known-hosts}"
      shift 2
      ;;
    --prod-host)
      PROD_HOST="${2:?missing value for --prod-host}"
      shift 2
      ;;
    --prod-user)
      PROD_USER="${2:?missing value for --prod-user}"
      shift 2
      ;;
    --prod-key)
      PROD_KEY="${2:?missing value for --prod-key}"
      shift 2
      ;;
    --prod-known-hosts)
      PROD_KNOWN_HOSTS="${2:?missing value for --prod-known-hosts}"
      shift 2
      ;;
    --flake-attr)
      FLAKE_ATTR="${2:?missing value for --flake-attr}"
      shift 2
      ;;
    --build-iso)
      BUILD_ISO=1
      shift
      ;;
    --export-iso-dir)
      EXPORT_ISO_DIRS+=("${2:?missing value for --export-iso-dir}")
      shift 2
      ;;
    --skip-prod)
      SKIP_PROD=1
      shift
      ;;
    --skip-legacy-db-check)
      SKIP_LEGACY_DB_CHECK=1
      shift
      ;;
    --auto-rollback)
      AUTO_ROLLBACK=1
      shift
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --sudo-password-file)
      SUDO_PASSWORD_FILE="${2:?missing value for --sudo-password-file}"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if [[ ! "$FLAKE_ATTR" =~ ^[A-Za-z0-9._-]+$ ]]; then
  echo "ERROR: Invalid --flake-attr '$FLAKE_ATTR'" >&2
  exit 1
fi

for cmd in git ssh scp tar gzip comm sort sha256sum; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "ERROR: Required command not found: $cmd" >&2
    exit 1
  fi
done

if [ -n "$SUDO_PASSWORD_FILE" ]; then
  if [ ! -f "$SUDO_PASSWORD_FILE" ]; then
    echo "ERROR: Sudo password file not found: $SUDO_PASSWORD_FILE" >&2
    exit 1
  fi
  if [ -z "$(head -n1 "$SUDO_PASSWORD_FILE" | tr -d '\r')" ]; then
    echo "ERROR: Sudo password file is empty: $SUDO_PASSWORD_FILE" >&2
    exit 1
  fi
fi

REPO_ROOT="$(git rev-parse --show-toplevel)"
COMMIT="$(git -C "$REPO_ROOT" rev-parse HEAD)"
SHORT_COMMIT="$(printf '%s' "$COMMIT" | cut -c1-7)"

if [ "${#EXPORT_ISO_DIRS[@]}" -eq 0 ]; then
  EXPORT_ISO_DIRS=("$REPO_ROOT")
fi

log_step() {
  printf '\n==> %s\n' "$1"
}

build_ssh_opts() {
  local key="$1" known_hosts="$2" timeout="$3"
  SSH_OPTS=(
    -o BatchMode=yes
    -o "ConnectTimeout=$timeout"
    -o ServerAliveInterval=15
    -o ServerAliveCountMax=4
  )
  if [ -n "$key" ] && [ -f "$key" ]; then
    SSH_OPTS+=(-i "$key")
  fi
  if [ -n "$known_hosts" ] && [ -f "$known_hosts" ]; then
    SSH_OPTS+=(-o "UserKnownHostsFile=$known_hosts" -o StrictHostKeyChecking=yes)
  else
    SSH_OPTS+=(-o StrictHostKeyChecking=accept-new)
  fi
}

VM_TARGET="${VM_USER}@${VM_HOST}"
PROD_TARGET="${PROD_USER}@${PROD_HOST}"

if [ -n "$VM_KEY" ] && [ ! -f "$VM_KEY" ]; then
  echo "WARNING: VM SSH key file not found: ${VM_KEY} (proceeding without -i)" >&2
fi
if [ -n "$PROD_KEY" ] && [ ! -f "$PROD_KEY" ]; then
  echo "WARNING: Production SSH key file not found: ${PROD_KEY} (proceeding without -i)" >&2
fi
if [ -n "$VM_KNOWN_HOSTS" ]; then
  if [ ! -f "$VM_KNOWN_HOSTS" ]; then
    echo "ERROR: VM known_hosts file not found: ${VM_KNOWN_HOSTS}" >&2
    exit 1
  fi
else
  echo "WARNING: VM_KNOWN_HOSTS is unset; SSH to ${VM_TARGET} will use StrictHostKeyChecking=accept-new (TOFU). Pass --vm-known-hosts for strict host-key verification." >&2
fi
if [ -n "$PROD_KNOWN_HOSTS" ]; then
  if [ ! -f "$PROD_KNOWN_HOSTS" ]; then
    echo "ERROR: Production known_hosts file not found: ${PROD_KNOWN_HOSTS}" >&2
    exit 1
  fi
elif [ "$SKIP_PROD" -eq 0 ]; then
  echo "WARNING: PROD_KNOWN_HOSTS is unset; SSH to ${PROD_TARGET} will use StrictHostKeyChecking=accept-new (TOFU). Pass --prod-known-hosts for strict host-key verification." >&2
fi

build_ssh_opts "$VM_KEY" "$VM_KNOWN_HOSTS" 5
VM_SSH_OPTS=("${SSH_OPTS[@]}")
build_ssh_opts "$PROD_KEY" "$PROD_KNOWN_HOSTS" 10
PROD_SSH_OPTS=("${SSH_OPTS[@]}")

log_step "1. Checking Git working tree (${SHORT_COMMIT})"
DIRTY="$(git -C "$REPO_ROOT" status --porcelain)"
if [ -n "$DIRTY" ]; then
  if [ "$DRY_RUN" -eq 1 ]; then
    echo "WARNING: Working tree is dirty (continuing due to --dry-run)." >&2
  else
    echo "ERROR: Git working tree is dirty. Commit or stash changes first." >&2
    exit 1
  fi
else
  echo "    Clean HEAD at ${COMMIT}"
fi

log_step "2. Selecting builder (VMware first, local Nix fallback, NEVER production)"
BUILDER_MODE=""
if ssh "${VM_SSH_OPTS[@]}" "$VM_TARGET" true >/dev/null 2>&1; then
  BUILDER_MODE="vmware"
  echo "    Selected builder: VMware (${VM_TARGET})"
elif command -v nix >/dev/null 2>&1; then
  BUILDER_MODE="local-nix"
  echo "    VMware unreachable; selected builder: local nix"
elif command -v wsl >/dev/null 2>&1 && wsl -e sh -c 'command -v nix >/dev/null 2>&1' >/dev/null 2>&1; then
  BUILDER_MODE="wsl-nix"
  echo "    VMware unreachable; selected builder: WSL nix"
else
  echo "ERROR: VMware builder (${VM_TARGET}) is unreachable and no local Nix (native or WSL) was found." >&2
  echo "ERROR: Refusing to build on production (${PROD_HOST})." >&2
  exit 1
fi

if [ "$DRY_RUN" -eq 1 ]; then
  log_step "Dry-run plan"
  echo "    Repo:          ${REPO_ROOT}"
  echo "    Commit:        ${COMMIT}"
  echo "    FlakeAttr:     ${FLAKE_ATTR}"
  echo "    BuilderMode:   ${BUILDER_MODE}"
  echo "    BuildIso:      ${BUILD_ISO}"
  echo "    ExportIsoDirs: ${EXPORT_ISO_DIRS[*]}"
  echo "    SkipProd:      ${SKIP_PROD}"
  echo "    AutoRollback:  ${AUTO_ROLLBACK}"
  echo "    SkipLegacyDb:  ${SKIP_LEGACY_DB_CHECK}"
  if [ "$SKIP_PROD" -eq 0 ]; then
    echo "    ProdTarget:    ${PROD_TARGET} (${PROD_REPO})"
  fi
  printf '\nDry run complete. No changes were made.\n'
  exit 0
fi

RUN_ID="${SHORT_COMMIT}-$(date +%Y%m%d%H%M%S)-$$"
LOCAL_TMP="$(mktemp -d "${TMPDIR:-/tmp}/nixos-deploy-${RUN_ID}-XXXXXX")"
BUILDER_WORK="/tmp/deploy-homestead-${RUN_ID}"
PROD_TMP="/tmp/deploy-prod-${RUN_ID}"
BUILDER_DIR_CREATED=0
PROD_DIR_CREATED=0

cleanup() {
  if [ "$BUILDER_DIR_CREATED" -eq 1 ]; then
    case "$BUILDER_MODE" in
      vmware)
        ssh "${VM_SSH_OPTS[@]}" "$VM_TARGET" "rm -rf $(sq "$BUILDER_WORK")" >/dev/null 2>&1 || true
        ;;
      wsl-nix)
        wsl -e rm -rf "$BUILDER_WORK" >/dev/null 2>&1 || true
        ;;
      local-nix)
        rm -rf "$BUILDER_WORK" >/dev/null 2>&1 || true
        ;;
    esac
  fi
  if [ "$PROD_DIR_CREATED" -eq 1 ]; then
    ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "rm -rf $(sq "$PROD_TMP")" >/dev/null 2>&1 || true
  fi
  if [ -d "$LOCAL_TMP" ]; then
    rm -rf "$LOCAL_TMP"
  fi
}
trap cleanup EXIT

run_builder_stdin() {
  case "$BUILDER_MODE" in
    vmware)
      ssh "${VM_SSH_OPTS[@]}" "$VM_TARGET" "bash -s"
      ;;
    wsl-nix)
      wsl -e bash -s
      ;;
    local-nix)
      bash -s
      ;;
  esac
}

run_builder_cmd() {
  local cmd="$1"
  case "$BUILDER_MODE" in
    vmware)
      ssh "${VM_SSH_OPTS[@]}" "$VM_TARGET" "$cmd"
      ;;
    wsl-nix)
      wsl -e bash -lc "$cmd"
      ;;
    local-nix)
      bash -lc "$cmd"
      ;;
  esac
}

LOCAL_ARCHIVE="${LOCAL_TMP}/nixos-${SHORT_COMMIT}.tar.gz"
LOCAL_BUNDLE="${LOCAL_TMP}/repo-${SHORT_COMMIT}.bundle"
LOCAL_PROD_CLOSURE="${LOCAL_TMP}/prod-closure.txt"
LOCAL_CLOSURE_GZ="${LOCAL_TMP}/closure-diff.nar.gz"
LOCAL_APPLY_SH="${LOCAL_TMP}/apply.sh"

log_step "3. Packaging committed nixos/ archive"
git -C "$REPO_ROOT" archive --format=tar.gz -o "$LOCAL_ARCHIVE" "$COMMIT" nixos
if [ "$SKIP_PROD" -eq 0 ]; then
  git -C "$REPO_ROOT" bundle create "$LOCAL_BUNDLE" HEAD
fi

log_step "4. Uploading source to builder (${BUILDER_MODE}) and building ${FLAKE_ATTR}"
ARCHIVE_FOR_BUILDER=""
case "$BUILDER_MODE" in
  vmware)
    BUILDER_DIR_CREATED=1
    ssh "${VM_SSH_OPTS[@]}" "$VM_TARGET" "mkdir -p $(sq "$BUILDER_WORK") && chmod 0700 $(sq "$BUILDER_WORK")"
    ARCHIVE_FOR_BUILDER="${BUILDER_WORK}/nixos.tar.gz"
    scp "${VM_SSH_OPTS[@]}" "$LOCAL_ARCHIVE" "${VM_TARGET}:${ARCHIVE_FOR_BUILDER}"
    ;;
  wsl-nix)
    BUILDER_DIR_CREATED=1
    wsl -e bash -c "mkdir -p $(sq "$BUILDER_WORK") && chmod 0700 $(sq "$BUILDER_WORK")"
    ARCHIVE_FOR_BUILDER="$(wsl -e wslpath -a "$LOCAL_ARCHIVE" | tr -d '\r')"
    ;;
  local-nix)
    BUILDER_DIR_CREATED=1
    mkdir -p "$BUILDER_WORK" && chmod 0700 "$BUILDER_WORK"
    ARCHIVE_FOR_BUILDER="$LOCAL_ARCHIVE"
    ;;
esac

PRESERVE_VM_HOMESERVER=0
if [ "$BUILDER_MODE" = "vmware" ] && [ "$FLAKE_ATTR" = "homeserver" ] && [ "$BUILD_ISO" -eq 0 ]; then
  PRESERVE_VM_HOMESERVER=1
fi

run_builder_stdin <<EOF
set -euo pipefail
WORK=$(sq "$BUILDER_WORK")
ARCHIVE=$(sq "$ARCHIVE_FOR_BUILDER")
FLAKE_ATTR=$(sq "$FLAKE_ATTR")
PRESERVE_VM_HOMESERVER=$(sq "$PRESERVE_VM_HOMESERVER")
BUILD_ISO=$(sq "$BUILD_ISO")
VM_REPO=$(sq "$VM_REPO")

mkdir -p "\$WORK/src"
tar -xzf "\$ARCHIVE" -C "\$WORK/src"

if [ "\$PRESERVE_VM_HOMESERVER" = "1" ]; then
  for f in hardware-configuration.nix settings.nix; do
    if [ -f "\$VM_REPO/nixos/hosts/homeserver/\$f" ]; then
      cp -p "\$VM_REPO/nixos/hosts/homeserver/\$f" "\$WORK/src/nixos/hosts/homeserver/\$f"
      echo "Preserved VM hosts/homeserver/\$f"
    fi
  done
fi

TOPLEVEL=\$(nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths --no-write-lock-file "path:\$WORK/src/nixos#nixosConfigurations.\${FLAKE_ATTR}.config.system.build.toplevel" | tail -n1)
if [[ ! "\$TOPLEVEL" =~ ^/nix/store/[A-Za-z0-9._+-]+\$ ]]; then
  echo "ERROR: Unexpected toplevel store path from nix build: \$TOPLEVEL" >&2
  exit 1
fi
printf '%s\n' "\$TOPLEVEL" > "\$WORK/toplevel.path"
echo "TOPLEVEL=\$TOPLEVEL"

if [ "\$BUILD_ISO" = "1" ]; then
  ISO_OUT=\$(nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths --no-write-lock-file "path:\$WORK/src/nixos#packages.x86_64-linux.installerIso" | tail -n1)
  if [ -f "\$ISO_OUT" ]; then
    ISO_FILE="\$ISO_OUT"
  else
    ISO_FILE=\$(find "\$ISO_OUT" -maxdepth 3 -type f -name '*.iso' | head -n1)
  fi
  if [ -z "\$ISO_FILE" ] || [ ! -f "\$ISO_FILE" ]; then
    echo "ERROR: Built installerIso output did not contain an .iso file: \$ISO_OUT" >&2
    exit 1
  fi
  ISO_NAME=\$(basename "\$ISO_FILE")
  ISO_SHA=\$(sha256sum "\$ISO_FILE" | awk '{print \$1}')
  printf '%s\n' "\$ISO_FILE" > "\$WORK/iso.path"
  printf '%s\n' "\$ISO_NAME" > "\$WORK/iso.name"
  printf '%s\n' "\$ISO_SHA" > "\$WORK/iso.sha256"
  echo "ISO_FILE=\$ISO_FILE"
  echo "ISO_SHA=\$ISO_SHA"
fi
EOF

TOPLEVEL_PATH="$(run_builder_cmd "cat $(sq "${BUILDER_WORK}/toplevel.path")" | tr -d '\r')"
if [[ ! "$TOPLEVEL_PATH" =~ ^/nix/store/[A-Za-z0-9._+-]+$ ]]; then
  echo "ERROR: Unexpected toplevel store path: ${TOPLEVEL_PATH}" >&2
  exit 1
fi
echo "    Built toplevel: ${TOPLEVEL_PATH}"

if [ "$BUILD_ISO" -eq 1 ]; then
  log_step "5. Exporting and verifying installer ISO"
  ISO_REMOTE_PATH="$(run_builder_cmd "cat $(sq "${BUILDER_WORK}/iso.path")" | tr -d '\r')"
  ISO_NAME="$(run_builder_cmd "cat $(sq "${BUILDER_WORK}/iso.name")" | tr -d '\r')"
  ISO_EXPECTED_SHA="$(run_builder_cmd "cat $(sq "${BUILDER_WORK}/iso.sha256")" | tr -d '\r' | tr '[:upper:]' '[:lower:]')"
  LOCAL_ISO_PARTIAL="${LOCAL_TMP}/${ISO_NAME}.partial"
  LOCAL_ISO="${LOCAL_TMP}/${ISO_NAME}"

  case "$BUILDER_MODE" in
    vmware)
      scp "${VM_SSH_OPTS[@]}" "${VM_TARGET}:${ISO_REMOTE_PATH}" "$LOCAL_ISO_PARTIAL"
      ;;
    wsl-nix)
      WSL_DEST="$(wsl -e wslpath -a "$LOCAL_ISO_PARTIAL" | tr -d '\r')"
      wsl -e cp -f "$ISO_REMOTE_PATH" "$WSL_DEST"
      ;;
    local-nix)
      cp -f "$ISO_REMOTE_PATH" "$LOCAL_ISO_PARTIAL"
      ;;
  esac

  ACTUAL_SHA="$(sha256sum "$LOCAL_ISO_PARTIAL" | awk '{print $1}' | tr '[:upper:]' '[:lower:]')"
  if [ "$ACTUAL_SHA" != "$ISO_EXPECTED_SHA" ]; then
    echo "ERROR: ISO SHA-256 mismatch (expected ${ISO_EXPECTED_SHA}, got ${ACTUAL_SHA})" >&2
    exit 1
  fi
  mv -f "$LOCAL_ISO_PARTIAL" "$LOCAL_ISO"
  echo "    Verified ISO SHA-256: ${ACTUAL_SHA}"

  for dir in "${EXPORT_ISO_DIRS[@]}"; do
    mkdir -p "$dir"
    cp -f "$LOCAL_ISO" "${dir}/${ISO_NAME}.tmp"
    mv -f "${dir}/${ISO_NAME}.tmp" "${dir}/${ISO_NAME}"
    printf '%s  %s\n' "$ACTUAL_SHA" "$ISO_NAME" > "${dir}/${ISO_NAME}.sha256.tmp"
    mv -f "${dir}/${ISO_NAME}.sha256.tmp" "${dir}/${ISO_NAME}.sha256"
    echo "    Exported ISO to ${dir}/${ISO_NAME} (+ .sha256)"
  done
fi

if [ "$SKIP_PROD" -eq 0 ]; then
  log_step "6. Deploying closure diff and git bundle to production (${PROD_TARGET})"
  if ! ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" true >/dev/null 2>&1; then
    echo "ERROR: Cannot reach production host ${PROD_TARGET} via SSH." >&2
    exit 1
  fi

  PREV_SYSTEM=""
  if [ "$AUTO_ROLLBACK" -eq 1 ]; then
    PREV_SYSTEM="$(ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "readlink -f /run/current-system" | tr -d '\r')"
    if [[ ! "$PREV_SYSTEM" =~ ^/nix/store/[A-Za-z0-9._+-]+$ ]]; then
      echo "ERROR: Unexpected current system path for rollback: ${PREV_SYSTEM}" >&2
      exit 1
    fi
    echo "    Captured rollback baseline: ${PREV_SYSTEM}"
  fi

  ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "nix-store -qR /run/current-system" | tr -d '\r' > "$LOCAL_PROD_CLOSURE"

  PROD_CLOSURE_FOR_BUILDER=""
  case "$BUILDER_MODE" in
    vmware)
      PROD_CLOSURE_FOR_BUILDER="${BUILDER_WORK}/prod-closure.txt"
      scp "${VM_SSH_OPTS[@]}" "$LOCAL_PROD_CLOSURE" "${VM_TARGET}:${PROD_CLOSURE_FOR_BUILDER}"
      ;;
    wsl-nix)
      PROD_CLOSURE_FOR_BUILDER="$(wsl -e wslpath -a "$LOCAL_PROD_CLOSURE" | tr -d '\r')"
      ;;
    local-nix)
      PROD_CLOSURE_FOR_BUILDER="$LOCAL_PROD_CLOSURE"
      ;;
  esac

  run_builder_stdin <<EOF
set -euo pipefail
WORK=$(sq "$BUILDER_WORK")
TOPLEVEL=$(sq "$TOPLEVEL_PATH")
PROD_LIST=$(sq "$PROD_CLOSURE_FOR_BUILDER")

tr -d '\r' < "\$PROD_LIST" | sed '/^[[:space:]]*$/d' | LC_ALL=C sort -u > "\$WORK/prod.sorted"
nix-store -qR "\$TOPLEVEL" | tr -d '\r' | sed '/^[[:space:]]*$/d' | LC_ALL=C sort -u > "\$WORK/target.sorted"
comm -23 "\$WORK/target.sorted" "\$WORK/prod.sorted" > "\$WORK/diff.paths"
MISSING_COUNT=\$(wc -l < "\$WORK/diff.paths" | tr -d '[:space:]')
printf '%s\n' "\$MISSING_COUNT" > "\$WORK/diff.count"
echo "Missing store paths to transfer: \$MISSING_COUNT"
if [ "\$MISSING_COUNT" -gt 0 ]; then
  tr '\n' '\0' < "\$WORK/diff.paths" | xargs -0 nix-store --export | gzip -1 > "\$WORK/closure-diff.nar.gz"
else
  : > "\$WORK/closure-diff.nar.gz"
fi
EOF

  MISSING_COUNT="$(run_builder_cmd "cat $(sq "${BUILDER_WORK}/diff.count")" | tr -d '\r')"
  echo "    Missing store paths: ${MISSING_COUNT}"

  if [ "$MISSING_COUNT" -gt 0 ]; then
    case "$BUILDER_MODE" in
      vmware)
        scp "${VM_SSH_OPTS[@]}" "${VM_TARGET}:${BUILDER_WORK}/closure-diff.nar.gz" "$LOCAL_CLOSURE_GZ"
        ;;
      wsl-nix)
        WSL_DST="$(wsl -e wslpath -a "$LOCAL_CLOSURE_GZ" | tr -d '\r')"
        wsl -e cp -f "${BUILDER_WORK}/closure-diff.nar.gz" "$WSL_DST"
        ;;
      local-nix)
        cp -f "${BUILDER_WORK}/closure-diff.nar.gz" "$LOCAL_CLOSURE_GZ"
        ;;
    esac
  else
    : > "$LOCAL_CLOSURE_GZ"
  fi

  PROD_DIR_CREATED=1
  ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "mkdir -p $(sq "$PROD_TMP") && chmod 0700 $(sq "$PROD_TMP")"
  scp "${PROD_SSH_OPTS[@]}" "$LOCAL_BUNDLE" "${PROD_TARGET}:${PROD_TMP}/repo.bundle"
  if [ "$MISSING_COUNT" -gt 0 ]; then
    scp "${PROD_SSH_OPTS[@]}" "$LOCAL_CLOSURE_GZ" "${PROD_TARGET}:${PROD_TMP}/closure-diff.nar.gz"
  fi

  cat > "$LOCAL_APPLY_SH" <<EOF
set -euo pipefail
PROD_TMP=$(sq "$PROD_TMP")
PROD_REPO=$(sq "$PROD_REPO")
TOPLEVEL=$(sq "$TOPLEVEL_PATH")
MISSING_COUNT=$(sq "$MISSING_COUNT")
SKIP_LEGACY_DB_CHECK=$(sq "$SKIP_LEGACY_DB_CHECK")
AUTO_ROLLBACK=$(sq "$AUTO_ROLLBACK")
PREV_SYSTEM=$(sq "$PREV_SYSTEM")
SWITCH_ATTEMPTED=0
GIT_MERGED=0

if [[ ! "\$TOPLEVEL" =~ ^/nix/store/[A-Za-z0-9._+-]+\$ ]]; then
  echo "ERROR: Invalid TOPLEVEL path: \$TOPLEVEL" >&2
  exit 1
fi

mkdir -p /run/lock
exec 9>/run/lock/homestead-deploy.lock
if ! flock -n 9; then
  echo "ERROR: Another deployment is currently running on this host." >&2
  exit 1
fi

rollback_prod() {
  local rc="\${1:-1}"
  trap - INT TERM
  if [ "\$AUTO_ROLLBACK" != "1" ]; then
    exit "\$rc"
  fi
  echo "WARNING: Switch failed (exit \$rc); executing auto-rollback while holding deploy lock..." >&2
  if [ "\$SWITCH_ATTEMPTED" -eq 1 ] && [[ "\$PREV_SYSTEM" =~ ^/nix/store/[A-Za-z0-9._+-]+\$ ]]; then
    echo "Rolling back system profile to \$PREV_SYSTEM..." >&2
    nix-env -p /nix/var/nix/profiles/system --set "\$PREV_SYSTEM" || true
    "\$PREV_SYSTEM/bin/switch-to-configuration" switch || true
  fi
  if [ -r "\$PROD_TMP/prev_git_head" ] && [ -d "\$PROD_REPO/.git" ]; then
    local prev_head cur_head
    prev_head=\$(tr -d '[:space:]' < "\$PROD_TMP/prev_git_head" || true)
    if [[ "\$prev_head" =~ ^[0-9a-fA-F]{40}\$ ]]; then
      cur_head=\$(git -c "safe.directory=\$PROD_REPO" -C "\$PROD_REPO" rev-parse HEAD 2>/dev/null || true)
      if [ -n "\$cur_head" ] && [ "\$cur_head" != "\$prev_head" ]; then
        echo "Resetting \$PROD_REPO HEAD back to \$prev_head (reset --keep)..." >&2
        git -c "safe.directory=\$PROD_REPO" -C "\$PROD_REPO" reset --keep "\$prev_head" || true
      fi
    fi
  fi
  exit "\$rc"
}

on_interrupt() {
  local sig="\${1:-TERM}"
  local rc=143
  if [ "\$sig" = "INT" ]; then rc=130; fi
  trap - INT TERM
  if [ "\$AUTO_ROLLBACK" = "1" ] && { [ "\$SWITCH_ATTEMPTED" -eq 1 ] || [ "\$GIT_MERGED" -eq 1 ]; }; then
    rollback_prod "\$rc"
  fi
  exit "\$rc"
}
trap 'on_interrupt INT' INT
trap 'on_interrupt TERM' TERM

if [ "\$MISSING_COUNT" -gt 0 ]; then
  echo "Importing \$MISSING_COUNT Nix store path(s)..."
  gzip -dc "\$PROD_TMP/closure-diff.nar.gz" | nix-store --import >/dev/null
fi

if [ "\$SKIP_LEGACY_DB_CHECK" != "1" ]; then
  CFG_DATA_DIR=""
  if [ -r "\$TOPLEVEL/etc/systemd/system/harbordesk.service" ]; then
    CFG_DATA_DIR=\$(sed -nE 's/^Environment="HARBORDESK_DATA_DIR=([^"]*)".*/\1/p' "\$TOPLEVEL/etc/systemd/system/harbordesk.service" | head -n1 || true)
  fi
  LEGACY_DB="/srv/storage/appdata/harbordesk/harbordesk.db"
  NEW_DB="/srv/storage/system/harbordesk/harbordesk.db"
  if [ -z "\$CFG_DATA_DIR" ] || [ "\$CFG_DATA_DIR" = "/srv/storage/system/harbordesk" ]; then
    if [ -e "\$LEGACY_DB" ] && [ ! -e "\$NEW_DB" ]; then
      echo "ERROR: Found legacy HarborDesk DB at \$LEGACY_DB while \$NEW_DB does not exist." >&2
      echo "ERROR: Aborting switch to prevent starting HarborDesk with an empty database." >&2
      echo "ERROR: One-time migration command:" >&2
      echo "  sudo systemctl stop harbordesk harbordesk-syshelper && sudo install -d -m 0755 -o root -g root /srv/storage/system && sudo mv /srv/storage/appdata/harbordesk /srv/storage/system/harbordesk" >&2
      exit 2
    fi
  fi
fi

if [ -d "\$PROD_REPO/.git" ]; then
  DIRTY=\$(git -c "safe.directory=\$PROD_REPO" -C "\$PROD_REPO" status --porcelain -uno)
  if [ -n "\$DIRTY" ]; then
    echo "ERROR: Production repo \$PROD_REPO has uncommitted tracked changes:" >&2
    echo "\$DIRTY" >&2
    exit 1
  fi
  git -c "safe.directory=\$PROD_REPO" -C "\$PROD_REPO" rev-parse HEAD > "\$PROD_TMP/prev_git_head" || true
  echo "Fast-forwarding \$PROD_REPO from bundle..."
  git -c "safe.directory=\$PROD_REPO" -C "\$PROD_REPO" fetch "\$PROD_TMP/repo.bundle" HEAD
  git -c "safe.directory=\$PROD_REPO" -C "\$PROD_REPO" merge --ff-only FETCH_HEAD
  GIT_MERGED=1
fi

echo "Activating \$TOPLEVEL..."
SWITCH_ATTEMPTED=1
nix-env -p /nix/var/nix/profiles/system --set "\$TOPLEVEL" || rollback_prod \$?
"\$TOPLEVEL/bin/switch-to-configuration" switch || rollback_prod \$?
trap - INT TERM
EOF
  scp "${PROD_SSH_OPTS[@]}" "$LOCAL_APPLY_SH" "${PROD_TARGET}:${PROD_TMP}/apply.sh"

  if [ -n "$SUDO_PASSWORD_FILE" ]; then
    head -n1 "$SUDO_PASSWORD_FILE" | tr -d '\r' | ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "sudo -S -p '' bash $(sq "${PROD_TMP}/apply.sh")"
  else
    ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "sudo bash $(sq "${PROD_TMP}/apply.sh")"
  fi

  log_step "7. Running HarborDesk healthchecks on production"
  CHECK_BIN="${TOPLEVEL_PATH}/sw/bin/harbordesk-check-release"
  HD_UNIT="${TOPLEVEL_PATH}/etc/systemd/system/harbordesk.service"
  CHECK_RC=0
  ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "if [ -x $(sq "$CHECK_BIN") ]; then out=\$(mktemp); trap 'rm -f \"\$out\"' EXIT; if $(sq "$CHECK_BIN") >\"\$out\" 2>&1; then cat \"\$out\"; else rc=\$?; cat \"\$out\" >&2; if grep -qiE 'permission denied|operation not permitted' \"\$out\"; then exit 77; fi; exit \"\$rc\"; fi; elif [ -e $(sq "$HD_UNIT") ]; then echo $(sq "ERROR: harbordesk-check-release not found or not executable at ${CHECK_BIN} while harbordesk.service is present; failing healthcheck!") >&2; exit 1; else echo $(sq "INFO: harbordesk.service not present in ${TOPLEVEL_PATH}; skipping HarborDesk healthcheck."); fi" || CHECK_RC=$?
  if [ "$CHECK_RC" -eq 77 ]; then
    echo "    Non-sudo healthcheck hit permission denied (ProdUser '${PROD_USER}' may differ from admin.name); retrying harbordesk-check-release via sudo..."
    CHECK_RC=0
    if [ -n "$SUDO_PASSWORD_FILE" ]; then
      head -n1 "$SUDO_PASSWORD_FILE" | tr -d '\r' | ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "sudo -S -p '' $(sq "$CHECK_BIN")" || CHECK_RC=$?
    else
      ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "sudo $(sq "$CHECK_BIN")" || CHECK_RC=$?
    fi
  fi
  if [ "$CHECK_RC" -ne 0 ]; then
    if [ "$AUTO_ROLLBACK" -eq 1 ] && [[ "$PREV_SYSTEM" =~ ^/nix/store/[A-Za-z0-9._+-]+$ ]]; then
      echo "WARNING: Healthchecks failed; rolling back production to ${PREV_SYSTEM} (and restoring Git HEAD if changed)..." >&2
      LOCAL_ROLLBACK_SH="${LOCAL_TMP}/rollback.sh"
      cat > "$LOCAL_ROLLBACK_SH" <<EOF
set -euo pipefail
PROD_TMP=$(sq "$PROD_TMP")
PROD_REPO=$(sq "$PROD_REPO")
PREV_SYSTEM=$(sq "$PREV_SYSTEM")

if [[ ! "\$PREV_SYSTEM" =~ ^/nix/store/[A-Za-z0-9._+-]+\$ ]]; then
  echo "ERROR: Invalid PREV_SYSTEM path: \$PREV_SYSTEM" >&2
  exit 1
fi

mkdir -p /run/lock
exec 9>/run/lock/homestead-deploy.lock
if ! flock -w 30 9; then
  echo "ERROR: Could not acquire deploy lock for rollback." >&2
  exit 1
fi

echo "Rolling back system profile to \$PREV_SYSTEM..."
nix-env -p /nix/var/nix/profiles/system --set "\$PREV_SYSTEM"
"\$PREV_SYSTEM/bin/switch-to-configuration" switch

if [ -r "\$PROD_TMP/prev_git_head" ] && [ -d "\$PROD_REPO/.git" ]; then
  PREV_HEAD=\$(tr -d '[:space:]' < "\$PROD_TMP/prev_git_head" || true)
  if [[ "\$PREV_HEAD" =~ ^[0-9a-fA-F]{40}\$ ]]; then
    CUR_HEAD=\$(git -c "safe.directory=\$PROD_REPO" -C "\$PROD_REPO" rev-parse HEAD 2>/dev/null || true)
    if [ -n "\$CUR_HEAD" ] && [ "\$CUR_HEAD" != "\$PREV_HEAD" ]; then
      echo "Resetting \$PROD_REPO HEAD back to \$PREV_HEAD (reset --keep)..."
      git -c "safe.directory=\$PROD_REPO" -C "\$PROD_REPO" reset --keep "\$PREV_HEAD"
    fi
  fi
fi
EOF
      scp "${PROD_SSH_OPTS[@]}" "$LOCAL_ROLLBACK_SH" "${PROD_TARGET}:${PROD_TMP}/rollback.sh"
      if [ -n "$SUDO_PASSWORD_FILE" ]; then
        head -n1 "$SUDO_PASSWORD_FILE" | tr -d '\r' | ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "sudo -S -p '' bash $(sq "${PROD_TMP}/rollback.sh")"
      else
        ssh "${PROD_SSH_OPTS[@]}" "$PROD_TARGET" "sudo bash $(sq "${PROD_TMP}/rollback.sh")"
      fi
    fi
    exit 1
  fi
fi

printf '\nDeployment completed successfully (%s, builder=%s).\n' "$SHORT_COMMIT" "$BUILDER_MODE"
