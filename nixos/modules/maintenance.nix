{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.maintenance;
  adminName = homestead.admin.name;
  alertQueuePath = "/var/lib/harbordesk-alerts";

  # Always enqueue a SMART alert JSON for HarborDesk into /var/lib/harbordesk-alerts,
  # and optionally deliver via sendmail if cfg.smartd.email is configured.
  smartdNotify = pkgs.writeShellScript "harbordesk-smartd-notify" ''
    set -eu
    admin_user=${lib.escapeShellArg adminName}
    email_to=${lib.escapeShellArg cfg.smartd.email}
    queue_dir=${lib.escapeShellArg alertQueuePath}

    failtype="''${SMARTD_FAILTYPE:-Health}"
    device="''${SMARTD_DEVICESTRING:-''${SMARTD_DEVICE:-unknown}}"
    message="''${SMARTD_MESSAGE:-SMART alert triggered}"
    full_msg="''${SMARTD_FULLMESSAGE:-$message}"
    at="$(${pkgs.coreutils}/bin/date -u +%Y-%m-%dT%H:%M:%SZ)"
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

    can_queue=1
    if [ ! -d "$queue_dir" ]; then
      ${pkgs.coreutils}/bin/install -d -m 2770 -o "$admin_user" -g harbordesk-alert -- "$queue_dir" 2>/dev/null || can_queue=0
    fi
    if [ "$can_queue" -eq 1 ]; then
      tmp="$(${pkgs.coreutils}/bin/mktemp "$queue_dir/smart-XXXXXX.json.tmp" 2>/dev/null || true)"
      if [ -n "$tmp" ]; then
        suffix="''${tmp##*/}"
        suffix="''${suffix#smart-}"
        suffix="''${suffix%.json.tmp}"
        dest="$queue_dir/smart-$(${pkgs.coreutils}/bin/date -u +%Y%m%dT%H%M%SZ)-$$-$suffix.json"
        if ${pkgs.jq}/bin/jq -n \
          --arg event "smart" \
          --arg severity "$severity" \
          --arg title "$title" \
          --arg body "$full_msg" \
          --arg at "$at" \
          --arg dedupKey "$dedup_key" \
          '{event: $event, severity: $severity, title: $title, body: $body, at: $at, dedupKey: $dedupKey}' > "$tmp"; then
          ${pkgs.coreutils}/bin/chmod 0660 "$tmp" || true
          ${pkgs.coreutils}/bin/chown "$admin_user:harbordesk-alert" "$tmp" 2>/dev/null || true
          ${pkgs.coreutils}/bin/mv "$tmp" "$dest" || ${pkgs.coreutils}/bin/rm -f "$tmp"
        else
          ${pkgs.coreutils}/bin/rm -f "$tmp"
        fi
      fi
    fi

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
    admin_user=${lib.escapeShellArg adminName}
    queue_dir=${lib.escapeShellArg alertQueuePath}

    if [ ! -d "$queue_dir" ]; then
      ${pkgs.coreutils}/bin/install -d -m 2770 -o "$admin_user" -g harbordesk-alert -- "$queue_dir" 2>/dev/null || exit 0
    fi

    at="$(${pkgs.coreutils}/bin/date -u +%Y-%m-%dT%H:%M:%SZ)"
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

    tmp="$(${pkgs.coreutils}/bin/mktemp "$queue_dir/unit-XXXXXX.json.tmp" 2>/dev/null || true)"
    if [ -z "$tmp" ]; then
      exit 0
    fi
    suffix="''${tmp##*/}"
    suffix="''${suffix#unit-}"
    suffix="''${suffix%.json.tmp}"
    dest="$queue_dir/unit-$(${pkgs.coreutils}/bin/date -u +%Y%m%dT%H%M%SZ)-$safe_unit-$$-$suffix.json"

    if ! ${pkgs.jq}/bin/jq -n \
      --arg event "systemd" \
      --arg severity "critical" \
      --arg title "$title" \
      --arg body "$body" \
      --arg at "$at" \
      --arg dedupKey "$dedup_key" \
      '{event: $event, severity: $severity, title: $title, body: $body, at: $at, dedupKey: $dedupKey}' > "$tmp" 2>/dev/null; then
      # Fallback if journal output contains invalid UTF-8 bytes.
      if ! ${pkgs.jq}/bin/jq -n \
        --arg event "systemd" \
        --arg severity "critical" \
        --arg title "$title" \
        --arg body "Service $unit failed. Check: journalctl -u $unit -n 20 --no-pager" \
        --arg at "$at" \
        --arg dedupKey "$dedup_key" \
        '{event: $event, severity: $severity, title: $title, body: $body, at: $at, dedupKey: $dedupKey}' > "$tmp" 2>/dev/null; then
        ${pkgs.coreutils}/bin/rm -f "$tmp"
        exit 0
      fi
    fi
    ${pkgs.coreutils}/bin/chmod 0660 "$tmp" || true
    ${pkgs.coreutils}/bin/chown "$admin_user:harbordesk-alert" "$tmp" 2>/dev/null || true
    ${pkgs.coreutils}/bin/mv "$tmp" "$dest" || ${pkgs.coreutils}/bin/rm -f "$tmp"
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
      wall.enable = lib.mkIf (cfg.smartd.email == "") false;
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
