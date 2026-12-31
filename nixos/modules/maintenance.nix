{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.maintenance;
  alertEnqueue = homestead.harbordesk.alertEnqueueScript;

  # Always enqueue a SMART alert JSON for HarborDesk into /var/lib/harbordesk-alerts,
  # and optionally deliver via sendmail if cfg.smartd.email is configured.
  smartdNotify = pkgs.writeShellScript "harbordesk-smartd-notify" ''
    set -eu
    email_to=${lib.escapeShellArg cfg.smartd.email}

    failtype="''${SMARTD_FAILTYPE:-Health}"
    device="''${SMARTD_DEVICESTRING:-''${SMARTD_DEVICE:-unknown}}"
    message="''${SMARTD_MESSAGE:-SMART alert triggered}"
    full_msg="''${SMARTD_FULLMESSAGE:-$message}"
    safe_dev="$(printf '%s' "$device" | ${pkgs.gnused}/bin/sed 's/[^A-Za-z0-9._-]/-/g')"
    safe_fail="$(printf '%s' "$failtype" | ${pkgs.gnused}/bin/sed 's/[^A-Za-z0-9._-]/-/g')"
    dedup_key="smart:$safe_dev:$safe_fail"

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

    ${alertEnqueue} "smart" "smart" "$severity" "$title" "$full_msg" "$dedup_key" "false" "1" || true

    if [ -n "$email_to" ]; then
      sendmail_bin="$(command -v sendmail 2>/dev/null || true)"
      if [ -z "$sendmail_bin" ]; then
        for candidate in /run/wrappers/bin/sendmail /run/current-system/sw/bin/sendmail /usr/sbin/sendmail; do
          if [ -x "$candidate" ]; then
            sendmail_bin="$candidate"
            break
          fi
        done
      fi
      if [ -n "$sendmail_bin" ]; then
        {
          printf 'To: %s\n' "$email_to"
          printf 'Subject: %s\n' "$title"
          printf 'Content-Type: text/plain; charset=UTF-8\n\n'
          printf '%s\n' "$full_msg"
        } | "$sendmail_bin" -t || echo "WARNING: sendmail failed while delivering SMART alert to $email_to" >&2
      else
        echo "WARNING: sendmail not found; SMART alert queued for HarborDesk (if mounted), but email to $email_to was not sent." >&2
      fi
    fi
  '';

  smartdBaseOpts = "-a -o on -S on -n standby,q -s (S/../.././02|L/../../6/03) -W 4,${toString cfg.smartd.tempInfo},${toString cfg.smartd.tempCrit}";
  smartdMonitoredOpts = "${smartdBaseOpts} -m <nomailer> -M exec ${smartdNotify}";

  harbordeskUnitAlert = pkgs.writeShellScript "harbordesk-unit-alert" ''
    set -eu
    unit="''${1:-unknown}"

    safe_unit="$(printf '%s' "$unit" | ${pkgs.gnused}/bin/sed 's/[^A-Za-z0-9._-]/-/g')"
    title="系统服务异常：$unit"
    dedup_key="systemd:$unit"

    raw_logs="$(${pkgs.systemd}/bin/journalctl -u "$unit" -n 10 --no-pager 2>/dev/null | ${pkgs.coreutils}/bin/tail -n 10 || true)"
    if [ -z "$raw_logs" ]; then
      body="No recent journal entries available for $unit."
    else
      body="$(printf '%s' "$raw_logs" | ${pkgs.coreutils}/bin/head -c 3500 | ${pkgs.glibc.bin}/bin/iconv -f UTF-8 -t UTF-8 -c 2>/dev/null || printf '%s' "$raw_logs" | ${pkgs.coreutils}/bin/head -c 3500)"
      raw_len="$(printf '%s' "$raw_logs" | ${pkgs.coreutils}/bin/wc -c)"
      if [ "$raw_len" -gt 3500 ]; then
        body="$body
...(truncated)"
      fi
    fi

    if ! ${alertEnqueue} "unit-$safe_unit" "systemd" "critical" "$title" "$body" "$dedup_key" "false" "1"; then
      ${alertEnqueue} "unit-$safe_unit" "systemd" "critical" "$title" "Service $unit failed. Check: journalctl -u $unit -n 20 --no-pager" "$dedup_key" "false" "1" || true
    fi
  '';

  # Guard OnFailure attachment using homestead options directly to avoid module
  # evaluation recursion and prevent creating stub units for disabled services.
  watchedUnitConditions = {
    "docker.service" = homestead.storage.enable;
    "samba-smbd.service" = homestead.storage.enable && homestead.samba.enable;
    "smartd.service" = cfg.smartd.enable;
    "homelab-storage-ready.service" = homestead.storage.enable;
    "homelab-data-ssd-ready.service" = homestead.storage.enable && homestead.ssdData.enable;
    "homelab-docker-host-fw.service" = homestead.storage.enable && config.networking.firewall.enable;
    "homelab-docker-published-fw.service" = homestead.storage.enable && config.networking.firewall.enable;
    "homelab-smb-recycle-cleanup.service" = homestead.storage.enable && homestead.samba.enable && homestead.samba.recycle.enable;
    "nix-gc.service" = cfg.gc.enable;
    "nix-optimise.service" = cfg.optimise.enable;
    "fstrim.service" = cfg.fstrim.enable;
    "harbordesk-storage-mount.service" = homestead.storage.enable && homestead.harbordesk.enable;
    "harbordesk-syshelper.service" = homestead.storage.enable && homestead.harbordesk.enable;
    "harbordesk.service" = homestead.storage.enable && homestead.harbordesk.enable;
    "harbordesk-snapraid-sync.service" = homestead.snapraid.enable;
    "harbordesk-snapraid-scrub.service" = homestead.snapraid.enable && homestead.snapraid.scrubEnable;
    "nut-monitor.service" = homestead.ups.enable;
    "nut-server.service" = homestead.ups.enable && homestead.ups.mode == "standalone";
  };
  activeWatchedUnits =
    if cfg.unitAlerts.enable then
      lib.filter (u: (watchedUnitConditions.${u} or true)) cfg.unitAlerts.units
    else
      [ ];
in
{
  assertions = [
    {
      assertion = lib.all (lib.hasSuffix ".service") cfg.unitAlerts.units;
      message = "All entries in homestead.maintenance.unitAlerts.units must end with \".service\".";
    }
  ];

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
      wall.enable = false;
      # Mail delivery is performed inside smartdNotify so setting email never
      # disables HarborDesk alert-queue ingestion.
      mail.enable = false;
    };
  };

  # Virtual disks typically do not expose SMART (causing `Type=notify` smartd to fail
  # with exit status 17 / Result=protocol). Skip autodetect-only smartd inside VMs while
  # keeping it active on bare metal or when explicit passthrough devices are configured.
  systemd.services = lib.mkMerge (
    [
      {
        smartd.unitConfig.ConditionVirtualization =
          lib.mkIf (cfg.smartd.enable && cfg.smartd.devices == [ ]) "!vm";
      }
      (lib.mkIf cfg.unitAlerts.enable {
        "harbordesk-unit-alert@" = {
          description = "Enqueue HarborDesk alert for failed systemd unit %i";
          serviceConfig = {
            Type = "oneshot";
            ExecStart = "${harbordeskUnitAlert} %i";
            PrivateTmp = true;
            ProtectHome = true;
            NoNewPrivileges = true;
            ProtectKernelModules = true;
            ProtectControlGroups = true;
            SystemCallArchitectures = "native";
          };
        };
      })
    ]
    ++ map (unit: {
      ${lib.removeSuffix ".service" unit}.unitConfig.OnFailure = [
        "harbordesk-unit-alert@%n.service"
      ];
    }) (lib.filter (u: lib.hasSuffix ".service" u) activeWatchedUnits)
  );
}
