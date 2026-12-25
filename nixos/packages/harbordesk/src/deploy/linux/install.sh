#!/usr/bin/env bash
# Native Linux installer. Run from a bundle containing bin/ and deploy/linux/.
set -Eeuo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
BIN_PATH=/usr/local/bin/harbordesk
ENV_PATH=/etc/harbordesk/harbordesk.env
UNIT_PATH=/etc/systemd/system/harbordesk.service
STATE_DIR=/var/lib/harbordesk
STACKS_DIR=/opt/stacks
SERVICE_PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
BINARY=
EXPECTED_CHECKSUM=
BIND_HOST=127.0.0.1
BIND_PORT=8090
INSTALL_DOCKER=0
BIND_SPECIFIED=0
DOCKER_KEYRING=/etc/apt/keyrings/harbordesk-docker.asc
DOCKER_LIST=/etc/apt/sources.list.d/harbordesk-docker.list
DOCKER_KEYRING_CREATED=0
DOCKER_LIST_CREATED=0

log() { printf '[HarborDesk] %s\n' "$*"; }
die() { printf '[HarborDesk] ERROR: %s\n' "$*" >&2; exit 1; }
usage() {
  cat <<'EOF'
Usage: sudo bash deploy/linux/install.sh [options]
  --binary PATH      Use an explicit Linux binary (default: bin/harbordesk-linux-ARCH)
  --checksum SHA256  Verify binary SHA-256 digest before installing
  --host ADDRESS     First install only; default 127.0.0.1 (SSH tunnel access)
  --port PORT        First install only; default 8090
  --install-docker   Install missing Docker Engine/CLI/Compose from Docker's official
                     repository on Debian/Ubuntu. Existing Docker is never replaced.
  --help             Show help
Re-running upgrades the binary/unit and preserves existing environment and data.
EOF
}

parse_args() {
  while (($#)); do
    case "$1" in
      --binary|--checksum|--host|--port)
        (($# >= 2)) && [[ -n "$2" ]] || die "Missing value for $1"
        case "$1" in
          --binary) BINARY=$2 ;;
          --checksum) EXPECTED_CHECKSUM=$2 ;;
          --host) BIND_HOST=$2; BIND_SPECIFIED=1 ;;
          --port) BIND_PORT=$2; BIND_SPECIFIED=1 ;;
        esac
        shift 2 ;;
      --install-docker) INSTALL_DOCKER=1; shift ;;
      --help|-h) usage; exit 0 ;;
      *) die "Unknown option: $1" ;;
    esac
  done
  [[ "$BIND_HOST" =~ ^[a-zA-Z0-9.:-]+$ ]] || die "Invalid host address"
  [[ "$BIND_PORT" =~ ^[0-9]{1,5}$ ]] && ((10#$BIND_PORT >= 1 && 10#$BIND_PORT <= 65535)) || die "Invalid port"
  if [[ -n "$EXPECTED_CHECKSUM" ]]; then
    [[ "$EXPECTED_CHECKSUM" =~ ^[0-9a-fA-F]{64}$ ]] || die "Invalid SHA-256 checksum"
    EXPECTED_CHECKSUM="${EXPECTED_CHECKSUM,,}"
  fi
}

validate_binary() {
  local arch=$1
  [[ -f "$BINARY" && ! -L "$BINARY" ]] || die "Missing binary: $BINARY. Copy the matching bin/ file with deploy/linux/."
  # Reject a wrong-OS/architecture bundle before touching the running service.
  local magic machine expected actual
  magic=$(od -An -tx1 -N6 "$BINARY" | tr -d ' \n')
  machine=$(od -An -tx1 -j18 -N2 "$BINARY" | tr -d ' \n')
  [[ "$arch" == amd64 ]] && expected=3e00 || expected=b700
  [[ "$magic" == 7f454c460201 && "$machine" == "$expected" ]] || die "Binary must be a Linux ELF64 executable for $arch"
  if [[ -n "$EXPECTED_CHECKSUM" ]]; then
    command -v sha256sum >/dev/null || die "Missing system dependency: sha256sum (required for --checksum)"
    read -r actual _ < <(sha256sum "$BINARY")
    [[ "${actual,,}" == "${EXPECTED_CHECKSUM,,}" ]] || die "Binary SHA-256 mismatch: expected ${EXPECTED_CHECKSUM,,}, got ${actual,,}"
  fi
}

preflight() {
  [[ "$(uname -s)" == Linux ]] || die "This installer requires Linux"
  [[ $EUID == 0 ]] || die "Run with sudo bash $SCRIPT_DIR/install.sh"
  [[ -d /run/systemd/system ]] || die "A running systemd system is required"
  local arch
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) die "Supported architectures: amd64, arm64" ;;
  esac
  BINARY=${BINARY:-"$SCRIPT_DIR/../../bin/harbordesk-linux-$arch"}
  validate_binary "$arch"
  [[ -f "$SCRIPT_DIR/harbordesk.service" && -f "$SCRIPT_DIR/harbordesk.env.example" ]] || die "Missing service/environment templates"
  local tool
  for tool in systemctl systemd-run install getent useradd groupadd flock od; do
    command -v "$tool" >/dev/null || die "Missing system dependency: $tool"
  done
  # Serialize upgrades, including package installation and rollback.
  exec 9>/run/lock/harbordesk-install.lock
  flock -n 9 || die "Another HarborDesk installation is running"
  [[ -s /etc/ssl/certs/ca-certificates.crt ]] || die "Install ca-certificates first (apt-get install ca-certificates)"
}

