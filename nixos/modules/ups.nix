{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.ups;
  storageMount = homestead.storage.mountPoint;
  dataPath =
    if homestead.harbordesk.dataDir != null
    then homestead.harbordesk.dataDir
    else "${storageMount}/system/harbordesk";
  alertQueuePath =
    if homestead.harbordesk.dataDir != null
    then "${builtins.dirOf dataPath}/harbordesk-alerts"
    else "${storageMount}/system/harbordesk-alerts";
  nutMonUser = config.power.ups.upsmon.user or "nutmon";

  monitorHost =
    if cfg.mode == "netclient" then
      (if lib.hasInfix ":" cfg.host && !(lib.hasPrefix "[" cfg.host) then "[${cfg.host}]" else cfg.host)
    else
      "127.0.0.1";

  # Shared dedupKey & resolve contract aligned with internal/server/ups.go.
  upsNotifyScript = pkgs.writeShellApplication {
    name = "harbordesk-ups-notify";
    runtimeInputs = with pkgs; [ coreutils jq util-linux ];
    text = ''
      set -euo pipefail
      umask 0007
      NOTIFY_TYPE="''${NOTIFYTYPE:-UNKNOWN}"
      UPS_NAME="''${UPSNAME:-${cfg.upsName}}"
      MSG="''${1:-UPS 状态变化: ''${NOTIFY_TYPE}}"
      storage_mp=${lib.escapeShellArg storageMount}
      data_dir=${lib.escapeShellArg dataPath}
      queue_dir=${lib.escapeShellArg alertQueuePath}

      severity="warning"
      dedup="ups:power"
      title="UPS 状态变更：''${NOTIFY_TYPE}"
      is_resolve="false"

      case "$NOTIFY_TYPE" in
        ONBATT)
          severity="warning"
          dedup="ups:power"
          title="市电中断：UPS 已切换电池供电"
          ;;
        ONLINE)
          severity="info"
          dedup="ups:power"
          title="市电已恢复正常"
          is_resolve="true"
          ;;
        LOWBATT)
          severity="critical"
          dedup="ups:battery"
          title="UPS 电池电量低"
          ;;
        FSD|SHUTDOWN)
          severity="critical"
          dedup="ups:shutdown"
          title="UPS 电量告急：正在执行自动安全关机"
          ;;
        COMMBAD|NOCOMM)
          severity="warning"
          dedup="ups:comm"
          title="UPS 通信中断"
          ;;
        COMMOK)
          severity="info"
          dedup="ups:comm"
          title="UPS 通信已恢复"
          is_resolve="true"
          ;;
        REPLBATT)
          severity="warning"
          dedup="ups:replace"
          title="UPS 提示需要更换电池"
          ;;
      esac

      can_queue=1
      case "$data_dir" in
        "$storage_mp"|"$storage_mp"/*)
          if ! mountpoint -q -- "$storage_mp"; then
            can_queue=0
          fi
          ;;
      esac
      if [ "$can_queue" -eq 1 ] && [ -d "$queue_dir" ] && [ -w "$queue_dir" ]; then
        tmp="$(mktemp "$queue_dir/.ups-XXXXXX.tmp")"
        now_iso="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        if jq -n \
          --arg event "ups" \
          --arg severity "$severity" \
          --arg title "$title" \
          --arg body "设备：''${UPS_NAME}；''${MSG}" \
          --arg at "$now_iso" \
          --arg dedup "$dedup" \
          --argjson resolve "$is_resolve" \
          '{event:$event, severity:$severity, title:$title, body:$body, at:$at, dedupKey:$dedup, resolve:$resolve}' > "$tmp"; then
          chmod 0660 "$tmp" || true
          mv -f "$tmp" "$queue_dir/$(date -u +%Y%m%dT%H%M%SZ)-ups-$$.json"
        else
          rm -f "$tmp"
        fi
        # When power returns to ONLINE, also resolve any lingering low-battery alert.
        if [ "$NOTIFY_TYPE" = "ONLINE" ]; then
          tmp_bat="$(mktemp "$queue_dir/.ups-bat-XXXXXX.tmp" 2>/dev/null || true)"
          if [ -n "$tmp_bat" ]; then
            if jq -n \
              --arg event "ups" \
              --arg severity "info" \
              --arg title "市电恢复，低电量告警已解除" \
              --arg body "设备：''${UPS_NAME}；''${MSG}" \
              --arg at "$now_iso" \
              --arg dedup "ups:battery" \
              '{event:$event, severity:$severity, title:$title, body:$body, at:$at, dedupKey:$dedup, resolve:true}' > "$tmp_bat"; then
              chmod 0660 "$tmp_bat" || true
              mv -f "$tmp_bat" "$queue_dir/$(date -u +%Y%m%dT%H%M%SZ)-ups-bat-$$.json"
            else
              rm -f "$tmp_bat"
            fi
          fi
        fi
      else
        echo "WARNING: UPS alert queue $queue_dir is unavailable or not writable (can_queue=$can_queue); dropped event=$NOTIFY_TYPE ($title)" >&2
      fi
    '';
  };
in
{
  assertions = lib.optionals cfg.enable [
    {
      assertion = builtins.elem cfg.mode [ "standalone" "netclient" ];
      message = "homestead.ups.mode must be \"standalone\" or \"netclient\".";
    }
    {
      assertion = cfg.username != "" && !(lib.hasInfix " " cfg.username);
      message = "homestead.ups.username must be non-empty without spaces.";
    }
    {
      assertion = cfg.mode != "standalone" || (cfg.driver != "" && cfg.port != "");
      message = "homestead.ups.driver and port must be non-empty when mode = \"standalone\".";
    }
    {
      assertion = cfg.mode != "netclient" || (cfg.host != "" && !(lib.hasInfix " " cfg.host));
      message = "Set homestead.ups.host without spaces when homestead.ups.mode = \"netclient\".";
    }
    {
      assertion = cfg.passwordFile != null && lib.hasPrefix "/" cfg.passwordFile && !(lib.hasInfix " " cfg.passwordFile) && !(lib.hasInfix "\n" cfg.passwordFile);
      message = "Set homestead.ups.passwordFile to a valid absolute runtime secret file path when enabling declarative power.ups.";
    }
  ];

  # Grant NUT upsmon user write access to HarborDesk's alert-queue via the shared group.
  users.users = lib.mkIf cfg.enable {
    ${nutMonUser}.extraGroups = [ "harbordesk-alert" ];
  };

  # Always include nut client utilities (upsc) when enabled so HarborDesk UI can monitor
  # local or remote NUT UPS servers without requiring declarative power.ups first.
  environment.systemPackages = lib.optional (cfg.installClient || cfg.enable) pkgs.nut;

  power.ups = lib.mkIf cfg.enable {
    enable = true;
    mode = cfg.mode;
    ups = lib.mkIf (cfg.mode == "standalone") {
      ${cfg.upsName} = {
        driver = cfg.driver;
        port = cfg.port;
        description = cfg.description;
      };
    };
    users.${cfg.username} = lib.mkIf (cfg.mode == "standalone") {
      passwordFile = cfg.passwordFile;
      upsmon = "primary";
    };
    upsmon = {
      enable = true;
      monitor.${cfg.upsName} = {
        system = "${cfg.upsName}@${monitorHost}";
        powerValue = 1;
        user = cfg.username;
        passwordFile = cfg.passwordFile;
        type = if cfg.mode == "netclient" then "secondary" else "primary";
      };
      settings = {
        NOTIFYCMD = "${upsNotifyScript}/bin/harbordesk-ups-notify";
        NOTIFYFLAG = [
          [ "ONLINE" "SYSLOG+EXEC" ]
          [ "ONBATT" "SYSLOG+EXEC" ]
          [ "LOWBATT" "SYSLOG+EXEC" ]
          [ "FSD" "SYSLOG+EXEC" ]
          [ "COMMOK" "SYSLOG+EXEC" ]
          [ "COMMBAD" "SYSLOG+EXEC" ]
          [ "SHUTDOWN" "SYSLOG+EXEC" ]
          [ "REPLBATT" "SYSLOG+EXEC" ]
          [ "NOCOMM" "SYSLOG+EXEC" ]
        ];
        SHUTDOWNCMD = "${pkgs.systemd}/bin/systemctl poweroff";
      };
    };
  };
}
