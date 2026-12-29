{ host ? null, config, lib, ... }:

let
  inherit (lib) mkOption types;

  hasHost = host != null && builtins.isAttrs host;
  hasPath = path: hasHost && lib.hasAttrByPath path host;
  # Priority 900 beats module mkDefault (1000) so explicit settings.nix values
  # do not conflict with e.g. https-proxy.nix defaults, while remaining
  # overridable by explicit NixOS module definitions (priority 100).
  mapHost = path:
    lib.mkIf (hasPath path) (lib.mkOverride 900 (lib.getAttrFromPath path host));

  allowedSchema = {
    hostName = null;
    timeZone = null;
    admin = [
      "name"
      "uid"
      "gid"
      "allowPasswordAuth"
      "allowRootPasswordLogin"
      "authorizedKeys"
    ];
    network = [
      "mode"
      "interface"
      "address"
      "prefixLength"
      "gateway"
      "dns"
    ];
    storage = [
      "enable"
      "uuid"
      "fsType"
      "mountPoint"
    ];
    ssdData = [
      "enable"
      "uuid"
      "fsType"
      "mountPoint"
    ];
    samba = {
      enable = null;
      trustedInterfaces = null;
      shares = null;
      discovery = [
        "enable"
        "avahi"
        "wsdd"
      ];
      recycle = [
        "enable"
        "retentionDays"
        "dirName"
      ];
    };
    docker = [
      "autoAllowHostNetwork"
      "allowBridgeHostAccess"
    ];
    harbordesk = [
      "enable"
      "host"
      "port"
      "openFirewall"
      "enableFFmpeg"
      "flakeAttr"
      "cookieSecure"
      "trustedProxies"
      "dataDir"
      "defaultMounts"
    ];
    hardware = [
      "lecooEcHwmon"
    ];
    dataBackup = [
      "enable"
    ];
    ups = [
      "enable"
      "installClient"
      "mode"
      "upsName"
      "driver"
      "port"
      "host"
      "description"
      "username"
      "passwordFile"
    ];
    snapraid = [
      "enable"
      "parityFiles"
      "contentFiles"
      "dataDisks"
      "exclude"
      "deleteThreshold"
      "syncSchedule"
      "scrubEnable"
      "scrubSchedule"
      "scrubPercent"
      "scrubOlderThanDays"
    ];
    httpsProxy = {
      enable = null;
      domain = null;
      acmeEmail = null;
      internalTLS = null;
      openFirewall = null;
      extraConfig = null;
      ddns = [
        "enable"
        "protocol"
        "server"
        "zone"
        "username"
        "passwordFile"
        "interval"
        "usev4"
        "usev6"
      ];
    };
    maintenance = {
      gc = [
        "enable"
        "dates"
        "olderThan"
      ];
      optimise = [
        "enable"
        "dates"
      ];
      journald = [
        "enable"
        "maxUse"
        "maxFileSec"
      ];
      fstrim = [
        "enable"
        "interval"
      ];
      smartd = [
        "enable"
        "autodetect"
        "devices"
        "tempInfo"
        "tempCrit"
        "email"
      ];
      unitAlerts = [
        "enable"
        "units"
      ];
    };
  };

  collectUnknownKeys = prefix: schema: value:
    if !(builtins.isAttrs value) then
      [ ]
    else
      let
        allowed =
          if builtins.isList schema then schema
          else builtins.attrNames schema;
        actual = builtins.attrNames value;
        unknown = builtins.filter (k: !(builtins.elem k allowed)) actual;
        unknownPaths = map (k: if prefix == "" then k else "${prefix}.${k}") unknown;
        nestedUnknown =
          if builtins.isAttrs schema then
            lib.concatMap (k:
              if builtins.hasAttr k value && schema.${k} != null then
                collectUnknownKeys
                  (if prefix == "" then k else "${prefix}.${k}")
                  schema.${k}
                  value.${k}
              else
                [ ]
            ) (builtins.filter (k: builtins.elem k allowed) actual)
          else
            [ ];
      in
      unknownPaths ++ nestedUnknown;

  unknownHostKeys =
    if host == null then [ ]
    else collectUnknownKeys "" allowedSchema host;