cleanup_docker_repo() {
  if ((DOCKER_LIST_CREATED)); then rm -f -- "$DOCKER_LIST"; DOCKER_LIST_CREATED=0; fi
  if ((DOCKER_KEYRING_CREATED)); then rm -f -- "$DOCKER_KEYRING"; DOCKER_KEYRING_CREATED=0; fi
}

install_docker_if_missing() {
  if ! command -v docker >/dev/null; then
    ((INSTALL_DOCKER)) || die "Docker CLI missing. Install Engine/CLI/Compose, or re-run with --install-docker on Debian/Ubuntu."
    # Never replace an existing daemon or mixed package installation.
    command -v dockerd >/dev/null && die "Existing dockerd detected; install its matching Docker CLI and Compose manually"
    local ID VERSION_CODENAME VERSION_ID arch package
    # /etc/os-release is supplied by the operating system, never by a download.
    . /etc/os-release
    [[ "$ID" == debian || "$ID" == ubuntu ]] || die "--install-docker supports Debian and Ubuntu only"
    [[ "${VERSION_CODENAME:-}" =~ ^[a-z0-9-]+$ ]] || die "Cannot determine distribution codename"
    for package in docker.io docker-ce containerd containerd.io podman-docker; do
      if dpkg-query -W -f='${Status}' "$package" 2>/dev/null | grep -q 'install ok installed'; then
        die "Existing package $package detected; configure its matching CLI/Compose manually"
      fi
    done
    apt-get update
    apt-get install -y ca-certificates curl
    arch=$(dpkg --print-architecture)
    install -d -m 0755 /etc/apt/keyrings
    curl --fail --silent --show-error --location --proto '=https' --tlsv1.2 \
      "https://download.docker.com/linux/$ID/gpg" -o "$INSTALL_TMP/docker.asc"
    trap 'cleanup_docker_repo; trap - ERR INT TERM' ERR
    trap 'cleanup_docker_repo; trap - ERR INT TERM; exit 130' INT
    trap 'cleanup_docker_repo; trap - ERR INT TERM; exit 143' TERM
    [[ -e "$DOCKER_KEYRING" ]] || DOCKER_KEYRING_CREATED=1
    install -m 0644 "$INSTALL_TMP/docker.asc" "$DOCKER_KEYRING"
    [[ -e "$DOCKER_LIST" ]] || DOCKER_LIST_CREATED=1
    printf 'deb [arch=%s signed-by=%s] https://download.docker.com/linux/%s %s stable\n' \
      "$arch" "$DOCKER_KEYRING" "$ID" "$VERSION_CODENAME" > "$DOCKER_LIST"
    apt-get update
    apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
    DOCKER_KEYRING_CREATED=0
    DOCKER_LIST_CREATED=0
    trap - ERR INT TERM
    systemctl enable --now docker
  fi
  docker compose version >/dev/null || die "Compose v2 is missing. Install the Compose plugin matching your existing Docker installation."
  # Start a stopped daemon but never restart an active Docker service.
  if ! systemctl is-active --quiet docker; then systemctl start docker; fi
  getent group docker >/dev/null || die "Missing docker group; check the host Docker installation"
}

