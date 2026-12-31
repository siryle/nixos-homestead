#!/usr/bin/env bash
# Appended to a quoted deployment header by either client.
set -euo pipefail
SWITCH_ATTEMPTED=0
GIT_MERGED=0

if [[ ! "$TOPLEVEL" =~ ^/nix/store/[A-Za-z0-9._+-]+$ ]]; then
  echo "ERROR: Invalid TOPLEVEL path: $TOPLEVEL" >&2
  exit 1
fi

mkdir -p /run/lock
exec 9>/run/lock/homestead-deploy.lock
if ! flock -n 9; then
  echo "ERROR: Another deployment is currently running on this host." >&2
  exit 1
fi

PREV_SYSTEM=$(readlink -f /run/current-system)
[[ "$PREV_SYSTEM" =~ ^/nix/store/[A-Za-z0-9._+-]+$ ]] || exit 1
profile=/nix/var/nix/profiles/system
PREV_PROFILE=$(readlink -f "$profile" 2>/dev/null || printf '%s' "$PREV_SYSTEM")
repo_head() { git -c "safe.directory=$PROD_REPO" -C "$PROD_REPO" rev-parse HEAD; }

rollback_prod() {
  local rc="${1:-1}"
  trap - INT TERM HUP
  if [ "$AUTO_ROLLBACK" != "1" ]; then
    exit "$rc"
  fi
  echo "WARNING: Switch failed (exit $rc); executing auto-rollback while holding deploy lock..." >&2
  local current
  current=$(readlink -f "$profile")
  if [[ "$current" != "$TOPLEVEL" && "$current" != "$PREV_SYSTEM" && "$current" != "$PREV_PROFILE" ]] ||
     { [[ "$GIT_MERGED" == 1 ]] && [[ "$(repo_head)" != "$REVISION" ]]; }; then
    echo "Deployment superseded. Leaving the current system and repository unchanged." >&2
    exit "$rc"
  fi
  local rb_rc=0
  if [ "$SWITCH_ATTEMPTED" -eq 1 ] && [[ "$PREV_SYSTEM" =~ ^/nix/store/[A-Za-z0-9._+-]+$ ]]; then
    echo "Rolling back system profile to $PREV_SYSTEM..." >&2
    nix-env -p /nix/var/nix/profiles/system --set "$PREV_SYSTEM" || rb_rc=$?
    if [ "$rb_rc" -eq 0 ]; then
      "$PREV_SYSTEM/bin/switch-to-configuration" switch || rb_rc=$?
    fi
  fi
  if [ -r "$PROD_TMP/prev_git_head" ] && [ -d "$PROD_REPO/.git" ]; then
    local prev_head cur_head
    prev_head=$(tr -d '[:space:]' < "$PROD_TMP/prev_git_head" || true)
    if [[ "$prev_head" =~ ^[0-9a-fA-F]{40}$ ]]; then
      cur_head=$(git -c "safe.directory=$PROD_REPO" -C "$PROD_REPO" rev-parse HEAD 2>/dev/null || true)
      if [ -n "$cur_head" ] && [ "$cur_head" != "$prev_head" ]; then
        echo "Resetting $PROD_REPO HEAD back to $prev_head (reset --keep)..." >&2
        git -c "safe.directory=$PROD_REPO" -C "$PROD_REPO" reset --keep "$prev_head" || true
      fi
    fi
  fi
  if [ "$rb_rc" -ne 0 ]; then
    exit "$rb_rc"
  fi
  exit "$rc"
}

on_interrupt() {
  local sig="${1:-TERM}"
  local rc=143
  if [ "$sig" = "INT" ]; then rc=130; fi
  if [ "$sig" = "HUP" ]; then rc=129; fi
  trap - INT TERM HUP
  if [ "$AUTO_ROLLBACK" = "1" ] && { [ "$SWITCH_ATTEMPTED" -eq 1 ] || [ "$GIT_MERGED" -eq 1 ]; }; then
    rollback_prod "$rc"
  fi
  exit "$rc"
}
trap 'on_interrupt INT' INT
trap 'on_interrupt TERM' TERM
trap 'on_interrupt HUP' HUP

