{ config, lib, pkgs, ... }:

let
  cfg = config.homestead;
  net = cfg.network;
  netMode = net.mode;
  isStaticNet = netMode == "static";
  dnsList = net.dns;
  dnsCsv = lib.concatStringsSep "," dnsList;

  sambaEnabled = cfg.storage.enable && cfg.samba.enable;
  dataPath =
    if cfg.harbordesk.dataDir != null
    then cfg.harbordesk.dataDir
    else "${cfg.storage.mountPoint}/system/harbordesk";
  managedSmbConfig = "${dataPath}/syshelper/samba/smb.conf";
  trustedInterfaces = cfg.samba.trustedInterfaces;
  configuredIfaces = lib.unique (
    (lib.optional (isStaticNet && net.interface != null && net.interface != "") net.interface)
    ++ trustedInterfaces
  );

  # Management ports follow live listeners on the selected fallback interface.
  fallbackPorts = [ 22 ] ++ lib.optionals sambaEnabled [ 445 ];

  fwExtraScript = ''
    if [ -r /run/homelab/active-iface ]; then
      IFS= read -r fb_iface < /run/homelab/active-iface || fb_iface=""
      case "$fb_iface" in
        ""|*[!A-Za-z0-9_.:-]*) ;;
        *)
          for port in ${lib.concatMapStringsSep " " toString fallbackPorts}; do
            iptables -w -A nixos-fw -i "$fb_iface" -p tcp -m tcp --dport "$port" -j nixos-fw-accept
            ip6tables -w -A nixos-fw -i "$fb_iface" -p tcp -m tcp --dport "$port" -j nixos-fw-accept 2>/dev/null || true
          done
          ;;
      esac
    fi
  '';

  fallbackScript = pkgs.writeShellApplication {
    name = "homelab-net-fallback";
    runtimeInputs = with pkgs; [
      bash
      coreutils
      gnugrep
      gnused
      iproute2
      iptables
      networkmanager
    ];
    text = ''
      set -euo pipefail

      STATE_DIR="/run/homelab"
      ACTIVE_FILE="$STATE_DIR/active-iface"
      SMB_CFG="$STATE_DIR/smb.conf"
      NM_CON="homelab-lan-fallback"

      CONFIGURED_IFACES=(${lib.concatMapStringsSep " " lib.escapeShellArg configuredIfaces})
      FALLBACK_PORTS=(${lib.concatMapStringsSep " " toString fallbackPorts})
      IS_STATIC=${if isStaticNet then "1" else "0"}
      STATIC_ADDR=${lib.escapeShellArg (if isStaticNet then "${net.address}/${toString net.prefixLength}" else "")}
      STATIC_GW=${lib.escapeShellArg (if isStaticNet then net.gateway else "")}
      STATIC_DNS=${lib.escapeShellArg (if isStaticNet then dnsCsv else "")}
      SAMBA_ENABLED=${if sambaEnabled then "1" else "0"}
      MANAGED_SMB_CFG=${lib.escapeShellArg managedSmbConfig}

      log() {
        printf '[homelab-net-fallback] %s\n' "$*"
      }

      clear_fallback_state() {
        if [ -r "$ACTIVE_FILE" ]; then
          local prev_iface port
          IFS= read -r prev_iface < "$ACTIVE_FILE" || prev_iface=""
          case "$prev_iface" in
            ""|*[!A-Za-z0-9_.:-]*) ;;
            *)
              for port in "''${FALLBACK_PORTS[@]}"; do
                iptables -w -D nixos-fw -i "$prev_iface" -p tcp -m tcp --dport "$port" -j nixos-fw-accept 2>/dev/null || true
                ip6tables -w -D nixos-fw -i "$prev_iface" -p tcp -m tcp --dport "$port" -j nixos-fw-accept 2>/dev/null || true
              done
              ;;
          esac
        fi
        rm -f "$ACTIVE_FILE" "$SMB_CFG"
        if nmcli -t -f NAME connection show 2>/dev/null | grep -qx "$NM_CON"; then
          nmcli connection delete "$NM_CON" >/dev/null 2>&1 || true
        fi
      }

      # Plan A: if any configured interface exists, keep declarative config unchanged.
      for iface in "''${CONFIGURED_IFACES[@]}"; do
        if [ -e "/sys/class/net/$iface" ]; then
          clear_fallback_state
          log "Configured interface '$iface' is present; using declarative settings."
          exit 0
        fi
      done

      log "None of the configured interfaces (''${CONFIGURED_IFACES[*]}) exist; checking wired NICs for single-cable fallback..."

      list_wired_ifaces() {
        local p iface
        for p in /sys/class/net/*; do
          [ -e "$p/device" ] || continue
          iface="''${p##*/}"
          [ -r "$p/type" ] || continue
          [ "$(cat "$p/type")" = "1" ] || continue
          [ ! -d "$p/wireless" ] || continue
          [ ! -d "$p/phy80211" ] || continue
          printf '%s\n' "$iface"
        done
      }

      mapfile -t wired_ifaces < <(list_wired_ifaces)
      if [ "''${#wired_ifaces[@]}" -eq 0 ]; then
        clear_fallback_state
        log "WARNING: No physical wired Ethernet interfaces detected."
        exit 0
      fi

      # Bring interfaces up so link carrier negotiation can complete.
      for iface in "''${wired_ifaces[@]}"; do
        ip link set "$iface" up 2>/dev/null || true
      done

      # Wait up to 10s for at least one wired NIC to detect a cable.
      found_carrier=0
      for _ in $(seq 1 20); do
        for iface in "''${wired_ifaces[@]}"; do
          if [ -r "/sys/class/net/$iface/carrier" ] && [ "$(cat "/sys/class/net/$iface/carrier" 2>/dev/null || echo 0)" = "1" ]; then
            found_carrier=1
            break
          fi
        done
        if [ "$found_carrier" -eq 1 ]; then
          break
        fi
        sleep 0.5
      done

      # Give a possible second cable extra time to finish link negotiation (dual-NIC safety).
      if [ "$found_carrier" -eq 1 ]; then
        sleep 2
      fi

      active_ifaces=()
      for iface in "''${wired_ifaces[@]}"; do
        if [ -r "/sys/class/net/$iface/carrier" ] && [ "$(cat "/sys/class/net/$iface/carrier" 2>/dev/null || echo 0)" = "1" ]; then
          active_ifaces+=("$iface")
        fi
      done

      if [ "''${#active_ifaces[@]}" -eq 0 ]; then
        clear_fallback_state
        log "WARNING: No wired interface has link carrier; leaving Samba/firewall restricted to local console."
        exit 0
      fi

      if [ "''${#active_ifaces[@]}" -gt 1 ]; then
        clear_fallback_state
        log "WARNING: Multiple wired interfaces have link carrier (''${active_ifaces[*]}). Refusing to guess LAN port for safety; unplug extra cable and reboot or update settings.nix."
        exit 0
      fi

      fallback_iface="''${active_ifaces[0]}"
      log "Single active wired interface detected: '$fallback_iface'. Applying runtime fallback."

      # Clear any stale rules/state from an earlier fallback interface before binding the new one.
      clear_fallback_state

      install -d -m 0755 -o root -g root "$STATE_DIR"
      printf '%s\n' "$fallback_iface" > "$ACTIVE_FILE"

      if [ "$IS_STATIC" -eq 1 ]; then
        if nmcli -t -f NAME connection show 2>/dev/null | grep -qx "$NM_CON"; then
          nmcli connection delete "$NM_CON" >/dev/null 2>&1 || true
        fi
        nm_args=(
          connection add
          save no
          type ethernet
          ifname "$fallback_iface"
          con-name "$NM_CON"
          connection.autoconnect yes
          connection.autoconnect-priority 200
          ipv4.method manual
          ipv4.addresses "$STATIC_ADDR"
          ipv4.gateway "$STATIC_GW"
          ipv6.method auto
        )
        if [ -n "$STATIC_DNS" ]; then
          nm_args+=(ipv4.dns "$STATIC_DNS")
        fi
        if nmcli "''${nm_args[@]}" && nmcli connection up "$NM_CON"; then
          log "Applied static IP $STATIC_ADDR (gw $STATIC_GW) to '$fallback_iface'."
        else
          log "WARNING: Failed to apply static IP via NetworkManager on '$fallback_iface'."
        fi
      fi

      if [ "$SAMBA_ENABLED" -eq 1 ]; then
        smb_src=""
        if [ -r "$MANAGED_SMB_CFG" ]; then
          smb_src="$MANAGED_SMB_CFG"
        elif [ -r /etc/samba/smb.conf ]; then
          smb_src="/etc/samba/smb.conf"
        fi
        if [ -n "$smb_src" ]; then
          sed -E "s|^[[:space:]]*interfaces[[:space:]]*=.*$|interfaces=lo ''${fallback_iface}|" "$smb_src" > "$SMB_CFG.tmp"
          chmod 0644 "$SMB_CFG.tmp"
          mv "$SMB_CFG.tmp" "$SMB_CFG"
          log "Prepared fallback Samba config at $SMB_CFG from '$smb_src' for 'lo $fallback_iface'."
        fi
      fi

      for port in "''${FALLBACK_PORTS[@]}"; do
        if iptables -w -nL nixos-fw >/dev/null 2>&1; then
          if ! iptables -w -C nixos-fw -i "$fallback_iface" -p tcp -m tcp --dport "$port" -j nixos-fw-accept 2>/dev/null; then
            iptables -w -I nixos-fw 1 -i "$fallback_iface" -p tcp -m tcp --dport "$port" -j nixos-fw-accept
          fi
        fi
        if ip6tables -w -nL nixos-fw >/dev/null 2>&1; then
          if ! ip6tables -w -C nixos-fw -i "$fallback_iface" -p tcp -m tcp --dport "$port" -j nixos-fw-accept 2>/dev/null; then
            ip6tables -w -I nixos-fw 1 -i "$fallback_iface" -p tcp -m tcp --dport "$port" -j nixos-fw-accept
          fi
        fi
      done
      log "Opened firewall TCP ports (''${FALLBACK_PORTS[*]}) on fallback interface '$fallback_iface'."
    '';
  };
in
lib.mkIf (configuredIfaces != [ ]) {
  networking.firewall.extraCommands = lib.mkIf (config.networking.firewall.enable && fallbackPorts != [ ]) fwExtraScript;

  systemd.services.homelab-net-fallback = {
    description = "Fallback network/Samba/firewall binding when configured NIC is missing";
    wantedBy = [ "multi-user.target" ];
    after = [ "NetworkManager.service" "firewall.service" ]
      ++ lib.optional cfg.storage.enable "homelab-storage-ready.service";
    wants = [ "NetworkManager.service" ];
    before = [ "samba-smbd.service" "harbordesk.service" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${fallbackScript}/bin/homelab-net-fallback";
    };
  };
}
