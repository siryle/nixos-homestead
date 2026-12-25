{ config, host, lib, pkgs, ... }:

let
  cfg = host.harbordesk;
  adminName = host.admin.name;
  harbordeskPkg = pkgs.callPackage ../packages/harbordesk { };
  dataPath = "${host.storage.mountPoint}/appdata/harbordesk";
  stateDir = "${dataPath}/syshelper";
  socketDir = "/run/harbordesk-syshelper";
  socketPath = "${socketDir}/helper.sock";
  ssd = host.ssdData or { enable = false; mountPoint = "/srv/data-ssd"; };

  protectPaths = lib.concatStringsSep "," (
    [ dataPath ] ++ lib.optional (host.storage.enable && ssd.enable) "${ssd.mountPoint}/docker"
  );
in
lib.mkIf (host.storage.enable && cfg.enable) {
  environment.systemPackages = with pkgs; [
    smartmontools
    gptfdisk
    mergerfs
    fuse3
  ];

  # Persistent root-owned state inside appdata so it backs up with HarborDesk data
  # while staying unmodifiable by the non-root HarborDesk service user.
  systemd.tmpfiles.rules = [
    "d ${stateDir} 0750 root root -"
    "d ${stateDir}/samba 0750 root root -"
    "d ${stateDir}/network-backup 0700 root root -"
    "d /srv/pools 0755 root root -"
    "d /mnt 0755 root root -"
  ];

  systemd.services.harbordesk-syshelper = {
    description = "HarborDesk restricted privileged host helper";
    wantedBy = [ "multi-user.target" "homelab-storage-ready.service" ];
    requires = [ "homelab-storage-ready.service" ];
    after = [ "local-fs.target" "NetworkManager.service" "homelab-storage-ready.service" ];
    bindsTo = [ "homelab-storage-ready.service" ];

    path = with pkgs; [
      config.services.samba.package
      networkmanager
      smartmontools
      gptfdisk
      util-linux
      e2fsprogs
      xfsprogs
      mergerfs
      fuse3
      iproute2
      systemd
      coreutils
      procps
    ];

    serviceConfig = {
      Type = "simple";
      User = "root";
      Group = "root";
      RuntimeDirectory = "harbordesk-syshelper";
      RuntimeDirectoryMode = "0750";
      ExecStart = lib.escapeShellArgs [
        "${harbordeskPkg}/bin/harbordesk-syshelper"
        "-socket" socketPath
        "-group" adminName
        "-state-dir" stateDir
        "-protect-paths" protectPaths
      ];
      Restart = "on-failure";
      RestartSec = "3s";
      UMask = "0027";
      PrivateTmp = true;
      ProtectHome = true;
      ProtectHostname = true;
      ProtectClock = true;
      ProtectKernelLogs = true;
      LockPersonality = true;
      RestrictRealtime = true;
      RestrictSUIDSGID = true;
      ProtectSystem = "strict";
      ReadWritePaths = [
        stateDir
        host.storage.mountPoint
        "-/srv/pools"
        "-/mnt"
        "-/etc/NetworkManager/system-connections"
        "-/var/lib/samba"
        "-/run/samba"
        "/run/harbordesk-syshelper"
      ];
    };
  };

  # Re-mount managed UUID ext4/xfs data disks recorded in storage.json (nofail).
  systemd.services.harbordesk-storage-mount = {
    description = "Mount HarborDesk managed UUID data disks";
    wantedBy = [ "multi-user.target" "homelab-storage-ready.service" ];
    requires = [ "homelab-storage-ready.service" ];
    after = [ "local-fs.target" "systemd-udev-settle.service" "homelab-storage-ready.service" ];
    before = [ "samba-smbd.service" "harbordesk.service" ];
    bindsTo = [ "homelab-storage-ready.service" ];

    path = with pkgs; [
      util-linux
      e2fsprogs
      xfsprogs
      mergerfs
      fuse3
      systemd
      coreutils
    ];

    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = lib.escapeShellArgs [
        "${harbordeskPkg}/bin/harbordesk-syshelper"
        "-state-dir" stateDir
        "-mount-all"
      ];
      # Baseline hardening; mount/mergerfs requires root and CAP_SYS_ADMIN so
      # ProtectSystem/PrivateDevices/CapabilityBoundingSet are intentionally omitted.
      ProtectHome = true;
      PrivateTmp = true;
      NoNewPrivileges = true;
    };
  };

  systemd.services.harbordesk = {
    environment.HARBORDESK_SYSHELPER_SOCKET = socketPath;
    # Ensure read-only network diagnostics (ip route, ss, ping) work natively.
    path = [
      pkgs.iproute2
      pkgs.iputils
    ];
  };
}