configure_account() {
  if ! getent passwd harbordesk >/dev/null; then
    getent group harbordesk >/dev/null || groupadd --system harbordesk
    local nologin
    nologin=$(command -v nologin) || die "Missing nologin"
    useradd --system --gid harbordesk --home-dir "$STATE_DIR" --no-create-home --shell "$nologin" harbordesk
  fi
  getent group harbordesk >/dev/null || die "Existing harbordesk user requires a harbordesk group"
}

configure_files() {
  install -d -o root -g root -m 0755 "$(dirname "$BIN_PATH")" "$(dirname "$UNIT_PATH")"
  install -d -o root -g root -m 0750 "$(dirname "$ENV_PATH")"
  # Existing data ownership is never changed recursively.
  if [[ ! -e "$STATE_DIR" ]]; then install -d -o harbordesk -g harbordesk -m 0750 "$STATE_DIR"; fi
  if [[ ! -e "$STATE_DIR/mounts" ]]; then install -d -o harbordesk -g harbordesk -m 0750 "$STATE_DIR/mounts"; fi
  if [[ ! -e "$STACKS_DIR" ]]; then install -d -o harbordesk -g harbordesk -m 0750 "$STACKS_DIR"; fi
  if [[ ! -e "$ENV_PATH" ]]; then
    sed -e "s/^HOST=.*/HOST=$BIND_HOST/" -e "s/^PORT=.*/PORT=$BIND_PORT/" \
      "$SCRIPT_DIR/harbordesk.env.example" | tr -d '\r' > "$INSTALL_TMP/harbordesk.env"
    install -o root -g root -m 0600 "$INSTALL_TMP/harbordesk.env" "$ENV_PATH"
  else
    log "Preserving $ENV_PATH"
    if ((BIND_SPECIFIED)); then log "--host/--port ignored for existing configuration; edit $ENV_PATH to change them."; fi
  fi
}

# Let systemd parse its own EnvironmentFile syntax. Never source saved config.
run_as_service() {
  systemd-run --quiet --wait --pipe --collect \
    --property=User=harbordesk --property=Group=harbordesk \
    --property=SupplementaryGroups=docker --property="WorkingDirectory=$STATE_DIR" \
    --property="EnvironmentFile=$ENV_PATH" \
    --setenv="HOME=$STATE_DIR" --setenv="PATH=$SERVICE_PATH" "$@"
}

verify_runtime() {
  run_as_service /bin/sh -ec '
    docker version >/dev/null
    docker compose version >/dev/null
    for path in "$HARBORDESK_DATA_DIR" "$HARBORDESK_STACKS_DIR"; do
      if ! test -d "$path" || ! test -r "$path" || ! test -w "$path" || ! test -x "$path"; then
        printf "Service user needs read/write/search permission on %s\n" "$path" >&2
        exit 1
      fi
    done
  ' || die "Service-user checks failed. Check Docker socket/context and directory permissions in $ENV_PATH; existing NAS data ownership was preserved."
}