in
{
  options.homestead = {
    hostName = mkOption {
      type = types.str;
      default = "homeserver";
      description = "System hostname.";
    };

    timeZone = mkOption {
      type = types.str;
      default = "Asia/Shanghai";
      description = "System time zone identifier.";
    };

    admin = {
      name = mkOption {
        type = types.str;
        default = "admin";
        description = "Primary administrator username for SSH, sudo, Samba, and HarborDesk.";
      };

      uid = mkOption {
        type = types.ints.positive;
        default = 1000;
        description = "UID for the primary administrator user.";
      };

      gid = mkOption {
        type = types.ints.positive;
        default = 1000;
        description = "GID for the primary administrator group.";
      };

      allowPasswordAuth = mkOption {
        type = types.bool;
        default = false;
        description = "Allow SSH password authentication for normal users.";
      };

      allowRootPasswordLogin = mkOption {
        type = types.bool;
        default = false;
        description = "Allow SSH password login as root (PermitRootLogin = yes).";
      };

      authorizedKeys = mkOption {
        type = types.listOf types.str;
        default = [ ];
        description = "SSH public keys authorized for the administrator user.";
      };
    };

    network = {
      mode = mkOption {
        type = types.enum [ "dhcp" "static" ];
        default = "dhcp";
        description = "LAN IPv4 configuration mode.";
      };

      interface = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Network interface name used when network.mode is \"static\".";
      };

      address = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Static IPv4 address.";
      };

      prefixLength = mkOption {
        type = types.nullOr types.int;
        default = null;
        description = "CIDR prefix length (1-32) for the static IPv4 address.";
      };

      gateway = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Default IPv4 gateway for static networking.";
      };

      dns = mkOption {
        type = types.listOf types.str;
        default = [ ];
        description = "List of IPv4 DNS server addresses for static networking.";
      };
    };

    storage = {
      enable = mkOption {
        type = types.bool;
        default = false;
        description = "Enable mounting and dependent services for the primary data disk.";
      };

      uuid = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Filesystem UUID of the primary data partition.";
      };

      fsType = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Filesystem type of the primary data partition (ext4, xfs, or btrfs).";
      };

      mountPoint = mkOption {
        type = types.str;
        default = "/srv/storage";
        description = "Mount point under /srv for the primary data disk.";
      };
    };

    ssdData = {
      enable = mkOption {
        type = types.bool;
        default = false;
        description = "Enable secondary SSD data partition for Docker data-root and HarborDesk files.";
      };

      uuid = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Filesystem UUID of the secondary SSD data partition.";
      };

      fsType = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Filesystem type of the secondary SSD data partition (ext4, xfs, or btrfs).";
      };

      mountPoint = mkOption {
        type = types.str;
        default = "/srv/data-ssd";
        description = "Mount point under /srv for the secondary SSD data partition.";
      };
    };

    samba = {
      enable = mkOption {
        type = types.bool;
        default = true;
        description = "Enable Samba SMB3 file sharing when primary storage is enabled.";
      };

      trustedInterfaces = mkOption {
        type = types.listOf types.str;
        default = [ ];
        description = "LAN network interfaces allowed to access Samba and HarborDesk.";
      };

      shares = mkOption {
        type = types.attrsOf types.str;
        default = { };
        description = "Map of SMB share names to relative directories under storage.mountPoint.";
      };

      discovery = {
        enable = mkOption {
          type = types.bool;
          default = true;
          description = "Enable LAN auto-discovery services (Avahi mDNS and samba-wsdd) when Samba is enabled.";
        };

        avahi = mkOption {
          type = types.bool;
          default = true;
          description = "Enable Avahi mDNS publishing for <hostName>.local, SMB, and HarborDesk on trustedInterfaces.";
        };

        wsdd = mkOption {
          type = types.bool;
          default = true;
          description = "Enable samba-wsdd (Web Services Dynamic Discovery) for Windows Network Explorer discovery on trustedInterfaces.";
        };
      };

      recycle = {
        enable = mkOption {
          type = types.bool;
          default = true;
          description = "Enable Samba vfs_recycle bin on all managed SMB shares with daily retention cleanup.";
        };

        retentionDays = mkOption {
          type = types.ints.positive;
          default = 30;
          description = "Delete recycled files older than this number of days during daily cleanup.";
        };

        dirName = mkOption {
          type = types.strMatching "^[A-Za-z0-9._-]+$";
          default = ".smb_recycle";
          description = "Directory name inside each SMB share used to store deleted files via vfs_recycle.";
        };
      };
    };

    docker = {
      autoAllowHostNetwork = mkOption {
        type = types.bool;
        default = true;
        description = "Automatically allow listening ports of Docker network_mode: host containers on trusted interfaces.";
      };

      allowBridgeHostAccess = mkOption {
        type = types.bool;
        default = true;
        description = "Automatically allow containers on Docker bridge networks to reach HarborDesk, Samba (when enabled), and host-network services.";
      };
    };

    harbordesk = {
      enable = mkOption {
        type = types.bool;
        default = true;
        description = "Enable the HarborDesk NAS workbench when primary storage is enabled.";
      };

      host = mkOption {
        type = types.str;
        default = "0.0.0.0";
        description = "Bind address for the HarborDesk HTTP server.";
      };

      port = mkOption {
        type = types.port;
        default = 80;
        description = "TCP listen port for the HarborDesk HTTP server.";
      };

      openFirewall = mkOption {
        type = types.bool;
        default = true;
        description = "Open harbordesk.port on samba.trustedInterfaces in the NixOS firewall.";
      };

      enableFFmpeg = mkOption {
        type = types.bool;
        default = true;
        description = "Include ffmpeg in HarborDesk's PATH for video thumbnail extraction.";
      };

      flakeAttr = mkOption {
        type = types.strMatching "^[A-Za-z0-9._-]+$";
        default = "homeserver";
        description = "Flake nixosConfigurations attribute name used by harbordesk-syshelper.";
      };

      cookieSecure = mkOption {
        type = types.bool;
        default = false;
        description = "Set the Secure flag on HarborDesk session cookies (enable when serving over HTTPS).";
      };

      trustedProxies = mkOption {
        type = types.str;
        default = "";
        description = "Comma-separated trusted reverse proxy IPs/CIDRs passed via HARBORDESK_TRUSTED_PROXIES.";
      };

      dataDir = mkOption {
        type = types.nullOr (types.strMatching "^/[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$");
        default = null;
        description = "Directory for HarborDesk database, config, syshelper state, and runtime queues. Defaults to <storage.mountPoint>/system/harbordesk.";
      };

      defaultMounts = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Default HARBORDESK_MOUNTS specification (comma-separated name:path:mode entries). When null, defaults to storage:<storage.mountPoint>:rw so the whole data disk works even without data/media/public subdirectories; FileShelf's search indexer automatically skips appdata, system, cache, backups, lost+found, @eaDir, $RECYCLE.BIN, syshelper, and dataDir, and SMB blocks exporting system/ and HarborDesk data directories.";
      };
    };

    hardware = {
      lecooEcHwmon = mkOption {
        type = types.bool;
        default = false;
        description = "Build and install the out-of-tree lecoo_ec_hwmon fan RPM driver.";
      };
    };

    dataBackup = {
      enable = mkOption {
        type = types.bool;
        default = true;
        description = "Install restic and rclone for HarborDesk encrypted data backups, cloud sync, and USB one-click backups.";
      };
    };

    ups = {
      enable = mkOption {
        type = types.bool;
        default = false;
        description = "Enable declarative NUT (Network UPS Tools) daemon and automatic power-loss shutdown.";
      };

      installClient = mkOption {
        type = types.bool;
        default = true;
        description = "Install NUT client utilities (upsc) so HarborDesk can monitor local or remote NUT UPS servers.";
      };

      mode = mkOption {
        type = types.enum [ "standalone" "netclient" ];
        default = "standalone";
        description = "NUT operation mode: standalone (USB/serial UPS attached locally) or netclient (remote NUT server).";
      };

      upsName = mkOption {
        type = types.strMatching "^[A-Za-z0-9._-]+$";
        default = "ups";
        description = "NUT UPS device identifier.";
      };

      driver = mkOption {
        type = types.str;
        default = "usbhid-ups";
        description = "NUT driver name when mode = \"standalone\" (e.g., usbhid-ups, nutdrv_qx, blazer_usb).";
      };

      port = mkOption {
        type = types.str;
        default = "auto";
        description = "NUT UPS port when mode = \"standalone\" (usually \"auto\" for USB).";
      };

      host = mkOption {
        type = types.str;
        default = "";
        description = "Remote NUT server host[:port] when mode = \"netclient\".";
      };

      description = mkOption {
        type = types.str;
        default = "Homestead UPS";
        description = "Human-readable UPS description for NUT.";
      };

      username = mkOption {
        type = types.str;
        default = "upsmon";
        description = "NUT upsmon username.";
      };

      passwordFile = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Path to a runtime file containing the NUT upsmon password (required when ups.enable = true).";
      };
    };

    snapraid = {
      enable = mkOption {
        type = types.bool;
        default = false;
        description = "Enable declarative SnapRAID parity protection across data disks.";
      };

      parityFiles = mkOption {
        type = types.listOf types.str;
        default = [ ];
        description = "Parity file paths on dedicated parity disk(s), e.g. [ \"/mnt/parity/snapraid.parity\" ].";
      };

      contentFiles = mkOption {
        type = types.listOf types.str;
        default = [ ];
        description = "SnapRAID content database paths (at least 2 on different disks recommended).";
      };

      dataDisks = mkOption {
        type = types.attrsOf types.str;
        default = { };
        description = "Map of SnapRAID data disk IDs to mount directories, e.g. { d1 = \"/srv/storage\"; }.";
      };

      exclude = mkOption {
        type = types.listOf types.str;
        default = [ "*.unrecoverable" "/tmp/" "/lost+found/" ".smb_recycle/" ".fileshelf_trash/" "/system/harbordesk/" ];
        description = "Patterns excluded from SnapRAID sync and scrub.";
      };

      deleteThreshold = mkOption {
        type = types.ints.unsigned;
        default = 50;
        description = "Abort automatic snapraid sync when deleted file count exceeds this threshold (0 disables the guard).";
      };

      syncSchedule = mkOption {
        type = types.str;
        default = "daily";
        description = "Systemd OnCalendar schedule for snapraid sync.";
      };

      scrubEnable = mkOption {
        type = types.bool;
        default = true;
        description = "Enable periodic SnapRAID scrub to detect silent bit-rot.";
      };

      scrubSchedule = mkOption {
        type = types.str;
        default = "weekly";
        description = "Systemd OnCalendar schedule for snapraid scrub.";
      };

      scrubPercent = mkOption {
        type = types.ints.between 1 100;
        default = 8;
        description = "Percentage of array to scrub per run.";
      };

      scrubOlderThanDays = mkOption {
        type = types.ints.between 0 365;
        default = 10;
        description = "Only scrub blocks older than this many days.";
      };
    };

    httpsProxy = {
      enable = mkOption {
        type = types.bool;
        default = false;
        description = "Enable built-in Caddy HTTPS reverse proxy in front of HarborDesk.";
      };

      domain = mkOption {
        type = types.str;
        default = "";
        description = "Domain name served by Caddy (e.g. nas.example.com).";
      };

      acmeEmail = mkOption {
        type = types.str;
        default = "";
        description = "Optional contact email for ACME certificate issuance.";
      };

      internalTLS = mkOption {
        type = types.bool;
        default = false;
        description = "Use Caddy internal CA certificate instead of public ACME (suitable for LAN-only domains).";
      };

      openFirewall = mkOption {
        type = types.bool;
        default = false;
        description = "Open TCP ports 80 and 443 on the firewall.";
      };

      extraConfig = mkOption {
        type = types.lines;
        default = "";
        description = "Additional Caddyfile directives inside the virtualHost block.";
      };

      ddns = {
        enable = mkOption {
          type = types.bool;
          default = false;
          description = "Enable ddclient dynamic DNS updates for httpsProxy.domain.";
        };

        protocol = mkOption {
          type = types.str;
          default = "cloudflare";
          description = "ddclient protocol (e.g. cloudflare, duckdns, namecheap).";
        };

        server = mkOption {
          type = types.str;
          default = "";
          description = "Optional ddclient server hostname override.";
        };

        zone = mkOption {
          type = types.str;
          default = "";
          description = "Optional DNS zone name (required by some ddclient protocols such as Cloudflare API v4 for subdomains).";
        };

        username = mkOption {
          type = types.str;
          default = "";
          description = "ddclient username (for Cloudflare API token use \"token\").";
        };

        passwordFile = mkOption {
          type = types.nullOr types.str;
          default = null;
          description = "Runtime file containing the DDNS password or API token.";
        };

        interval = mkOption {
          type = types.str;
          default = "5min";
          description = "ddclient check interval.";
        };

        usev4 = mkOption {
          type = types.str;
          default = "webv4, webv4=ipify-ipv4";
          description = "ddclient IPv4 discovery method.";
        };

        usev6 = mkOption {
          type = types.str;
          default = "disabled";
          description = "ddclient IPv6 discovery method.";
        };
      };
    };

    maintenance = {
      gc = {
        enable = mkOption {
          type = types.bool;
          default = true;
          description = "Enable automatic Nix garbage collection.";
        };

        dates = mkOption {
          type = types.str;
          default = "weekly";
          description = "Systemd calendar schedule for automatic Nix garbage collection.";
        };

        olderThan = mkOption {
          type = types.str;
          default = "30d";
          description = "Delete Nix store paths and generations older than this duration.";
        };
      };

      optimise = {
        enable = mkOption {
          type = types.bool;
          default = true;
          description = "Enable automatic Nix store hard-link deduplication.";
        };

        dates = mkOption {
          type = types.str;
          default = "weekly";
          description = "Systemd calendar schedule for automatic Nix store optimisation.";
        };
      };

      journald = {
        enable = mkOption {
          type = types.bool;
          default = true;
          description = "Apply journald retention limits.";
        };

        maxUse = mkOption {
          type = types.str;
          default = "1G";
          description = "Maximum disk space journald may use (SystemMaxUse).";
        };

        maxFileSec = mkOption {
          type = types.str;
          default = "1month";
          description = "Maximum time to store entries in a single journal file (MaxFileSec).";
        };
      };

      fstrim = {
        enable = mkOption {
          type = types.bool;
          default = true;
          description = "Enable periodic SSD TRIM via fstrim.timer.";
        };

        interval = mkOption {
          type = types.str;
          default = "weekly";
          description = "Systemd calendar interval for fstrim.timer.";
        };
      };

      smartd = {
        enable = mkOption {
          type = types.bool;
          default = true;
          description = "Enable smartd disk health monitoring.";
        };

        autodetect = mkOption {
          type = types.bool;
          default = true;
          description = "Automatically detect and monitor SMART-capable drives (DEVICESCAN).";
        };

        devices = mkOption {
          type = types.listOf types.attrs;
          default = [ ];
          description = "Explicit device entries passed to services.smartd.devices.";
        };

        tempInfo = mkOption {
          type = types.int;
          default = 48;
          description = "Drive temperature warning threshold in degrees Celsius (-W info).";
        };

        tempCrit = mkOption {
          type = types.int;
          default = 55;
          description = "Drive temperature critical threshold in degrees Celsius (-W crit).";
        };

        email = mkOption {
          type = types.str;
          default = "";
          description = "Optional email recipient for smartd mail notifications (empty disables mail).";
        };
      };

      unitAlerts = {
        enable = mkOption {
          type = types.bool;
          default = true;
          description = "Enqueue HarborDesk alert-queue notifications when watched systemd services fail (OnFailure).";
        };

        units = mkOption {
          type = types.listOf types.str;
          default = [
            "docker.service"
            "samba-smbd.service"
            "smartd.service"
            "homelab-storage-ready.service"
            "homelab-data-ssd-ready.service"
            "homelab-docker-host-fw.service"
            "homelab-docker-published-fw.service"
            "homelab-smb-recycle-cleanup.service"
            "nix-gc.service"
            "nix-optimise.service"
            "fstrim.service"
            "harbordesk-storage-mount.service"
            "harbordesk-syshelper.service"
            "harbordesk.service"
            "caddy.service"
            "ddclient.service"
            "harbordesk-snapraid-sync.service"
            "harbordesk-snapraid-scrub.service"
            "nut-monitor.service"
            "nut-server.service"
          ];
          description = "Systemd unit names to attach harbordesk-unit-alert@%n.service to via unitConfig.OnFailure (built-in conditional guards apply to the standard Homestead services so disabled units are never created as stubs).";
        };
      };
    };
  };

  config = {
    # Shared alert-queue group declared unconditionally so producer modules
    # (ups, snapraid, maintenance) remain valid even when HarborDesk is disabled.
    users.groups.harbordesk-alert = { };
    systemd.tmpfiles.rules = lib.mkIf (
      config.homestead.harbordesk.enable
      || config.homestead.ups.enable
      || config.homestead.snapraid.enable
      || config.homestead.maintenance.smartd.enable
      || config.homestead.maintenance.unitAlerts.enable
    ) [
      "d /var/lib/harbordesk-alerts 2770 ${config.homestead.admin.name} harbordesk-alert -"
    ];

    assertions = lib.optionals (host != null) [
      {
        assertion = builtins.isAttrs host;
        message = "specialArgs.host (settings.nix) must be an attribute set.";
      }
      {
        assertion = unknownHostKeys == [ ];
        message = "Unknown key(s) in host settings (settings.nix): ${lib.concatStringsSep ", " unknownHostKeys}. Check options.homestead in nixos/modules/options.nix for supported fields.";
      }
    ] ++ [
      {
        assertion =
          config.homestead.harbordesk.dataDir == null
          || !(lib.any (seg: seg == "." || seg == "..") (lib.splitString "/" config.homestead.harbordesk.dataDir));
        message = "homestead.harbordesk.dataDir must not contain '.' or '..' path segments.";
      }
      {
        assertion =
          config.homestead.samba.recycle.dirName != "."
          && config.homestead.samba.recycle.dirName != "..";
        message = "homestead.samba.recycle.dirName must not be '.' or '..'.";
      }
    ] ++ lib.optionals config.homestead.maintenance.smartd.enable [
      {
        assertion = config.homestead.maintenance.smartd.tempInfo < config.homestead.maintenance.smartd.tempCrit;
        message = "homestead.maintenance.smartd.tempInfo must be strictly less than tempCrit.";
      }
      {
        assertion = config.homestead.maintenance.smartd.autodetect || config.homestead.maintenance.smartd.devices != [ ];
        message = "Set homestead.maintenance.smartd.autodetect = true or configure homestead.maintenance.smartd.devices when smartd is enabled.";
      }
    ];

    # Backwards-compatible shim mapping legacy specialArgs.host (settings.nix)
    # into typed options.homestead.* at priority 900 so explicit NixOS module
    # settings always win.
    homestead = {
      hostName = mapHost [ "hostName" ];
      timeZone = mapHost [ "timeZone" ];

      admin = {
        name = mapHost [ "admin" "name" ];
        uid = mapHost [ "admin" "uid" ];
        gid = mapHost [ "admin" "gid" ];
        allowPasswordAuth = mapHost [ "admin" "allowPasswordAuth" ];
        allowRootPasswordLogin = mapHost [ "admin" "allowRootPasswordLogin" ];
        authorizedKeys = mapHost [ "admin" "authorizedKeys" ];
      };

      network = {
        mode = mapHost [ "network" "mode" ];
        interface = mapHost [ "network" "interface" ];
        address = mapHost [ "network" "address" ];
        prefixLength = mapHost [ "network" "prefixLength" ];
        gateway = mapHost [ "network" "gateway" ];
        dns = mapHost [ "network" "dns" ];
      };

      storage = {
        enable = mapHost [ "storage" "enable" ];
        uuid = mapHost [ "storage" "uuid" ];
        fsType = mapHost [ "storage" "fsType" ];
        mountPoint = mapHost [ "storage" "mountPoint" ];
      };

      ssdData = {
        enable = mapHost [ "ssdData" "enable" ];
        uuid = mapHost [ "ssdData" "uuid" ];
        fsType = mapHost [ "ssdData" "fsType" ];
        mountPoint = mapHost [ "ssdData" "mountPoint" ];
      };

      samba = {
        enable = mapHost [ "samba" "enable" ];
        trustedInterfaces = mapHost [ "samba" "trustedInterfaces" ];
        shares = mapHost [ "samba" "shares" ];
        discovery = {
          enable = mapHost [ "samba" "discovery" "enable" ];
          avahi = mapHost [ "samba" "discovery" "avahi" ];
          wsdd = mapHost [ "samba" "discovery" "wsdd" ];
        };
        recycle = {
          enable = mapHost [ "samba" "recycle" "enable" ];
          retentionDays = mapHost [ "samba" "recycle" "retentionDays" ];
          dirName = mapHost [ "samba" "recycle" "dirName" ];
        };
      };

      docker = {
        autoAllowHostNetwork = mapHost [ "docker" "autoAllowHostNetwork" ];
        allowBridgeHostAccess = mapHost [ "docker" "allowBridgeHostAccess" ];
      };

      harbordesk = {
        enable = mapHost [ "harbordesk" "enable" ];
        host = mapHost [ "harbordesk" "host" ];
        port = mapHost [ "harbordesk" "port" ];
        openFirewall = mapHost [ "harbordesk" "openFirewall" ];
        enableFFmpeg = mapHost [ "harbordesk" "enableFFmpeg" ];
        flakeAttr = mapHost [ "harbordesk" "flakeAttr" ];
        cookieSecure = mapHost [ "harbordesk" "cookieSecure" ];
        trustedProxies = mapHost [ "harbordesk" "trustedProxies" ];
        dataDir = mapHost [ "harbordesk" "dataDir" ];
        defaultMounts = mapHost [ "harbordesk" "defaultMounts" ];
      };

      hardware = {
        lecooEcHwmon = mapHost [ "hardware" "lecooEcHwmon" ];
      };

      dataBackup = {
        enable = mapHost [ "dataBackup" "enable" ];
      };

      ups = {
        enable = mapHost [ "ups" "enable" ];
        installClient = mapHost [ "ups" "installClient" ];
        mode = mapHost [ "ups" "mode" ];
        upsName = mapHost [ "ups" "upsName" ];
        driver = mapHost [ "ups" "driver" ];
        port = mapHost [ "ups" "port" ];
        host = mapHost [ "ups" "host" ];
        description = mapHost [ "ups" "description" ];
        username = mapHost [ "ups" "username" ];
        passwordFile = mapHost [ "ups" "passwordFile" ];
      };

      snapraid = {
        enable = mapHost [ "snapraid" "enable" ];
        parityFiles = mapHost [ "snapraid" "parityFiles" ];
        contentFiles = mapHost [ "snapraid" "contentFiles" ];
        dataDisks = mapHost [ "snapraid" "dataDisks" ];
        exclude = mapHost [ "snapraid" "exclude" ];
        deleteThreshold = mapHost [ "snapraid" "deleteThreshold" ];
        syncSchedule = mapHost [ "snapraid" "syncSchedule" ];
        scrubEnable = mapHost [ "snapraid" "scrubEnable" ];
        scrubSchedule = mapHost [ "snapraid" "scrubSchedule" ];
        scrubPercent = mapHost [ "snapraid" "scrubPercent" ];
        scrubOlderThanDays = mapHost [ "snapraid" "scrubOlderThanDays" ];
      };

      httpsProxy = {
        enable = mapHost [ "httpsProxy" "enable" ];
        domain = mapHost [ "httpsProxy" "domain" ];
        acmeEmail = mapHost [ "httpsProxy" "acmeEmail" ];
        internalTLS = mapHost [ "httpsProxy" "internalTLS" ];
        openFirewall = mapHost [ "httpsProxy" "openFirewall" ];
        extraConfig = mapHost [ "httpsProxy" "extraConfig" ];
        ddns = {
          enable = mapHost [ "httpsProxy" "ddns" "enable" ];
          protocol = mapHost [ "httpsProxy" "ddns" "protocol" ];
          server = mapHost [ "httpsProxy" "ddns" "server" ];
          zone = mapHost [ "httpsProxy" "ddns" "zone" ];
          username = mapHost [ "httpsProxy" "ddns" "username" ];
          passwordFile = mapHost [ "httpsProxy" "ddns" "passwordFile" ];
          interval = mapHost [ "httpsProxy" "ddns" "interval" ];
          usev4 = mapHost [ "httpsProxy" "ddns" "usev4" ];
          usev6 = mapHost [ "httpsProxy" "ddns" "usev6" ];
        };
      };

      maintenance = {
        gc = {
          enable = mapHost [ "maintenance" "gc" "enable" ];
          dates = mapHost [ "maintenance" "gc" "dates" ];
          olderThan = mapHost [ "maintenance" "gc" "olderThan" ];
        };
        optimise = {
          enable = mapHost [ "maintenance" "optimise" "enable" ];
          dates = mapHost [ "maintenance" "optimise" "dates" ];
        };
        journald = {
          enable = mapHost [ "maintenance" "journald" "enable" ];
          maxUse = mapHost [ "maintenance" "journald" "maxUse" ];
          maxFileSec = mapHost [ "maintenance" "journald" "maxFileSec" ];
        };
        fstrim = {
          enable = mapHost [ "maintenance" "fstrim" "enable" ];
          interval = mapHost [ "maintenance" "fstrim" "interval" ];
        };
        smartd = {
          enable = mapHost [ "maintenance" "smartd" "enable" ];
          autodetect = mapHost [ "maintenance" "smartd" "autodetect" ];
          devices = mapHost [ "maintenance" "smartd" "devices" ];
          tempInfo = mapHost [ "maintenance" "smartd" "tempInfo" ];
          tempCrit = mapHost [ "maintenance" "smartd" "tempCrit" ];
          email = mapHost [ "maintenance" "smartd" "email" ];
        };
        unitAlerts = {
          enable = mapHost [ "maintenance" "unitAlerts" "enable" ];
          units = mapHost [ "maintenance" "unitAlerts" "units" ];
        };
      };
    };
  };
}
