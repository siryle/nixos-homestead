{ config, lib, pkgs, ... }:

let
  cfg = config.homestead;
  ssd = cfg.ssdData;
  ssdEnabled = cfg.storage.enable && ssd.enable;
  dockerDataRoot = "${ssd.mountPoint}/docker";
  storageDeps = [ "homelab-storage-ready.service" ]
    ++ lib.optional ssdEnabled "homelab-data-ssd-ready.service";

  autoAllowHostNetwork = cfg.docker.autoAllowHostNetwork;
  allowBridgeHostAccess = cfg.docker.allowBridgeHostAccess;
  trustedInterfaces = cfg.samba.trustedInterfaces;
  macvlanFwEnabled = cfg.storage.enable && config.networking.firewall.enable;
  hostFwEnabled = cfg.storage.enable && autoAllowHostNetwork && config.networking.firewall.enable;
  trustedFwEnabled = cfg.storage.enable && config.networking.firewall.enable && allowBridgeHostAccess;
  fwServiceEnabled = hostFwEnabled || macvlanFwEnabled || trustedFwEnabled;
  manageHarborDesk = cfg.harbordesk.enable && cfg.harbordesk.openFirewall
    && config.networking.firewall.enable
    && !(builtins.elem cfg.harbordesk.host [ "127.0.0.1" "::1" "localhost" ]);
  sambaFwEnabled = if (cfg.storage.enable && cfg.samba.enable) then "1" else "0";
  httpsProxyEnabled = if cfg.httpsProxy.enable then "1" else "0";

  dockerHostFwScript = pkgs.writeShellApplication {
    name = "homelab-docker-host-fw";
    runtimeInputs = with pkgs; [
      bash
      config.virtualisation.docker.package
      coreutils
      gawk
      gnugrep
      gnused
      systemd
      iproute2
      iptables
    ];
    text = ''
      set -euo pipefail

      CHAIN="homelab-docker-host"
      MV_CHAIN="homelab-macvlan-host"
      TR_CHAIN="homelab-docker-trusted"
      ACTIVE_FALLBACK_FILE="/run/homelab/active-iface"
      MV_ROUTES_FILE="/run/harbordesk-macvlan/routes"
      MV_PORTS_FILE="/run/harbordesk-macvlan/ports"
      AUTO_ALLOW_HOST_PORTS=${if autoAllowHostNetwork then "1" else "0"}
      ALLOW_BRIDGE_HOST_ACCESS=${if allowBridgeHostAccess then "1" else "0"}
      MANAGE_HD=${if manageHarborDesk then "1" else "0"}
      SAMBA_FW_ENABLED=${lib.escapeShellArg sambaFwEnabled}
      HTTPS_PROXY_ENABLED=${lib.escapeShellArg httpsProxyEnabled}
      CONFIGURED_IFACES=(${lib.concatMapStringsSep " " lib.escapeShellArg trustedInterfaces})

      ensure_chain() {
        local cmd="$1" chain="''${2:-$CHAIN}"
        if "$cmd" -w -nL nixos-fw >/dev/null 2>&1; then
          "$cmd" -w -N "$chain" 2>/dev/null || true
          if ! "$cmd" -w -C nixos-fw -j "$chain" 2>/dev/null; then
            "$cmd" -w -I nixos-fw 1 -j "$chain"
          fi
        fi
      }

      flush_chain() {
        local cmd="$1" chain="''${2:-$CHAIN}"
        if "$cmd" -w -nL "$chain" >/dev/null 2>&1; then
          "$cmd" -w -F "$chain"
        fi
      }

      if [ "''${1:-}" = "--flush" ]; then
        flush_chain iptables "$CHAIN"
        flush_chain ip6tables "$CHAIN"
        flush_chain iptables "$MV_CHAIN"
        flush_chain iptables "$TR_CHAIN"
        rm -f "$MV_PORTS_FILE"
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

      read_macvlan_routes() {
        [ -r "$MV_ROUTES_FILE" ] || return 0
        local shim cidr
        while read -r shim cidr _; do
          [[ "$shim" =~ ^(shim-|hdmv-)[A-Za-z0-9_.:-]{1,10}$ ]] || continue
          [[ "$cidr" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}/([0-9]|[12][0-9]|3[0-2])$ ]] || continue
          if [ -e "/sys/class/net/$shim" ]; then
            printf '%s %s\n' "$shim" "$cidr"
          fi
        done < "$MV_ROUTES_FILE"
      }

      # Only the management server PID owns the current and reserved listeners.
      # Never trust a port supplied by an unprivileged request or a child process.
      management_ports() {
        local pid="$1"
        [[ "$pid" =~ ^[1-9][0-9]*$ ]] || return 0
        ss -H -ltnp | awk -v owner="pid=$pid," -v owner_end="pid=$pid)" '
          (index($0,owner) || index($0,owner_end)) && $4 !~ /^\[?(::ffff:)?127\./ && $4 !~ /^\[?::1(\]|%|:[0-9]+$)/ && match($4,/:[0-9]+$/) {
            print substr($4,RSTART+1)
          }' | sort -un
      }

      read_docker_bridges() {
        [ "$ALLOW_BRIDGE_HOST_ACCESS" = "1" ] || return 0
        local ids=() nname full_id bridge_opt bridge
        mapfile -t ids < <(docker network ls --filter driver=bridge -q 2>/dev/null || true)
        [ "''${#ids[@]}" -gt 0 ] || return 0
        while IFS='|' read -r nname full_id bridge_opt; do
          [ -n "$full_id" ] || continue
          if [ -n "$bridge_opt" ] && [ "$bridge_opt" != "<no value>" ]; then
            bridge="$bridge_opt"
          elif [ "$nname" = "bridge" ]; then
            bridge="docker0"
          else
            bridge="br-''${full_id:0:12}"
          fi
          [[ "$bridge" =~ ^[A-Za-z0-9_.:-]{1,15}$ ]] || continue
          if [ -e "/sys/class/net/$bridge" ]; then
            printf '%s -\n' "$bridge"
          fi
        done < <(docker network inspect --format '{{.Name}}|{{.Id}}|{{with index .Options "com.docker.network.bridge.name"}}{{.}}{{end}}' "''${ids[@]}" 2>/dev/null || true) | sort -u
      }

      expected_source_rules() {
        local chain="$1" sources_text="$2" ports_text="$3" tcp_ports_text="$4" include_icmp="$5"
        [ -n "$sources_text" ] || return 0
        local iface cidr p entry efam rest proto port src_args
        while read -r iface cidr; do
          [ -n "$iface" ] && [ -n "$cidr" ] || continue
          src_args=""
          if [ "$cidr" != "-" ]; then
            src_args="-s $cidr "
          fi
          if [ "$include_icmp" = "1" ]; then
            printf -- '-A %s %s-i %s -p icmp -j nixos-fw-accept\n' "$chain" "$src_args" "$iface"
          fi
          while IFS= read -r p; do
            [ -n "$p" ] || continue
            if [ "$include_icmp" = "1" ]; then
              printf -- '-A %s %s-i %s -p tcp -m tcp --dport %s -j nixos-fw-accept\n' "$chain" "$src_args" "$iface" "$p"
            else
              printf -- '-A %s %s-i %s -m addrtype --dst-type LOCAL -p tcp -m tcp --dport %s -j nixos-fw-accept\n' "$chain" "$src_args" "$iface" "$p"
            fi
          done <<< "$tcp_ports_text"
          if [ "$AUTO_ALLOW_HOST_PORTS" = "1" ] && [ -n "$ports_text" ]; then
            while IFS= read -r entry; do
              [ -n "$entry" ] || continue
              efam="''${entry%%:*}"
              rest="''${entry#*:}"
              proto="''${rest%%:*}"
              port="''${rest#*:}"
              if [ "$efam" = "both" ] || [ "$efam" = "4" ]; then
                printf -- '-A %s %s-i %s -p %s -m %s --dport %s -j nixos-fw-accept\n' "$chain" "$src_args" "$iface" "$proto" "$proto" "$port"
              fi
            done <<< "$ports_text"
          fi
        done <<< "$sources_text"
      }

      chain_rules_match() {
        local cmd="$1" fam="$2" ifaces_text="$3" ports_text="$4"
        local actual expected
        actual="$("$cmd" -w -S "$CHAIN" 2>/dev/null | grep -E '^-A ' || true)"
        expected="$(expected_family_rules "$fam" "$ifaces_text" "$ports_text")"
        [ "$actual" = "$expected" ]
      }

      apply_chain_rules() {
        local cmd="$1" chain="$2" rules="$3"
        if ! "$cmd" -w -nL nixos-fw >/dev/null 2>&1; then
          return 0
        fi
        ensure_chain "$cmd" "$chain"
        local payload
        payload="*filter"$'\n'"-F $chain"$'\n'
        if [ -n "$rules" ]; then
          payload+="$rules"$'\n'
        fi
        payload+="COMMIT"$'\n'
        printf '%s' "$payload" | "''${cmd}-restore" -w --noflush
      }

      apply_family_rules() {
        local cmd="$1" fam="$2" ifaces_text="$3" ports_text="$4"
        local rules
        rules="$(expected_family_rules "$fam" "$ifaces_text" "$ports_text")"
        apply_chain_rules "$cmd" "$CHAIN" "$rules"
      }

      last_sig="__INIT__"
      reconcile() {
        local ifaces_text="" ports_text="" mv_routes="" tr_sources="" mv_tcp_ports="" mv_rules="" tr_rules="" sig
        local chain_ok=1 mv_ok=1 tr_ok=1 v4_ok=1 v6_ok=1 mv_apply_ok=1 tr_apply_ok=1 v6_present=0
        local hd_pid="" hd_ports="" lan_ports="" port
        ifaces_text="$(get_active_ifaces)"
        if [ "$AUTO_ALLOW_HOST_PORTS" = "1" ]; then
          ports_text="$(collect_host_ports)"
        fi
        if [ "$MANAGE_HD" = "1" ]; then
          if hd_pid="$(systemctl show --property MainPID --value harbordesk.service 2>/dev/null)"; then
            hd_ports="$(management_ports "$hd_pid" 2>/dev/null || true)"
          else
            hd_pid=""
            hd_ports=""
          fi
        fi
        lan_ports="$( {
          if [ -n "$ports_text" ]; then
            printf '%s\n' "$ports_text"
          fi
          while read -r port; do
            [ -n "$port" ] || continue
            printf 'both:tcp:%s\n' "$port"
          done <<< "$hd_ports"
        } | sed '/^$/d' | sort -u )"
        mv_routes="$(read_macvlan_routes)"
        tr_sources="$(read_docker_bridges)"
        mv_tcp_ports="$( { printf '%s\n' "$hd_ports"; if [ "$SAMBA_FW_ENABLED" = 1 ]; then echo 445; fi; if [ "$HTTPS_PROXY_ENABLED" = 1 ]; then echo 80; echo 443; fi; } | sed '/^$/d' | sort -un)"
        mv_rules="$(expected_source_rules "$MV_CHAIN" "$mv_routes" "$ports_text" "$mv_tcp_ports" 1)"
        tr_rules="$(expected_source_rules "$TR_CHAIN" "$tr_sources" "$ports_text" "$mv_tcp_ports" 0)"
        sig="pid=[$hd_pid]|ifaces=[$ifaces_text]|ports=[$lan_ports]|mv=[$mv_routes]|tr=[$tr_sources]|mvtcp=[$mv_tcp_ports]"

        if [ "$AUTO_ALLOW_HOST_PORTS" = "1" ] || [ "$MANAGE_HD" = "1" ]; then
          if ! iptables -w -C nixos-fw -j "$CHAIN" >/dev/null 2>&1; then
            chain_ok=0
          elif ! chain_rules_match iptables 4 "$ifaces_text" "$lan_ports"; then
            chain_ok=0
          fi
          if ip6tables -w -nL nixos-fw >/dev/null 2>&1; then
            v6_present=1
            if ! ip6tables -w -C nixos-fw -j "$CHAIN" >/dev/null 2>&1; then
              chain_ok=0
            elif ! chain_rules_match ip6tables 6 "$ifaces_text" "$lan_ports"; then
              chain_ok=0
            fi
          fi
        fi
        if ! iptables -w -C nixos-fw -j "$MV_CHAIN" >/dev/null 2>&1; then
          mv_ok=0
        else
          local mv_actual
          mv_actual="$(iptables -w -S "$MV_CHAIN" 2>/dev/null | grep -E '^-A ' || true)"
          if [ "$mv_actual" != "$mv_rules" ]; then
            mv_ok=0
          fi
        fi
        if [ "$ALLOW_BRIDGE_HOST_ACCESS" = "1" ]; then
          if ! iptables -w -C nixos-fw -j "$TR_CHAIN" >/dev/null 2>&1; then
            tr_ok=0
          else
            local tr_actual
            tr_actual="$(iptables -w -S "$TR_CHAIN" 2>/dev/null | grep -E '^-A ' || true)"
            if [ "$tr_actual" != "$tr_rules" ]; then
              tr_ok=0
            fi
          fi
        fi

        if [ "$sig" != "$last_sig" ] || [ "$chain_ok" -eq 0 ] || [ "$mv_ok" -eq 0 ] || [ "$tr_ok" -eq 0 ]; then
          if [ "$AUTO_ALLOW_HOST_PORTS" = "1" ] || [ "$MANAGE_HD" = "1" ]; then
            if ! apply_family_rules iptables 4 "$ifaces_text" "$lan_ports"; then
              v4_ok=0
              printf '[homelab-docker-host-fw] WARNING: iptables update failed; will retry.\n' >&2
            fi
            if [ "$v6_present" -eq 1 ]; then
              if ! apply_family_rules ip6tables 6 "$ifaces_text" "$lan_ports"; then
                v6_ok=0
                printf '[homelab-docker-host-fw] WARNING: ip6tables update failed; IPv4 rules remain intact, will retry.\n' >&2
              fi
            fi
          fi
          if ! apply_chain_rules iptables "$MV_CHAIN" "$mv_rules"; then
            mv_apply_ok=0
            printf '[homelab-docker-host-fw] WARNING: macvlan iptables update failed; will retry.\n' >&2
          fi
          if [ "$ALLOW_BRIDGE_HOST_ACCESS" = "1" ]; then
            if ! apply_chain_rules iptables "$TR_CHAIN" "$tr_rules"; then
              tr_apply_ok=0
              printf '[homelab-docker-host-fw] WARNING: trusted-bridge iptables update failed; will retry.\n' >&2
            fi
          fi
          if [ "$v4_ok" -eq 1 ] && [ "$v6_ok" -eq 1 ] && [ "$mv_apply_ok" -eq 1 ] && [ "$tr_apply_ok" -eq 1 ]; then
            if [ -n "$ports_text" ]; then
              printf '[homelab-docker-host-fw] Allowed on [%s]: %s\n' "$(printf '%s' "$ifaces_text" | tr '\n' ' ' | sed 's/ *$//')" "$(printf '%s' "$ports_text" | tr '\n' ' ' | sed 's/ *$//')"
            fi
            if [ -n "$mv_routes" ]; then
              printf '[homelab-docker-host-fw] Macvlan host-access active for: %s\n' "$(printf '%s' "$mv_routes" | tr '\n' ';' | sed 's/;$//')"
            fi
            if [ -n "$tr_sources" ]; then
              printf '[homelab-docker-host-fw] Docker bridge host-access active for: %s\n' "$(printf '%s' "$tr_sources" | awk '{print $1}' | tr '\n' ' ' | sed 's/ *$//')"
            fi
            last_sig="$sig"
          fi
        fi
        if [ "$v4_ok" -eq 1 ] && [ "$MANAGE_HD" = "1" ] &&
           [ -n "$hd_ports" ] && [ -n "$ifaces_text" ] &&
           iptables -w -C nixos-fw -j "$CHAIN" 2>/dev/null &&
           chain_rules_match iptables 4 "$ifaces_text" "$lan_ports"; then
          if [ "$v6_ok" -ne 1 ] || [ "$mv_apply_ok" -ne 1 ] || [ "$tr_apply_ok" -ne 1 ]; then
            printf '[homelab-docker-host-fw] WARNING: IPv4 homelab-docker-host OK; updating %s despite secondary chain failure (v6=%s mv=%s tr=%s); will retry.\n' "$MV_PORTS_FILE" "$v6_ok" "$mv_apply_ok" "$tr_apply_ok" >&2
          fi
          install -d -m 0755 /run/harbordesk-macvlan
          printf '%s\n' "$hd_ports" | awk -v pid="$hd_pid" '{print $1, pid}' > "$MV_PORTS_FILE.tmp" &&
            mv -f "$MV_PORTS_FILE.tmp" "$MV_PORTS_FILE"
        else
          rm -f "$MV_PORTS_FILE"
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
  boot.kernelModules = [ "macvlan" ];
  networking.networkmanager.unmanaged = [ "interface-name:shim-*" "interface-name:hdmv-*" ];
  systemd.tmpfiles.rules = [
    "d /run/harbordesk-macvlan 0755 root root -"
  ];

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

  networking.firewall = lib.mkIf fwServiceEnabled {
    extraCommands = ''
      iptables -w -N homelab-docker-host 2>/dev/null || true
      iptables -w -C nixos-fw -j homelab-docker-host 2>/dev/null || iptables -w -A nixos-fw -j homelab-docker-host
      ip6tables -w -N homelab-docker-host 2>/dev/null || true
      ip6tables -w -C nixos-fw -j homelab-docker-host 2>/dev/null || ip6tables -w -A nixos-fw -j homelab-docker-host
      iptables -w -N homelab-macvlan-host 2>/dev/null || true
      iptables -w -C nixos-fw -j homelab-macvlan-host 2>/dev/null || iptables -w -A nixos-fw -j homelab-macvlan-host
    '' + lib.optionalString trustedFwEnabled ''
      iptables -w -N homelab-docker-trusted 2>/dev/null || true
      iptables -w -C nixos-fw -j homelab-docker-trusted 2>/dev/null || iptables -w -A nixos-fw -j homelab-docker-trusted
    '';
    extraStopCommands = ''
      iptables -w -D nixos-fw -j homelab-docker-host 2>/dev/null || true
      iptables -w -F homelab-docker-host 2>/dev/null || true
      iptables -w -X homelab-docker-host 2>/dev/null || true
      ip6tables -w -D nixos-fw -j homelab-docker-host 2>/dev/null || true
      ip6tables -w -F homelab-docker-host 2>/dev/null || true
      ip6tables -w -X homelab-docker-host 2>/dev/null || true
      iptables -w -D nixos-fw -j homelab-macvlan-host 2>/dev/null || true
      iptables -w -F homelab-macvlan-host 2>/dev/null || true
      iptables -w -X homelab-macvlan-host 2>/dev/null || true
      iptables -w -D nixos-fw -j homelab-docker-trusted 2>/dev/null || true
      iptables -w -F homelab-docker-trusted 2>/dev/null || true
      iptables -w -X homelab-docker-trusted 2>/dev/null || true
    '';
  };

  # Automatically open/close firewall ports for running Docker containers using network_mode: host
  # on trusted LAN interfaces (or Plan A fallback interface), skipping loopback-only bindings,
  # and keep macvlan host-access shim firewall rules synced with /run/harbordesk-macvlan/routes.
  systemd.services.homelab-docker-host-fw = lib.mkIf fwServiceEnabled {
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
