{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.snapraid;
  storageMount = homestead.storage.mountPoint;
  dataPath =
    if homestead.harbordesk.dataDir != null
    then homestead.harbordesk.dataDir
    else "${storageMount}/system/harbordesk";
  alertQueuePath = "/var/lib/harbordesk-alerts";
  adminName = homestead.admin.name;
  statusFile = "/var/lib/harbordesk-status/snapraid.json";
  mountFailMarker = "/var/lib/harbordesk-status/snapraid-mount.failed";
  lockFile = "/run/harbordesk-snapraid.lock";
  dataMountDirs = lib.attrValues cfg.dataDisks;
  parityDirs = lib.unique (map builtins.dirOf cfg.parityFiles);
  contentDirs = lib.unique (map builtins.dirOf cfg.contentFiles);
  allCheckDirs = lib.unique (dataMountDirs ++ parityDirs ++ contentDirs);

  stripTrailingSlash = p:
    let stripped = lib.removeSuffix "/" p;
    in if stripped == "" then "/" else stripped;
  normalizedDataPath = stripTrailingSlash dataPath;
  dataDirExcludes = lib.concatMap (diskDirRaw:
    let
      diskDir = stripTrailingSlash diskDirRaw;
      prefix = if diskDir == "/" then "/" else "${diskDir}/";
    in
    if lib.hasPrefix prefix normalizedDataPath then
      [ "/${lib.removePrefix prefix normalizedDataPath}/" ]
    else
      [ ]
  ) dataMountDirs;
  effectiveExclude = lib.unique (cfg.exclude ++ dataDirExcludes);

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
        local suffix
        suffix="''${tmp##*/}"
        suffix="''${suffix#.snapraid-}"
        suffix="''${suffix%.tmp}"
        mv -f "$tmp" "$qdir/$(date -u +%Y%m%dT%H%M%SZ)-snapraid-$$-$suffix.json"
      else
        rm -f "$tmp"
      fi
    }

    check_mounts() {
      local d target
      for d in ${lib.concatMapStringsSep " " lib.escapeShellArg allCheckDirs}; do
        if [ ! -d "$d" ]; then
          local msg="SnapRAID 所需目录不存在：$d"
          echo "ERROR: $msg" >&2
          install -d -m 0755 -- "$(dirname ${lib.escapeShellArg mountFailMarker})" 2>/dev/null || true
          touch ${lib.escapeShellArg mountFailMarker} 2>/dev/null || true
          write_status "$1" false 1 "$msg"
          emit_alert "critical" "SnapRAID 挂载点未就绪" "$msg" "snapraid:mount" false
          return 1
        fi
        target="$(findmnt -no TARGET -T "$d" 2>/dev/null || true)"
        if [ -z "$target" ] || [ "$target" = "/" ]; then
          local msg="SnapRAID 目录 $d 未挂载独立文件系统（拒绝写入根分区）"
          echo "ERROR: $msg" >&2
          install -d -m 0755 -- "$(dirname ${lib.escapeShellArg mountFailMarker})" 2>/dev/null || true
          touch ${lib.escapeShellArg mountFailMarker} 2>/dev/null || true
          write_status "$1" false 1 "$msg"
          emit_alert "critical" "SnapRAID 挂载点未挂载" "$msg" "snapraid:mount" false
          return 1
        fi
      done
      if [ -e ${lib.escapeShellArg mountFailMarker} ]; then
        emit_alert "info" "SnapRAID 挂载点已恢复" "所需挂载点已全部就绪。" "snapraid:mount" true
        rm -f -- ${lib.escapeShellArg mountFailMarker}
      fi
      return 0
    }
  '';

  snapraidSyncScript = pkgs.writeShellApplication {
    name = "harbordesk-snapraid-sync";
    runtimeInputs = with pkgs; [ coreutils gnused jq snapraid util-linux ];
    text = ''
      set -euo pipefail
      ${emitSnapraidAlert}
      exec 9>${lib.escapeShellArg lockFile}
      if ! flock -n 9; then
        echo "Another SnapRAID job is already running; skipping sync." >&2
        exit 0
      fi
      check_mounts "sync" || exit 1

      diff_rc=0
      diff_out="$(mktemp)"
      trap 'rm -f "$diff_out"' EXIT
      snapraid diff >"$diff_out" 2>&1 || diff_rc=$?
      cat "$diff_out"
      # Exit code 0 = no changes, 2 = pending changes (expected before sync).
      # Only treat exit code 1 as initial run when zero content files exist yet.
      if [ "$diff_rc" -ne 0 ] && [ "$diff_rc" -ne 2 ]; then
        any_content=0
        for cf in ${lib.concatMapStringsSep " " lib.escapeShellArg cfg.contentFiles}; do
          if [ -e "$cf" ]; then
            any_content=1
            break
          fi
        done
        if [ "$diff_rc" -eq 1 ] && [ "$any_content" -eq 0 ]; then
          echo "No SnapRAID content files exist yet; proceeding with initial snapraid sync." >&2
        else
          msg="snapraid diff 执行异常（退出码 $diff_rc），请检查 journalctl -u harbordesk-snapraid-sync.service。"
          write_status "sync" false "$diff_rc" "$msg"
          emit_alert "critical" "SnapRAID 校验差异检查失败" "$msg" "snapraid:sync" false
          exit "$diff_rc"
        fi
      fi

      del_threshold=${toString cfg.deleteThreshold}
      if [ "$del_threshold" -gt 0 ] && [ "$diff_rc" -eq 2 ]; then
        del_count="$(sed -nE 's/^[[:space:]]*([0-9]+)[[:space:]]+removed.*/\1/p' "$diff_out" | tail -n1 || true)"
        del_count="''${del_count:-0}"
        if [ "$del_count" -gt "$del_threshold" ]; then
          msg="检测到 $del_count 个待删除文件（超过阈值 $del_threshold），已中止自动 snapraid sync 防止误删扩散。"
          echo "ERROR: $msg" >&2
          write_status "sync" false 2 "$msg"
          emit_alert "critical" "SnapRAID 自动同步已拦截（删除过多）" "$msg" "snapraid:sync" false
          exit 2
        fi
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
      exec 9>${lib.escapeShellArg lockFile}
      if ! flock -n 9; then
        echo "Another SnapRAID job is already running; skipping scrub." >&2
        exit 0
      fi
      check_mounts "scrub" || exit 1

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
      assertion = lib.all (p: builtins.dirOf p != "/") cfg.parityFiles;
      message = "homestead.snapraid.parityFiles entries must reside on dedicated mounted parity disk(s), not '/'.";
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
    exclude = effectiveExclude;
  };

  # Disable nixpkgs' default snapraid timers in favor of alert-queue-aware units below.
  systemd.timers.snapraid-sync.enable = lib.mkForce false;
  systemd.timers.snapraid-scrub.enable = lib.mkForce false;

  systemd.services.harbordesk-snapraid-sync = {
    description = "SnapRAID parity sync with HarborDesk alert reporting";
    after = [ "local-fs.target" "homelab-storage-ready.service" ]
      ++ lib.optional homestead.harbordesk.enable "harbordesk-storage-mount.service";
    serviceConfig = {
      Type = "oneshot";
      ExecStart = "${snapraidSyncScript}/bin/harbordesk-snapraid-sync";
      Nice = 19;
      IOSchedulingClass = "idle";
      PrivateTmp = true;
      ProtectHome = true;
      NoNewPrivileges = true;
      ProtectHostname = true;
      ProtectClock = true;
      ProtectKernelTunables = true;
      ProtectKernelModules = true;
      ProtectKernelLogs = true;
      ProtectControlGroups = true;
      LockPersonality = true;
      RestrictRealtime = true;
      RestrictSUIDSGID = true;
      SystemCallArchitectures = "native";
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
    after = [ "local-fs.target" "homelab-storage-ready.service" ]
      ++ lib.optional homestead.harbordesk.enable "harbordesk-storage-mount.service";
    serviceConfig = {
      Type = "oneshot";
      ExecStart = "${snapraidScrubScript}/bin/harbordesk-snapraid-scrub";
      Nice = 19;
      IOSchedulingClass = "idle";
      PrivateTmp = true;
      ProtectHome = true;
      NoNewPrivileges = true;
      ProtectHostname = true;
      ProtectClock = true;
      ProtectKernelTunables = true;
      ProtectKernelModules = true;
      ProtectKernelLogs = true;
      ProtectControlGroups = true;
      LockPersonality = true;
      RestrictRealtime = true;
      RestrictSUIDSGID = true;
      SystemCallArchitectures = "native";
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
