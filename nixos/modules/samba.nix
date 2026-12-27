{ config, lib, pkgs, ... }:

let
  cfg = config.homestead;
  admin = lib.escapeShellArg cfg.admin.name;
  shares = cfg.samba.shares;
  shareNames = builtins.attrNames shares;
  sharePaths = lib.mapAttrs (_: rel: "${cfg.storage.mountPoint}/${rel}") shares;
  validRelPath = rel:
    builtins.isString rel
    && builtins.match "[A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*" rel != null;
  shareStanzas = lib.mapAttrs (_: path: {
    inherit path;
    browseable = "yes";
    "read only" = "no";
    "guest ok" = "no";
    "valid users" = cfg.admin.name;
    "create mask" = "0660";
    "directory mask" = "0770";
  }) sharePaths;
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
      ifaces=$(${pkgs.gnused}/bin/sed -nE 's/^[[:space:]]*interfaces[[:space:]]*=[[:space:]]*(.*)$/\1/p' "$managed" | ${pkgs.coreutils}/bin/head -n1)
      use_managed=1
      for iface in $ifaces; do
        if [ "$iface" != "lo" ] && [ ! -e "/sys/class/net/$iface" ]; then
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

  networking.firewall.interfaces = lib.genAttrs cfg.samba.trustedInterfaces (_: {
    allowedTCPPorts = [ 445 ];
  });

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

        # Apply one-time Samba password created by homelab-install, then remove it.
        if [ -f /etc/homelab/samba-bootstrap.pass ]; then
          IFS= read -r smb_pass < /etc/homelab/samba-bootstrap.pass || smb_pass=""
          if [ -n "$smb_pass" ]; then
            cfg="$(${resolveSmbConfig})"
            printf '%s\n%s\n' "$smb_pass" "$smb_pass" | ${config.services.samba.package}/bin/smbpasswd -c "$cfg" -s -a ${admin}
          fi
          ${pkgs.coreutils}/bin/rm -f /etc/homelab/samba-bootstrap.pass
        fi
      ''
    );
  };
}