activate_service() {
  local had_binary=0 had_unit=0 was_active=0 was_enabled=0 layout_was_present=0 attempt
  local old_bin_bak="$BIN_PATH.upgrade-bak" old_unit_bak="$UNIT_PATH.upgrade-bak"
  rm -f -- "$old_bin_bak" "$old_unit_bak" "$BIN_PATH.new" "$UNIT_PATH.new"
  # Stage backups in the same directory so rollback and .previous promotion are atomic same-FS renames.
  [[ ! -e "$BIN_PATH" ]] || { cp -p -- "$BIN_PATH" "$old_bin_bak"; had_binary=1; }
  [[ ! -e "$UNIT_PATH" ]] || { cp -p -- "$UNIT_PATH" "$old_unit_bak"; had_unit=1; }
  systemctl is-active --quiet harbordesk && was_active=1
  systemctl is-enabled --quiet harbordesk && was_enabled=1
  if run_as_service /bin/sh -c 'test -f "$HARBORDESK_DATA_DIR/runtime/layout.json"'; then layout_was_present=1; fi
  tr -d '\r' < "$SCRIPT_DIR/harbordesk.service" > "$INSTALL_TMP/new-unit"
  install -o root -g root -m 0755 "$BINARY" "$BIN_PATH.new"
  install -o root -g root -m 0644 "$INSTALL_TMP/new-unit" "$UNIT_PATH.new"
  trap 'rollback_service "$had_binary" "$had_unit" "$was_active" "$was_enabled" "$layout_was_present"' ERR INT TERM
  # Stop only HarborDesk; Docker and its application containers keep running.
  if ! systemctl stop harbordesk; then
    if ((was_active)); then rollback_service "$had_binary" "$had_unit" "$was_active" "$was_enabled" "$layout_was_present"; fi
  fi
  mv -f -- "$BIN_PATH.new" "$BIN_PATH"
  mv -f -- "$UNIT_PATH.new" "$UNIT_PATH"
  if systemctl daemon-reload && systemctl enable harbordesk && systemctl restart harbordesk; then
    for attempt in {1..15}; do
      if systemctl is-active --quiet harbordesk && run_as_service "$BIN_PATH" --healthcheck; then
        trap - ERR INT TERM
        # Promote staged backups to .previous only after the new service passes health checks.
        if ((had_binary)); then mv -f -- "$old_bin_bak" "$BIN_PATH.previous"; fi
        if ((had_unit)); then mv -f -- "$old_unit_bak" "$UNIT_PATH.previous"; fi
        log "Service enabled and healthy. Both engines (FileShelf and StackPier) start inside HarborDesk."
        return 0
      fi
      sleep 2
    done
  fi
  rollback_service "$had_binary" "$had_unit" "$was_active" "$was_enabled" "$layout_was_present"
}

rollback_service() {
  local had_binary=$1 had_unit=$2 was_active=$3 was_enabled=$4 layout_was_present=${5:-1}
  local old_bin_bak="$BIN_PATH.upgrade-bak" old_unit_bak="$UNIT_PATH.upgrade-bak"
  trap - ERR INT TERM
  log "Startup failed; restoring the previous binary and unit. Data/configuration remain preserved."
  systemctl stop harbordesk || true
  if ((layout_was_present == 0)) && run_as_service /bin/sh -c 'test -f "$HARBORDESK_DATA_DIR/runtime/layout.json"' && ! run_as_service "$BIN_PATH" --prepare-rollback; then
    log "Could not restore pre-migration data paths; retain data and inspect migration state before using an older version."
  fi
  if ((was_enabled == 0)); then systemctl disable harbordesk || true; fi
  rm -f -- "$BIN_PATH.new" "$UNIT_PATH.new"
  if ((had_binary)); then mv -f -- "$old_bin_bak" "$BIN_PATH"; else rm -f -- "$BIN_PATH"; fi
  if ((had_unit)); then mv -f -- "$old_unit_bak" "$UNIT_PATH"; else rm -f -- "$UNIT_PATH"; fi
  systemctl daemon-reload || true
  if ((was_active)); then systemctl start harbordesk || true; fi
  die "Installation failed. Inspect: journalctl -u harbordesk -n 80 --no-pager (database migrations are not rolled back)"
}

main() {
  parse_args "$@"
  preflight
  INSTALL_TMP=$(mktemp -d)
  trap 'cleanup_docker_repo; rm -rf -- "$INSTALL_TMP"' EXIT
  install_docker_if_missing
  configure_account
  configure_files
  verify_runtime
  activate_service
  log "Configuration: $ENV_PATH"
  log "Logs: sudo journalctl -u harbordesk -f"
  log "Default first access: ssh -N -L 8090:127.0.0.1:8090 user@NAS, then http://127.0.0.1:8090"
  log "If HOST/PORT were customized, use their values from the configuration."
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then main "$@"; fi
