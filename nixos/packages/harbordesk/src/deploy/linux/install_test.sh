#!/usr/bin/env bash
# Isolated installer regression. No root, packages, real accounts or systemd needed.
set -Eeuo pipefail
TEST_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
source "$TEST_DIR/install.sh"
TEST_ROOT=$(mktemp -d)
trap 'rm -rf -- "$TEST_ROOT"' EXIT

assert_file() { cmp -s "$1" "$2" || die "Files differ: $1, $2"; }

# Perform real copies and chmods, omitting unavailable Linux account ownership.
install() {
  local args=() mode=0755 directories=0 path
  while (($#)); do
    case "$1" in
      -o|-g) shift 2 ;;
      -m) mode=$2; shift 2 ;;
      -d) directories=1; shift ;;
      *) args+=("$1"); shift ;;
    esac
  done
  if ((directories)); then
    for path in "${args[@]}"; do mkdir -p "$path"; chmod "$mode" "$path"; done
  else
    cp -f -- "${args[@]}"
    chmod "$mode" "${args[${#args[@]}-1]}"
  fi
}
systemctl() {
  printf '%s\n' "$*" >> "$TEST_CASE/systemctl.log"
  case "$1" in
    is-active|is-enabled) [[ "$PREVIOUS_ACTIVE" == 1 ]] ;;
    restart) [[ "$FAIL_START" == 0 ]] || return 1; PREVIOUS_ACTIVE=1 ;;
    stop) PREVIOUS_ACTIVE=0 ;;
    start) PREVIOUS_ACTIVE=1 ;;
    *) return 0 ;;
  esac
}
run_as_service() { [[ "$FAIL_HEALTH" == 0 ]]; }
sleep() { :; }

setup_case() {
  TEST_CASE="$TEST_ROOT/$1"
  mkdir -p "$TEST_CASE"
  BIN_PATH="$TEST_CASE/bin/harbordesk"
  UNIT_PATH="$TEST_CASE/systemd/harbordesk.service"
  ENV_PATH="$TEST_CASE/etc/harbordesk.env"
  STATE_DIR="$TEST_CASE/data"
  STACKS_DIR="$TEST_CASE/stacks"
  INSTALL_TMP="$TEST_CASE/staging"
  mkdir -p "$INSTALL_TMP"
  BINARY="$TEST_CASE/new-binary"
  printf 'new-binary\n' > "$BINARY"
  PREVIOUS_ACTIVE=0
  FAIL_START=0
  FAIL_HEALTH=0
}

setup_case first
configure_files
activate_service
assert_file "$BINARY" "$BIN_PATH"
grep -q '^HOST=127.0.0.1$' "$ENV_PATH"
grep -q '^PORT=80$' "$ENV_PATH"
grep -q '^SupplementaryGroups=docker$' "$UNIT_PATH"
grep -q '^enable harbordesk$' "$TEST_CASE/systemctl.log"
! grep -q $'\r' "$ENV_PATH" || die "Environment contains CRLF"
printf 'ok: initial installation and service enablement\n'

setup_case upgrade
configure_files
printf 'HOST=192.168.1.23\nPORT=9000\nDOCKER_HOST=unix:///custom/docker.sock\n' > "$ENV_PATH"
cp "$ENV_PATH" "$TEST_CASE/saved-env"
printf 'old-binary\n' > "$BIN_PATH"
printf 'old-unit\n' > "$UNIT_PATH"
printf 'NAS data\n' > "$STATE_DIR/keep"
PREVIOUS_ACTIVE=1
configure_files
activate_service
assert_file "$TEST_CASE/saved-env" "$ENV_PATH"
assert_file "$BINARY" "$BIN_PATH"
grep -q old-binary "$BIN_PATH.previous"
grep -q old-unit "$UNIT_PATH.previous"
[[ ! -e "$BIN_PATH.upgrade-bak" && ! -e "$UNIT_PATH.upgrade-bak" && ! -e "$BIN_PATH.new" && ! -e "$UNIT_PATH.new" ]] || die "Upgrade left staging files behind"
grep -q 'NAS data' "$STATE_DIR/keep"
! grep -qE '(stop|restart) docker' "$TEST_CASE/systemctl.log"
printf 'ok: upgrade preserves configuration/data and never restarts Docker\n'

