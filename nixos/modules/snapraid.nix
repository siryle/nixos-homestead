{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.snapraid;
  storageMount = homestead.storage.mountPoint;
  dataPath =
    if homestead.harbordesk.dataDir != null
    then homestead.harbordesk.dataDir
    else "${storageMount}/system/harbordesk";
  alertQueuePath = "${dataPath}/runtime/alert-queue";
  adminName = homestead.admin.name;

  snapraidSyncScript = pkgs.writeShellApplication {
    name = "harbordesk-snapraid-sync";
    runtimeInputs = with pkgs; [ coreutils jq snapraid util-linux ];
    text = ''
      set -euo pipefail
      if ! mountpoint -q ${lib.escapeShellArg storageMount}; then
        echo "Storage mount ${storageMount} is not mounted; skipping snapraid sync." >&2
        exit 0
      fi
      if ! snapraid diff; then
        rc=$?
        # Exit code 2 means pending changes exist, which is expected before sync.
        if [ "$rc" -ne 2 ]; then
          exit "$rc"
        fi
      fi
      if ! snapraid sync; then
        if [ -d ${lib.escapeShellArg alertQueuePath} ]; then
          tmp="$(mktemp ${lib.escapeShellArg "${alertQueuePath}/.snapraid-XXXXXX.tmp"})"
          jq -n \
            --arg event "smart" \
            --arg severity "critical" \
            --arg title "SnapRAID 校验同步失败" \
            --arg body "请检查 journalctl -u harbordesk-snapraid-sync.service 与校验盘挂载状态。" \
            --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
            --arg dedup "snapraid:sync" \
            '{event:$event, severity:$severity, title:$title, body:$body, at:$at, dedupKey:$dedup}' > "$tmp"
          chmod 0660 "$tmp" || true
          chown ${lib.escapeShellArg adminName}:harbordesk-alert "$tmp" 2>/dev/null || true
          mv -f "$tmp" ${lib.escapeShellArg alertQueuePath}"/$(date -u +%Y%m%dT%H%M%SZ)-snapraid-sync-$$.json"
        fi
        exit 1
      fi
    '';
  };

  snapraidScrubScript = pkgs.writeShellApplication {
    name = "harbordesk-snapraid-scrub";
    runtimeInputs = with pkgs; [ coreutils jq snapraid util-linux ];
    text = ''
      set -euo pipefail
      if ! mountpoint -q ${lib.escapeShellArg storageMount}; then
        exit 0
      fi
      if ! snapraid scrub -p ${toString cfg.scrubPercent} -o ${toString cfg.scrubOlderThanDays}; then
        if [ -d ${lib.escapeShellArg alertQueuePath} ]; then
          tmp="$(mktemp ${lib.escapeShellArg "${alertQueuePath}/.snapraid-XXXXXX.tmp"})"
          jq -n \
            --arg event "smart" \
            --arg severity "critical" \
            --arg title "SnapRAID 静默坏块检查异常" \
            --arg body "snapraid scrub 检测到错误或中断，请查看 journalctl -u harbordesk-snapraid-scrub.service。" \
            --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
            --arg dedup "snapraid:scrub" \
            '{event:$event, severity:$severity, title:$title, body:$body, at:$at, dedupKey:$dedup}' > "$tmp"
          chmod 0660 "$tmp" || true
          chown ${lib.escapeShellArg adminName}:harbordesk-alert "$tmp" 2>/dev/null || true
          mv -f "$tmp" ${lib.escapeShellArg alertQueuePath}"/$(date -u +%Y%m%dT%H%M%SZ)-snapraid-scrub-$$.json"
        fi
        exit 1
      fi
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
  ];

  environment.systemPackages = [ pkgs.snapraid ];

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
