{ config, lib, pkgs, ... }:

let
  cfg = config.homestead;
  admin = lib.escapeShellArg cfg.admin.name;
  shares = cfg.samba.shares;
  shareNames = builtins.attrNames shares;
  sharePaths = lib.mapAttrs (_: rel: "${cfg.storage.mountPoint}/${rel}") shares;
  discoveryEnabled = cfg.samba.discovery.enable;
  recycleEnabled = cfg.samba.recycle.enable;
  recycleDirName = cfg.samba.recycle.dirName;
  recycleRetentionDays = cfg.samba.recycle.retentionDays;
  storageMount = cfg.storage.mountPoint;
  validRelPath = rel:
    builtins.isString rel
    && builtins.match "[A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*" rel != null;
  recycleStanza = lib.optionalAttrs recycleEnabled {
    "vfs objects" = "recycle";
    "recycle:repository" = "${recycleDirName}";
    "recycle:keeptree" = "yes";
    "recycle:versions" = "yes";
    "recycle:touch" = "yes";
    "recycle:exclude" = "*.tmp,*.temp,*.part,*.crdownload,~*";
    "recycle:exclude_dir" = "${recycleDirName},.fileshelf_trash";
  };
  shareStanzas = lib.mapAttrs (_: path: {
    inherit path;
    browseable = "yes";
    "read only" = "no";
    "guest ok" = "no";
    "valid users" = cfg.admin.name;
    "create mask" = "0660";
    "directory mask" = "0770";
  } // recycleStanza) sharePaths;
  recycleCleanupScript = pkgs.writeShellScript "homelab-smb-recycle-cleanup" ''
    set -euo pipefail
    mount_point=${lib.escapeShellArg storageMount}
    if ! ${pkgs.util-linux}/bin/mountpoint --quiet -- "$mount_point"; then
      exit 0
    fi
    dir_name=${lib.escapeShellArg recycleDirName}
    if [ -z "$dir_name" ] || [ "$dir_name" = "." ] || [ "$dir_name" = ".." ]; then
      echo "Invalid recycle dirName: $dir_name" >&2
      exit 1
    fi
    share_paths=(${lib.concatStringsSep " " (map lib.escapeShellArg (lib.attrValues sharePaths))})
    managed_cfg=${lib.escapeShellArg "${dataPath}/syshelper/samba/smb.conf"}
    if [ -r "$managed_cfg" ]; then
      # Only collect dynamic shares that actually enable the recycle VFS object.
      while IFS= read -r dyn_path; do
        [ -n "$dyn_path" ] && share_paths+=("$dyn_path")
      done < <(${pkgs.gawk}/bin/awk '
        function flush() {
          if (cur_path != "" && has_recycle) print cur_path
          cur_path=""; has_recycle=0
        }
        /^[[:space:]]*\[/ { flush(); next }
        {
          line=$0
          sub(/^[[:space:]]+/, "", line)
          sub(/[[:space:]]+$/, "", line)
          if (tolower(line) ~ /^path[[:space:]]*=/) {
            sub(/^[^=]*=[[:space:]]*/, "", line)
            cur_path=line
          } else if (tolower(line) ~ /^vfs objects[[:space:]]*=/) {
            sub(/^[^=]*=[[:space:]]*/, "", line)
            if (line ~ /(^|[[:space:]])recycle([[:space:]]|$)/) has_recycle=1
          }
        }
        END { flush() }
      ' "$managed_cfg")
    fi
    declare -A seen_paths=()
    for share_path in "''${share_paths[@]}"; do
      [ -n "$share_path" ] || continue
      if [ -n "''${seen_paths[$share_path]:-}" ]; then
        continue
      fi
      seen_paths[$share_path]=1
      recycle_dir="$share_path/$dir_name"
      # Samba rename changes inode ctime, even when the original mtime is old.
      # Later metadata changes may extend retention, never shorten it.
      if [ -d "$recycle_dir" ] && [ ! -L "$recycle_dir" ]; then
        ${pkgs.findutils}/bin/find "$recycle_dir" -xdev \( -type f -o -type l \) -ctime +${toString recycleRetentionDays} -delete
        ${pkgs.findutils}/bin/find "$recycle_dir" -xdev -mindepth 1 -type d -empty -delete
      fi
    done
  '';
  dataPath =
    if cfg.harbordesk.dataDir != null
    then cfg.harbordesk.dataDir
    else "${cfg.storage.mountPoint}/system/harbordesk";
  resolveSmbConfig = pkgs.writeShellScript "homelab-resolve-smb-config" ''
    set -eu
    cfg="/etc/samba/smb.conf"
    managed=${lib.escapeShellArg "${dataPath}/syshelper/samba/smb.conf"}
    use_managed=0
    if [ -f "$managed" ]; then
      ifaces=$(${pkgs.gnused}/bin/sed -nE 's/^[[:space:]]*interfaces[[:space:]]*=[[:space:]]*(.*)$/\1/p' "$managed" | ${pkgs.coreutils}/bin/head -n1 | ${pkgs.coreutils}/bin/tr ',' ' ')
      use_managed=1
      for iface in $ifaces; do
        if [ "$iface" != "lo" ] && [[ "$iface" != */* ]] && [ ! -e "/sys/class/net/$iface" ]; then
          use_managed=0
          break
        fi
      done
    fi
    if [ "$use_managed" -eq 1 ]; then
      cfg="$managed"
    elif [ -f /run/homelab/smb.conf ]; then
      cfg="/run/homelab/smb.conf"
    fi
    printf '%s\n' "$cfg"
  '';
in
lib.mkIf (cfg.storage.enable && cfg.samba.enable) {
  assertions = [
    {
      assertion = cfg.samba.trustedInterfaces != [ ];
      message = "Set samba.trustedInterfaces to the actual LAN interface before enabling Samba.";
    }
    {
      assertion = shareNames != [ ];
      message = "Configure at least one share in samba.shares before enabling Samba.";
    }
    {
      assertion = lib.all validRelPath (builtins.attrValues shares);
      message = "Each path in samba.shares must be a relative directory under storage.mountPoint without leading/trailing slashes or '..'.";
    }
    {
      assertion = lib.all (rel: rel != "system" && !(lib.hasPrefix "system/" rel) && rel != "syshelper" && !(lib.hasPrefix "syshelper/" rel) && "${storageMount}/${rel}" != dataPath && !(lib.hasPrefix "${dataPath}/" "${storageMount}/${rel}") && !(lib.hasPrefix "${storageMount}/${rel}/" dataPath)) (builtins.attrValues shares);
      message = "samba.shares must not export reserved system/, syshelper/, or HarborDesk dataDir directories.";
    }
  ];

  services.samba = {
    enable = true;
    openFirewall = false;
    nmbd.enable = false;
    winbindd.enable = false;
    settings = {
      global = {
        workgroup = "WORKGROUP";
        security = "user";
        "map to guest" = "never";
        "server min protocol" = "SMB3";
        "smb encrypt" = "required";
        interfaces = "lo ${lib.concatStringsSep " " cfg.samba.trustedInterfaces}";
        "bind interfaces only" = "yes";
      };
    } // shareStanzas;
  };

  services.avahi = lib.mkIf (discoveryEnabled && cfg.samba.discovery.avahi) {
    enable = true;
    nssmdns4 = true;
    openFirewall = false;
    settings = {
      server = {
        allow-interfaces = cfg.samba.trustedInterfaces;
      };
      publish = {
        disable-publishing = false;
        disable-user-service-publishing = false;
        publish-addresses = true;
        publish-workstation = true;
      };
    };
    extraServiceFiles = {
      smb = ''
        <?xml version="1.0" standalone='no'?><!--*-nxml-*-->
        <!DOCTYPE service-group SYSTEM "avahi-service.dtd">
        <service-group>
          <name replace-wildcards="yes">%h SMB</name>
          <service>
            <type>_smb._tcp</type>
            <port>445</port>
          </service>
        </service-group>
      '';
    } // lib.optionalAttrs (cfg.harbordesk.enable && cfg.harbordesk.openFirewall && !(builtins.elem cfg.harbordesk.host [ "127.0.0.1" "::1" "localhost" ])) {
      harbordesk = ''
        <?xml version="1.0" standalone='no'?><!--*-nxml-*-->
        <!DOCTYPE service-group SYSTEM "avahi-service.dtd">
        <service-group>
          <name replace-wildcards="yes">%h HarborDesk</name>
          <service>
            <type>_http._tcp</type>
            <port>${toString cfg.harbordesk.port}</port>
          </service>
        </service-group>
      '';
    };
  };

  # nixpkgs' services.samba-wsdd.interface only accepts a single string, while
  # upstream wsdd supports repeated --interface flags (argparse action='append').
  services.samba-wsdd = lib.mkIf (discoveryEnabled && cfg.samba.discovery.wsdd) {
    enable = true;
    openFirewall = false;
    workgroup = "WORKGROUP";
    hostname = cfg.hostName;
    discovery = true;
    interface = lib.head cfg.samba.trustedInterfaces;
    extraOptions = [ "--shortlog" ]
      ++ lib.concatMap (iface: [ "--interface" iface ]) (lib.tail cfg.samba.trustedInterfaces);
  };

  networking.firewall.interfaces = lib.genAttrs cfg.samba.trustedInterfaces (_: {
    allowedTCPPorts =
      [ 445 ]
      ++ lib.optional (discoveryEnabled && cfg.samba.discovery.wsdd) 5357;
    allowedUDPPorts =
      lib.optional (discoveryEnabled && cfg.samba.discovery.avahi) 5353
      ++ lib.optional (discoveryEnabled && cfg.samba.discovery.wsdd) 3702;
  });

  systemd.services.homelab-smb-recycle-cleanup = lib.mkIf recycleEnabled {
    description = "Clean expired files from Samba vfs_recycle bins";
    serviceConfig = {
      Type = "oneshot";
      ExecStart = recycleCleanupScript;
      PrivateTmp = true;
      ProtectHome = true;
      NoNewPrivileges = true;
      ProtectKernelModules = true;
      ProtectControlGroups = true;
      SystemCallArchitectures = "native";
    };
  };

  systemd.timers.homelab-smb-recycle-cleanup = lib.mkIf recycleEnabled {
    description = "Daily Samba vfs_recycle bin retention cleanup";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "daily";
      Persistent = true;
      RandomizedDelaySec = "15m";
    };
  };

  # Samba only depends on the primary data disk, not ssdData.
  systemd.services.samba-smbd = {
    wantedBy = [ "homelab-storage-ready.service" ];
    requires = [ "homelab-storage-ready.service" ];
    wants = [ "homelab-net-fallback.service" ];
    after = [ "homelab-storage-ready.service" "homelab-net-fallback.service" ];
    bindsTo = [ "homelab-storage-ready.service" ];
    serviceConfig.ExecStart = lib.mkForce [
      ""
      (pkgs.writeShellScript "homelab-smbd-start" ''
        set -eu
        cfg="$(${resolveSmbConfig})"
        exec ${config.services.samba.package}/sbin/smbd --foreground --no-process-group -s "$cfg"
      '')
    ];
    preStart = lib.mkBefore (
      (lib.concatMapStringsSep "\n" (path: ''
        if [ ! -d ${lib.escapeShellArg path} ]; then
          ${pkgs.coreutils}/bin/install -d -m 0770 -o ${admin} -g ${admin} -- ${lib.escapeShellArg path}
        fi
      '') (builtins.attrValues sharePaths))
      + ''

        # Apply one-time Samba password created by homelab-install, then remove it only on success.
        if [ -f /etc/homelab/samba-bootstrap.pass ]; then
          IFS= read -r smb_pass < /etc/homelab/samba-bootstrap.pass || smb_pass=""
          if [ -n "$smb_pass" ]; then
            cfg="$(${resolveSmbConfig})"
            if printf '%s\n%s\n' "$smb_pass" "$smb_pass" | ${config.services.samba.package}/bin/smbpasswd -c "$cfg" -s -a ${admin}; then
              ${pkgs.coreutils}/bin/rm -f /etc/homelab/samba-bootstrap.pass
            else
              echo "WARNING: smbpasswd bootstrap failed; keeping /etc/homelab/samba-bootstrap.pass for retry." >&2
            fi
          else
            ${pkgs.coreutils}/bin/rm -f /etc/homelab/samba-bootstrap.pass
          fi
        fi
      ''
    );
  };
}
