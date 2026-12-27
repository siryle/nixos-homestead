{ config, lib, pkgs, ... }:

let
  cfg = config.homestead;
  ssd = cfg.ssdData;
  ssdEnabled = cfg.storage.enable && ssd.enable;
  dockerDataRoot = "${ssd.mountPoint}/docker";
  storageDeps = [ "homelab-storage-ready.service" ]
    ++ lib.optional ssdEnabled "homelab-data-ssd-ready.service";

  autoAllowHostNetwork = cfg.docker.autoAllowHostNetwork;
  trustedInterfaces = cfg.samba.trustedInterfaces;
  hostFwEnabled = cfg.storage.enable && autoAllowHostNetwork && config.networking.firewall.enable;

  dockerHostFwScript = pkgs.writeShellApplication {
    name = "homelab-docker-host-fw";
    runtimeInputs = with pkgs; [
      bash
      config.virtualisation.docker.package
      coreutils
      gawk
      gnugrep
      gnused
      iproute2
      iptables
    ];
    text = ''
      set -euo pipefail

      CHAIN="homelab-docker-host"
      ACTIVE_FALLBACK_FILE="/run/homelab/active-iface"
      CONFIGURED_IFACES=(${lib.concatMapStringsSep " " lib.escapeShellArg trustedInterfaces})

      ensure_chain() {
        local cmd="$1"
        if "$cmd" -w -nL nixos-fw >/dev/null 2>&1; then
          "$cmd" -w -N "$CHAIN" 2>/dev/null || true
          if ! "$cmd" -w -C nixos-fw -j "$CHAIN" 2>/dev/null; then
            "$cmd" -w -I nixos-fw 1 -j "$CHAIN"
          fi
        fi
      }

      flush_chain() {
        local cmd="$1"
        if "$cmd" -w -nL "$CHAIN" >/dev/null 2>&1; then
          "$cmd" -w -F "$CHAIN"
        fi
      }

      if [ "''${1:-}" = "--flush" ]; then
        flush_chain iptables
        flush_chain ip6tables
        exit 0
      fi

      get_active_ifaces() {
        local found=0 iface
        for iface in "''${CONFIGURED_IFACES[@]}"; do
          if [ -e "/sys/class/net/$iface" ]; then
            printf '%s\n' "$iface"
            found=1
          fi
        done
        if [ "$found" -eq 0 ] && [ -r "$ACTIVE_FALLBACK_FILE" ]; then
          IFS= read -r iface < "$ACTIVE_FALLBACK_FILE" || iface=""
          case "$iface" in
            ""|*[!A-Za-z0-9_.:-]*) ;;
            *)
              if [ -e "/sys/class/net/$iface" ]; then
                printf '%s\n' "$iface"
              fi
              ;;
          esac
        fi
      }

      collect_host_ports() {
        local pid_file
        pid_file="$(mktemp)"
        # shellcheck disable=SC2064
        trap "rm -f '$pid_file'" RETURN

        local cids=()
        mapfile -t cids < <(docker ps -q --no-trunc 2>/dev/null || true)
        if [ "''${#cids[@]}" -eq 0 ]; then
          return 0
        fi

        local cid mode cgroup_procs
        while read -r cid mode; do
          [ "$mode" = "host" ] || continue
          cgroup_procs="/sys/fs/cgroup/system.slice/docker-''${cid}.scope/cgroup.procs"
          if [ -r "$cgroup_procs" ]; then
            cat "$cgroup_procs" >> "$pid_file" 2>/dev/null || true
          else
            docker top "$cid" -eo pid 2>/dev/null | awk 'NR>1 && $1 ~ /^[0-9]+$/ {print $1}' >> "$pid_file" || true
          fi
        done < <(docker inspect --format '{{.Id}} {{.HostConfig.NetworkMode}}' "''${cids[@]}" 2>/dev/null || true)

        if [ ! -s "$pid_file" ]; then
          return 0
        fi

        ss -H -t -u -l -n -p 2>/dev/null | awk '
          NR == FNR {
            if ($1 ~ /^[0-9]+$/) pids[$1] = 1
            next
          }
          {
            proto = $1
            if (proto != "tcp" && proto != "udp") next
            local_addr = $5
            if (local_addr ~ /^\[?(::ffff:)?127\./ || local_addr ~ /^\[?::1(\]|%|:[0-9]+$)/) next
            if (match(local_addr, /:[0-9]+$/)) {
              host = substr(local_addr, 1, RSTART - 1)
              port = substr(local_addr, RSTART + 1, RLENGTH - 1)
            } else {
              next
            }
            if (host == "*" || host == "[::]" || host == "::") {
              fam = "both"
            } else if (host ~ /^\[/ || host ~ /:/) {
              fam = "6"
            } else {
              fam = "4"
            }
            rest = $0
            matched = 0
            while (match(rest, /pid=[0-9]+/)) {
              p = substr(rest, RSTART + 4, RLENGTH - 4)
              if (p in pids) {
                matched = 1
                break
              }
              rest = substr(rest, RSTART + RLENGTH)
            }
            if (matched && (port + 0) >= 1 && (port + 0) <= 65535) {
              print fam ":" proto ":" port
            }
          }
        ' "$pid_file" - | sort -u
      }

      expected_family_rules() {
        local fam="$1" ifaces_text="$2" ports_text="$3"
        if [ -n "$ifaces_text" ] && [ -n "$ports_text" ]; then
          local iface entry efam rest proto port
          while IFS= read -r iface; do
            [ -n "$iface" ] || continue
            while IFS= read -r entry; do
              [ -n "$entry" ] || continue
              efam="''${entry%%:*}"
              rest="''${entry#*:}"
              proto="''${rest%%:*}"
              port="''${rest#*:}"
              if [ "$efam" = "both" ] || [ "$efam" = "$fam" ]; then
                printf -- '-A %s -i %s -p %s -m %s --dport %s -j nixos-fw-accept\n' "$CHAIN" "$iface" "$proto" "$proto" "$port"
              fi
            done <<< "$ports_text"
          done <<< "$ifaces_text"
        fi
      }

      chain_rules_match() {
        local cmd="$1" fam="$2" ifaces_text="$3" ports_text="$4"
        local actual expected
        actual="$("$cmd" -w -S "$CHAIN" 2>/dev/null | grep -E '^-A ' || true)"
        expected="$(expected_family_rules "$fam" "$ifaces_text" "$ports_text")"
        [ "$actual" = "$expected" ]
      }

      apply_family_rules() {
        local cmd="$1" fam="$2" ifaces_text="$3" ports_text="$4"
        if ! "$cmd" -w -nL nixos-fw >/dev/null 2>&1; then
          return 0
        fi
        ensure_chain "$cmd"
        local rules payload
        rules="$(expected_family_rules "$fam" "$ifaces_text" "$ports_text")"
        payload="*filter"$'\n'"-F $CHAIN"$'\n'
        if [ -n "$rules" ]; then
          payload+="$rules"$'\n'
        fi
        payload+="COMMIT"$'\n'
        printf '%s' "$payload" | "''${cmd}-restore" -w --noflush
      }

      last_sig="__INIT__"
      reconcile() {
        local ifaces_text ports_text sig chain_ok=1 v4_ok=1 v6_ok=1 v6_present=0
        ifaces_text="$(get_active_ifaces)"
        ports_text="$(collect_host_ports)"
        sig="ifaces=[$ifaces_text]|ports=[$ports_text]"

        if ! iptables -w -C nixos-fw -j "$CHAIN" >/dev/null 2>&1; then
          chain_ok=0
        elif ! chain_rules_match iptables 4 "$ifaces_text" "$ports_text"; then
          chain_ok=0
        fi
        if ip6tables -w -nL nixos-fw >/dev/null 2>&1; then
          v6_present=1
          if ! ip6tables -w -C nixos-fw -j "$CHAIN" >/dev/null 2>&1; then
            chain_ok=0
          elif ! chain_rules_match ip6tables 6 "$ifaces_text" "$ports_text"; then
            chain_ok=0
          fi
        fi

        if [ "$sig" != "$last_sig" ] || [ "$chain_ok" -eq 0 ]; then
          if ! apply_family_rules iptables 4 "$ifaces_text" "$ports_text"; then
            v4_ok=0
            printf '[homelab-docker-host-fw] WARNING: iptables update failed; will retry.\n' >&2
          fi
          if [ "$v6_present" -eq 1 ]; then
            if ! apply_family_rules ip6tables 6 "$ifaces_text" "$ports_text"; then
              v6_ok=0
              printf '[homelab-docker-host-fw] WARNING: ip6tables update failed; IPv4 rules remain intact, will retry.\n' >&2
            fi
          fi
          if [ "$v4_ok" -eq 1 ] && [ "$v6_ok" -eq 1 ]; then
            if [ -n "$ports_text" ]; then
              printf '[homelab-docker-host-fw] Allowed on [%s]: %s\n' "$(printf '%s' "$ifaces_text" | tr '\n' ' ' | sed 's/ *$//')" "$(printf '%s' "$ports_text" | tr '\n' ' ' | sed 's/ *$//')"
            else
              printf '[homelab-docker-host-fw] No active non-loopback host-mode container ports.\n'
            fi
            last_sig="$sig"
          fi
        fi
      }

      while true; do
        reconcile || printf '[homelab-docker-host-fw] WARNING: reconcile failed, will retry.\n' >&2
        sleep 5
      done
    '';
  };
in
{
  imports = [ ./docker-published-firewall.nix ];

  config = lib.mkIf cfg.storage.enable {
  virtualisation.docker = {
    enable = true;
    daemon.settings = {
      "live-restore" = false;
    } // lib.optionalAttrs ssdEnabled {
      "data-root" = dockerDataRoot;
    };
    logDriver = "local";
  };

  # Ensure Docker and any restarted containers stop when required storage is unavailable,
  # and start automatically once required storage becomes ready (including hotplug).
  systemd.services.docker = {
    wantedBy = storageDeps;
    requires = storageDeps;
    after = storageDeps;
    bindsTo = storageDeps;
    preStart = lib.mkIf ssdEnabled (lib.mkBefore ''
      if [ ! -d ${lib.escapeShellArg dockerDataRoot} ]; then
        ${pkgs.coreutils}/bin/install -d -m 0710 -o root -g root -- ${lib.escapeShellArg dockerDataRoot}
      fi
    '');
  };

  networking.firewall = lib.mkIf hostFwEnabled {
    extraCommands = ''
      iptables -w -N homelab-docker-host 2>/dev/null || true
      iptables -w -C nixos-fw -j homelab-docker-host 2>/dev/null || iptables -w -A nixos-fw -j homelab-docker-host
      ip6tables -w -N homelab-docker-host 2>/dev/null || true
      ip6tables -w -C nixos-fw -j homelab-docker-host 2>/dev/null || ip6tables -w -A nixos-fw -j homelab-docker-host
    '';
    extraStopCommands = ''
      iptables -w -D nixos-fw -j homelab-docker-host 2>/dev/null || true
      iptables -w -F homelab-docker-host 2>/dev/null || true
      iptables -w -X homelab-docker-host 2>/dev/null || true
      ip6tables -w -D nixos-fw -j homelab-docker-host 2>/dev/null || true
      ip6tables -w -F homelab-docker-host 2>/dev/null || true
      ip6tables -w -X homelab-docker-host 2>/dev/null || true
    '';
  };

  # Automatically open/close firewall ports for running Docker containers using network_mode: host
  # on trusted LAN interfaces (or Plan A fallback interface), skipping loopback-only bindings.
  systemd.services.homelab-docker-host-fw = lib.mkIf hostFwEnabled {
    description = "Auto-allow listening ports of Docker network_mode: host containers";
    wantedBy = [ "multi-user.target" "docker.service" ];
    requires = [ "docker.service" ];
    wants = [ "homelab-net-fallback.service" ];
    after = [ "docker.service" "firewall.service" "homelab-net-fallback.service" ];
    bindsTo = [ "docker.service" ];
    serviceConfig = {
      Type = "simple";
      ExecStart = "${dockerHostFwScript}/bin/homelab-docker-host-fw";
      ExecStopPost = "${dockerHostFwScript}/bin/homelab-docker-host-fw --flush";
      Restart = "on-failure";
      RestartSec = "5s";
      NoNewPrivileges = true;
      PrivateTmp = true;
      ProtectHome = true;
      LockPersonality = true;
      RestrictRealtime = true;
      SystemCallArchitectures = "native";
    };
  };
  };
}
