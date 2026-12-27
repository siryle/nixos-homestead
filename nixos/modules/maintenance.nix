{ config, lib, pkgs, ... }:

let
  cfg = config.homestead.maintenance;
  storageMount = config.homestead.storage.mountPoint;
  adminName = config.homestead.admin.name;

  # Enqueue a SMART alert JSON for HarborDesk only when the data disk is mounted.
  # Never writes into an unmounted root filesystem path.
  smartdNotify = pkgs.writeShellScript "harbordesk-smartd-notify" ''
    set -eu
    storage_mp=${lib.escapeShellArg storageMount}
    admin_user=${lib.escapeShellArg adminName}
    queue_dir="$storage_mp/appdata/harbordesk/runtime/alert-queue"

    if ! ${pkgs.util-linux}/bin/mountpoint -q -- "$storage_mp"; then
      exit 0
    fi
    if [ ! -d "$storage_mp/appdata/harbordesk" ]; then
      exit 0
    fi
    if [ ! -d "$queue_dir" ]; then
      ${pkgs.coreutils}/bin/install -d -m 0770 -o "$admin_user" -g "$admin_user" -- "$queue_dir" 2>/dev/null || exit 0
    fi

    failtype="''${SMARTD_FAILTYPE:-Health}"
    device="''${SMARTD_DEVICESTRING:-''${SMARTD_DEVICE:-unknown}}"
    message="''${SMARTD_MESSAGE:-SMART alert triggered}"
    full_msg="''${SMARTD_FULLMESSAGE:-$message}"
    at="$(${pkgs.coreutils}/bin/date -u +%Y-%m-%dT%H:%M:%SZ)"

    severity="warning"
    case "$failtype" in
      *Health*|*Fail*|*Unreadable*|*OfflineUncorrectable*|*Error*|*Critical*)
        severity="critical"
        ;;
      *Temp*)
        severity="warning"
        ;;
      *Test*|*EmailTest*)
        severity="info"
        ;;
    esac

    title="SMART alert ($failtype): $device"
    id="smart-$(${pkgs.coreutils}/bin/date -u +%Y%m%dT%H%M%SZ)-$$"
    tmp="$queue_dir/.$id.json.tmp"
    dest="$queue_dir/$id.json"

    ${pkgs.jq}/bin/jq -n \
      --arg event "smart" \
      --arg severity "$severity" \
      --arg title "$title" \
      --arg body "$full_msg" \
      --arg at "$at" \
      '{event: $event, severity: $severity, title: $title, body: $body, at: $at}' > "$tmp"
    ${pkgs.coreutils}/bin/chmod 0640 "$tmp"
    ${pkgs.coreutils}/bin/chown "$admin_user:$admin_user" "$tmp" 2>/dev/null || true
    ${pkgs.coreutils}/bin/mv "$tmp" "$dest"
  '';

  smartdBaseOpts = "-a -o on -S on -n standby,q -s (S/../.././02|L/../../6/03) -W 4,${toString cfg.smartd.tempInfo},${toString cfg.smartd.tempCrit}";
  smartdMonitoredOpts =
    smartdBaseOpts
    + lib.optionalString (cfg.smartd.email == "") " -m <nomailer> -M exec ${smartdNotify}";
in
{
  nix.gc = {
    automatic = cfg.gc.enable;
    dates = cfg.gc.dates;
    options = "--delete-older-than ${cfg.gc.olderThan}";
  };

  nix.optimise = {
    automatic = cfg.optimise.enable;
    dates = [ cfg.optimise.dates ];
  };

  services.journald.settings.Journal = lib.mkIf cfg.journald.enable {
    SystemMaxUse = cfg.journald.maxUse;
    MaxFileSec = cfg.journald.maxFileSec;
  };

  services.fstrim = {
    enable = cfg.fstrim.enable;
    interval = cfg.fstrim.interval;
  };

  services.smartd = {
    enable = cfg.smartd.enable;
    autodetect = cfg.smartd.autodetect;
    devices = cfg.smartd.devices;
    defaults = {
      monitored = smartdMonitoredOpts;
      autodetected = smartdMonitoredOpts;
    };
    notifications = {
      wall.enable = lib.mkIf (cfg.smartd.email == "") false;
      mail = lib.mkIf (cfg.smartd.email != "") {
        enable = true;
        recipient = cfg.smartd.email;
      };
    };
  };

  # Virtual disks typically do not expose SMART (causing `Type=notify` smartd to fail
  # with exit status 17 / Result=protocol). Skip autodetect-only smartd inside VMs while
  # keeping it active on bare metal or when explicit passthrough devices are configured.
  systemd.services.smartd.unitConfig.ConditionVirtualization =
    lib.mkIf (cfg.smartd.enable && cfg.smartd.devices == [ ]) "!vm";
}
