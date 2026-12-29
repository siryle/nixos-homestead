{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.snapraid;
  storageMount = homestead.storage.mountPoint;
  dataPath =
    if homestead.harbordesk.dataDir != null
    then homestead.harbordesk.dataDir
    else "${storageMount}/system/harbordesk";
  alertQueuePath =
    if homestead.harbordesk.dataDir != null
    then "${builtins.dirOf dataPath}/harbordesk-alerts"
    else "${storageMount}/system/harbordesk-alerts";
  adminName = homestead.admin.name;
  statusFile = "/var/lib/harbordesk-status/snapraid.json";
  lockFile = "/run/harbordesk-snapraid.lock";
  dataMountDirs = lib.attrValues cfg.dataDisks;
  parityMountDirs = lib.unique (map builtins.dirOf cfg.parityFiles);
  allMountDirs = lib.unique (dataMountDirs ++ parityMountDirs);
  contentDirs = lib.unique (map builtins.dirOf cfg.contentFiles);

  emitSnapraidAlert = ''
    write_status() {
      local op="$1" ok="$2" rc="$3" summary="$4"
      local status_dir tmp_s
      status_dir="$(dirname ${lib.escapeShellArg statusFile})"
      install -d -m 0755 -- "$status_dir" 2>/dev/null || return 0
      tmp_s="$(mktemp "$status_dir/.snapraid-XXXXXX.tmp" 2>/dev/null || true)"
      [ -n "$tmp_s" ] || return 0
      if jq -n \
        --arg op "$op" \
        --argjson ok "$ok" \
        --argjson exitCode "$rc" \
        --arg summary "$summary" \
        --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        '{operation:$op, ok:$ok, exitCode:$exitCode, summary:$summary, updatedAt:$at}' > "$tmp_s"; then
        chmod 0644 "$tmp_s" || true
        mv -f "$tmp_s" ${lib.escapeShellArg statusFile} || rm -f "$tmp_s"
      else
        rm -f "$tmp_s"
      fi
    }

    emit_alert() {
      local severity="$1" title="$2" body="$3" dedup="$4" resolve="$5"
      local qdir=${lib.escapeShellArg alertQueuePath}
      if [ ! -d "$qdir" ]; then
        echo "WARNING: alert queue directory $qdir does not exist; alert not queued: $title" >&2
        return 0
      fi
      umask 0007
      local tmp
      tmp="$(mktemp "$qdir/.snapraid-XXXXXX.tmp" 2>/dev/null || true)"
      [ -n "$tmp" ] || return 0
      if jq -n \
        --arg event "smart" \
        --arg severity "$severity" \
        --arg title "$title" \
        --arg body "$body" \
        --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        --arg dedup "$dedup" \
        --argjson resolve "$resolve" \
        '{event:$event, severity:$severity, title:$title, body:$body, at:$at, dedupKey:$dedup, resolve:$resolve}' > "$tmp"; then
        chmod 0660 "$tmp" || true
        chown ${lib.escapeShellArg adminName}:harbordesk-alert "$tmp" 2>/dev/null || true
        mv -f "$tmp" "$qdir/$(date -u +%Y%m%dT%H%M%SZ)-snapraid-$$.json"
      else
        rm -f "$tmp"
      fi
    }

    check_mounts() {
      local d
      for d in ${lib.concatMapStringsSep " " lib.escapeShellArg allMountDirs}; do
        if ! mountpoint -q -- "$d"; then
          local msg="SnapRAID 所需挂载点未就绪：$d"
          echo "ERROR: $msg" >&2
          write_status "$1" false 1 "$msg"
          emit_alert "critical" "SnapRAID 挂载点未挂载" "$msg" "snapraid:mount" false
          return 1
        fi
      done
      return 0
    }
  '';

  snapraidSyncScript = pkgs.writeShellApplication {
    name = "harbordesk-snapraid-sync";
    runtimeInputs = with pkgs; [ coreutils jq snapraid util-linux ];
    text = ''
      set -euo pipefail
      ${emitSnapraidAlert}
      check_mounts "sync" || exit 1

      exec 9>${lib.escapeShellArg lockFile}
      if ! flock -n 9; then
        echo "Another SnapRAID job is already running; skipping sync." >&2
        exit 0
      fi

      diff_rc=0
      snapraid diff || diff_rc=$?
      # Exit code 0 = no changes, 2 = pending changes (expected before sync).
      # Exit code 1 can occur on first run before the content file exists.
      if [ "$diff_rc" -ne 0 ] && [ "$diff_rc" -ne 2 ]; then
        if [ -e ${lib.escapeShellArg (builtins.head cfg.contentFiles)} ]; then
          msg="snapraid diff 执行异常（退出码 $diff_rc），请检查 journalctl -u harbordesk-snapraid-sync.service。"
          write_status "sync" false "$diff_rc" "$msg"
          emit_alert "critical" "SnapRAID 校验差异检查失败" "$msg" "snapraid:sync" false
          exit "$diff_rc"
        fi
        echo "Content file not yet created; proceeding with initial snapraid sync." >&2
      fi

      sync_rc=0
      snapraid sync || sync_rc=$?
      if [ "$sync_rc" -ne 0 ]; then
        msg="snapraid sync 失败（退出码 $sync_rc），请检查 journalctl -u harbordesk-snapraid-sync.service 与校验盘状态。"
        write_status "sync" false "$sync_rc" "$msg"
        emit_alert "critical" "SnapRAID 校验同步失败" "$msg" "snapraid:sync" false
        exit "$sync_rc"
      fi

      write_status "sync" true 0 "SnapRAID 校验同步已完成（diff=$diff_rc）"
      emit_alert "info" "SnapRAID 校验同步已恢复" "snapraid sync 执行成功。" "snapraid:sync" true
    '';
  };

  snapraidScrubScript = pkgs.writeShellApplication {
    name = "harbordesk-snapraid-scrub";
    runtimeInputs = with pkgs; [ coreutils jq snapraid util-linux ];
    text = ''
      set -euo pipefail
      ${emitSnapraidAlert}
      check_mounts "scrub" || exit 1

      exec 9>${lib.escapeShellArg lockFile}
      if ! flock -n 9; then
        echo "Another SnapRAID job is already running; skipping scrub." >&2
        exit 0
      fi

      scrub_rc=0
      snapraid scrub -p ${toString cfg.scrubPercent} -o ${toString cfg.scrubOlderThanDays} || scrub_rc=$?
      if [ "$scrub_rc" -ne 0 ]; then
        msg="snapraid scrub 检测到错误或中断（退出码 $scrub_rc），请查看 journalctl -u harbordesk-snapraid-scrub.service。"
        write_status "scrub" false "$scrub_rc" "$msg"
        emit_alert "critical" "SnapRAID 静默坏块检查异常" "$msg" "snapraid:scrub" false
        exit "$scrub_rc"
      fi

      write_status "scrub" true 0 "SnapRAID 静默坏块检查通过"
      emit_alert "info" "SnapRAID 静默坏块检查已恢复" "snapraid scrub 执行成功。" "snapraid:scrub" true
    '';
  };
in
lib.mkIf cfg.enable {
  assertions = [
    {
      assertion = cfg.parityFiles != [ ];
      message = "homestead.snapraid.parityFiles must list at least one parity file path when snapraid.enable = true.";
    }
    {
      assertion = cfg.dataDisks != { };
      message = "homestead.snapraid.dataDisks must map at least one disk name (e.g. d1) to a mount directory.";
    }
    {
      assertion = builtins.length cfg.contentFiles >= 2;
      message = "homestead.snapraid.contentFiles should contain at least 2 paths on separate disks for redundancy.";
    }
    {
      assertion = builtins.length contentDirs >= 2;
      message = "homestead.snapraid.contentFiles must be placed in at least 2 distinct directories (ideally on separate physical disks).";
    }
  ];

  environment.systemPackages = [ pkgs.snapraid ];

  systemd.tmpfiles.rules = [
    "d /var/lib/harbordesk-status 0755 root root -"
  ];

  services.snapraid = {
    enable = true;
    parityFiles = cfg.parityFiles;
    contentFiles = cfg.contentFiles;
    dataDisks = cfg.dataDisks;
    exclude = cfg.exclude;
  };

  # Disable nixpkgs' default snapraid timers in favor of alert-queue-aware units below.
  systemd.timers.snapraid-sync.enable = lib.mkForce false;
  systemd.timers.snapraid-scrub.enable = lib.mkForce false;

  systemd.services.harbordesk-snapraid-sync = {
    description = "SnapRAID parity sync with HarborDesk alert reporting";
    after = [ "homelab-storage-ready.service" ];
    serviceConfig = {
      Type = "oneshot";
      ExecStart = "${snapraidSyncScript}/bin/harbordesk-snapraid-sync";
      Nice = 19;
      IOSchedulingClass = "idle";
    };
  };

  systemd.timers.harbordesk-snapraid-sync = {
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = cfg.syncSchedule;
      Persistent = true;
      RandomizedDelaySec = "15m";
    };
  };

  systemd.services.harbordesk-snapraid-scrub = lib.mkIf cfg.scrubEnable {
    description = "SnapRAID scrub with HarborDesk alert reporting";
    after = [ "homelab-storage-ready.service" ];
    serviceConfig = {
      Type = "oneshot";
      ExecStart = "${snapraidScrubScript}/bin/harbordesk-snapraid-scrub";
      Nice = 19;
      IOSchedulingClass = "idle";
    };
  };

  systemd.timers.harbordesk-snapraid-scrub = lib.mkIf cfg.scrubEnable {
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = cfg.scrubSchedule;
      Persistent = true;
      RandomizedDelaySec = "30m";
    };
  };
}