if [ "$MISSING_COUNT" -gt 0 ]; then
  echo "Importing $MISSING_COUNT Nix store path(s)..."
  gzip -dc "$PROD_TMP/closure-diff.nar.gz" | nix-store --import >/dev/null
fi

if [ "$SKIP_LEGACY_DB_CHECK" != "1" ]; then
  CFG_DATA_DIR=""
  if [ -r "$TOPLEVEL/etc/systemd/system/harbordesk.service" ]; then
    CFG_DATA_DIR=$(sed -nE 's/^Environment="HARBORDESK_DATA_DIR=([^"]*)".*/\1/p' "$TOPLEVEL/etc/systemd/system/harbordesk.service" | head -n1 || true)
  fi
  LEGACY_DB="/srv/storage/appdata/harbordesk/harbordesk.db"
  NEW_DB="/srv/storage/system/harbordesk/harbordesk.db"
  if [ -z "$CFG_DATA_DIR" ] || [ "$CFG_DATA_DIR" = "/srv/storage/system/harbordesk" ]; then
    if [ -e "$LEGACY_DB" ] && [ ! -e "$NEW_DB" ]; then
      echo "ERROR: Found legacy HarborDesk DB at $LEGACY_DB while $NEW_DB does not exist." >&2
      echo "ERROR: Aborting switch to prevent starting HarborDesk with an empty database." >&2
      echo "ERROR: One-time migration command:" >&2
      echo "  sudo systemctl stop harbordesk harbordesk-syshelper && sudo install -d -m 0755 -o root -g root /srv/storage/system && sudo mv /srv/storage/appdata/harbordesk /srv/storage/system/harbordesk" >&2
      exit 2
    fi
  fi
fi

if [ -d "$PROD_REPO/.git" ]; then
  DIRTY=$(git -c "safe.directory=$PROD_REPO" -C "$PROD_REPO" status --porcelain -uno)
  if [ -n "$DIRTY" ]; then
    echo "ERROR: Production repo $PROD_REPO has uncommitted tracked changes:" >&2
    echo "$DIRTY" >&2
    exit 1
  fi
  repo_head > "$PROD_TMP/prev_git_head"
  echo "Fast-forwarding $PROD_REPO from bundle..."
  git -c "safe.directory=$PROD_REPO" -C "$PROD_REPO" fetch "$PROD_TMP/repo.bundle" HEAD
  if [[ "$(git -c "safe.directory=$PROD_REPO" -C "$PROD_REPO" rev-parse FETCH_HEAD)" != "$REVISION" ]]; then
    echo "ERROR: Bundle revision does not match the built release." >&2
    exit 1
  fi
  git -c "safe.directory=$PROD_REPO" -C "$PROD_REPO" merge --ff-only FETCH_HEAD
  GIT_MERGED=1
  [[ "$(repo_head)" == "$REVISION" ]] || rollback_prod 1
fi

echo "Activating $TOPLEVEL..."
SWITCH_ATTEMPTED=1
nix-env -p /nix/var/nix/profiles/system --set "$TOPLEVEL" || rollback_prod $?
"$TOPLEVEL/bin/switch-to-configuration" switch || rollback_prod $?
check="$TOPLEVEL/sw/bin/harbordesk-check-release"
if [[ -x "$check" ]]; then
  "$check" || rollback_prod $?
elif [[ -e "$TOPLEVEL/etc/systemd/system/harbordesk.service" ]]; then
  echo "Missing HarborDesk health check" >&2
  rollback_prod 1
fi
[[ "$(readlink -f /run/current-system)" == "$TOPLEVEL" ]] || rollback_prod 1
trap - INT TERM HUP
printf 'commit=%s\nversion=%s\nsystem=%s\nprevious=%s\n' "$REVISION" "$HD_VERSION" "$TOPLEVEL" "$PREV_SYSTEM"