for failure in start health; do
  setup_case "rollback-$failure"
  configure_files
  printf 'old-binary\n' > "$BIN_PATH"
  printf 'old-unit\n' > "$UNIT_PATH"
  printf 'kept-previous-binary\n' > "$BIN_PATH.previous"
  printf 'kept-previous-unit\n' > "$UNIT_PATH.previous"
  PREVIOUS_ACTIVE=1
  [[ "$failure" != start ]] || FAIL_START=1
  [[ "$failure" != health ]] || FAIL_HEALTH=1
  # Do not use `if activate_service`: that disables Bash errexit in the function.
  set +e
  (set -e; activate_service) > "$TEST_CASE/result.log" 2>&1
  status=$?
  set -e
  [[ $status != 0 ]] || die "Failed $failure was reported as successful"
  grep -q old-binary "$BIN_PATH"
  grep -q old-unit "$UNIT_PATH"
  grep -q kept-previous-binary "$BIN_PATH.previous"
  grep -q kept-previous-unit "$UNIT_PATH.previous"
  [[ ! -e "$BIN_PATH.upgrade-bak" && ! -e "$UNIT_PATH.upgrade-bak" && ! -e "$BIN_PATH.new" && ! -e "$UNIT_PATH.new" ]] || die "Rollback left staging files behind"
  grep -q '^start harbordesk$' "$TEST_CASE/systemctl.log"
  [[ -f "$ENV_PATH" ]] || die "Rollback removed environment"
  printf 'ok: %s failure restores previous binary/unit/service without overwriting .previous\n' "$failure"
done

setup_case file-failure
configure_files
printf 'old-binary\n' > "$BIN_PATH"
printf 'old-unit\n' > "$UNIT_PATH"
PREVIOUS_ACTIVE=1
set +e
(
  set -e
  mv() {
    # Fail the unit replacement after stopping the old service and replacing
    # its binary. Rollback moves must still work.
    [[ "${3:-}" != "$UNIT_PATH.new" ]] || return 1
    command mv "$@"
  }
  activate_service
) > "$TEST_CASE/result.log" 2>&1
status=$?
set -e
[[ $status != 0 ]] || die "Failed file replacement was reported as successful"
grep -q old-binary "$BIN_PATH"
grep -q old-unit "$UNIT_PATH"
grep -q '^start harbordesk$' "$TEST_CASE/systemctl.log"
printf 'ok: file replacement failure restores previous binary/unit/service\n'

setup_case fresh-failure
configure_files
FAIL_START=1
set +e
(set -e; activate_service) > "$TEST_CASE/result.log" 2>&1
status=$?
set -e
[[ $status != 0 && ! -e "$BIN_PATH" && ! -e "$UNIT_PATH" && -f "$ENV_PATH" ]] || die "Fresh failure rollback incomplete"
grep -q '^disable harbordesk$' "$TEST_CASE/systemctl.log"
printf 'ok: failed first installation disables/removes service and retains config\n'

for spec in 'amd64:3e00' 'arm64:b700'; do
  arch="${spec%%:*}"
  machine="${spec##*:}"
  BINARY="$TEST_ROOT/fake-$arch"
  printf '\x7fELF\x02\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\x'"${machine:0:2}"'\x'"${machine:2:2}" > "$BINARY"
  validate_binary "$arch"
done
set +e
(BINARY="$TEST_ROOT/fake-arm64"; validate_binary amd64) > "$TEST_ROOT/wrong-arch.log" 2>&1
status=$?
set -e
[[ $status != 0 ]] || die "Wrong CPU architecture accepted"
printf 'ok: ELF binary architecture validation accepts matching arch and rejects mismatch\n'

for invalid in '--port 0' '--port 65536' '--port invalid' '--port' '--host x/y' '--checksum bad' '--checksum' '--unexpected'; do
  read -r -a args <<< "$invalid"
  set +e
  (parse_args "${args[@]}") > "$TEST_ROOT/invalid.log" 2>&1
  status=$?
  set -e
  [[ $status != 0 ]] || die "Invalid arguments accepted: $invalid"
done
printf 'ok: invalid options rejected\n'

BINARY="$TEST_ROOT/fake-amd64"
read -r good_sum _ < <(sha256sum "$BINARY")
(EXPECTED_CHECKSUM="$good_sum"; validate_binary amd64)
(EXPECTED_CHECKSUM="${good_sum^^}"; validate_binary amd64)
set +e
(EXPECTED_CHECKSUM="0000000000000000000000000000000000000000000000000000000000000000"; validate_binary amd64) > "$TEST_ROOT/bad-sum.log" 2>&1
status=$?
set -e
[[ $status != 0 ]] || die "Mismatched checksum accepted"
printf 'ok: --checksum accepts matching SHA-256 and rejects mismatch\n'

DOCKER_KEYRING="$TEST_ROOT/existing-keyring.asc"
DOCKER_LIST="$TEST_ROOT/created-docker.list"
printf 'existing\n' > "$DOCKER_KEYRING"
printf 'partial\n' > "$DOCKER_LIST"
DOCKER_KEYRING_CREATED=0
DOCKER_LIST_CREATED=1
cleanup_docker_repo
[[ -f "$DOCKER_KEYRING" && ! -e "$DOCKER_LIST" ]] || die "Docker repo cleanup removed wrong files"
printf 'ok: Docker apt repo cleanup removes only newly created files\n'
