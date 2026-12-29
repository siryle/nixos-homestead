{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.ups;
  storageMount = homestead.storage.mountPoint;
  dataPath =
    if homestead.harbordesk.dataDir != null
    then homestead.harbordesk.dataDir
    else "${storageMount}/system/harbordesk";
  alertQueuePath = "${dataPath}/runtime/alert-queue";
  adminName = homestead.admin.name;

  upsNotifyScript = pkgs.writeShellApplication {
    name = "harbordesk-ups-notify";
    runtimeInputs = with pkgs; [ coreutils jq util-linux ];
    text = ''
      set -euo pipefail
      NOTIFY_TYPE="''${NOTIFYTYPE:-UNKNOWN}"
      UPS_NAME="''${UPSNAME:-${cfg.upsName}}"
      MSG="''${1:-UPS 状态变化: ''${NOTIFY_TYPE}}"

      severity="warning"
      case "$NOTIFY_TYPE" in
        ONLINE|COMMOK|REPLBATT_OK) severity="info" ;;
        LOWBATT|FSD|SHUTDOWN|COMMBAD|NOCOMM) severity="critical" ;;
      esac

      if mountpoint -q ${lib.escapeShellArg storageMount}; then
        install -d -m 0770 -o ${lib.escapeShellArg adminName} -g ${lib.escapeShellArg adminName} -- ${lib.escapeShellArg alertQueuePath} 2>/dev/null || true
        tmp="$(mktemp "${alertQueuePath}/.ups-XXXXXX.tmp")"
        now_iso="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        jq -n \
          --arg event "ups" \
          --arg severity "$severity" \
          --arg title "UPS 状态变更：''${NOTIFY_TYPE}" \
          --arg body "设备：''${UPS_NAME}；''${MSG}" \
          --arg at "$now_iso" \
          --arg dedup "ups:''${UPS_NAME}:''${NOTIFY_TYPE}" \
          '{event:$event, severity:$severity, title:$title, body:$body, at:$at, dedupKey:$dedup}' > "$tmp"
        chmod 0660 "$tmp" 2>/dev/null || true
        chown ${lib.escapeShellArg adminName}:${lib.escapeShellArg adminName} "$tmp" 2>/dev/null || true
        mv -f "$tmp" "${alertQueuePath}/$(date -u +%Y%m%dT%H%M%SZ)-ups-$$.json"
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
      assertion = cfg.mode != "netclient" || (cfg.host != "" && cfg.username != "");
      message = "Set homestead.ups.host and homestead.ups.username when homestead.ups.mode = \"netclient\".";
    }
    {
      assertion = cfg.passwordFile != null && cfg.passwordFile != "";
      message = "Set homestead.ups.passwordFile to a runtime secret file path when enabling declarative power.ups.";
    }
  ];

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
        system =
          if cfg.mode == "netclient"
          then "${cfg.upsName}@${cfg.host}"
          else "${cfg.upsName}@127.0.0.1";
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
