{ config, lib, pkgs, utils, ... }:

let
  cfg = config.homestead;
  ssd = cfg.ssdData;
  ssdEnabled = cfg.storage.enable && ssd.enable;

  mkStorageConfig = { label, spec, readyUnit, noSuid ? true }:
    let
      uuid = lib.toLower (if spec.uuid == null then "" else spec.uuid);
      fsType = if spec.fsType == null then "auto" else spec.fsType;
      device = "/dev/disk/by-uuid/${uuid}";
      mountUnit = "${utils.escapeSystemdPath spec.mountPoint}.mount";
    in
    {
      assertions = [
        {
          assertion = uuid != "" && builtins.match "[a-f0-9-]+" uuid != null;
          message = "Set ${label}.uuid to the actual data partition UUID before enabling ${label}.";
        }
        {
          assertion = builtins.elem fsType [ "ext4" "xfs" "btrfs" ];
          message = "Set ${label}.fsType to the existing Linux filesystem: ext4, xfs or btrfs. This configuration does not format disks.";
        }
        {
          assertion = builtins.match "/srv/[A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*" spec.mountPoint != null;
          message = "Use a dedicated mount point under /srv for ${label}, without trailing slashes or parent-directory components.";
        }
        {
          assertion = (config.fileSystems."/".device or null) != device;
          message = "The ${label} partition must not be the root filesystem.";
        }
      ];

      fileSystems.${spec.mountPoint} = {
        inherit device fsType;
        options = [
          "nofail"
          "nodev"
        ] ++ lib.optional noSuid "nosuid" ++ [
          "x-systemd.device-timeout=10s"
          "x-systemd.device-bound"
        ];
      };

      # Auto-mount and run the UUID guard when the configured partition is inserted later.
      # Use ACTION=="add" (not "change") to avoid spurious udevadm trigger change events restarting writers.
      services.udev.extraRules = ''
        ACTION=="add", SUBSYSTEM=="block", ENV{ID_FS_UUID}=="${uuid}", TAG+="systemd", ENV{SYSTEMD_WANTS}+="${mountUnit} ${readyUnit}.service"
      '';

      # A failed/skipped directory check must not let dependent writers start.
      systemd.services.${readyUnit} = {
        description = "Verify the ${label} filesystem before starting writers";
        requires = [ mountUnit ];
        after = [ mountUnit ];
        bindsTo = [ mountUnit ];
        serviceConfig = {
          Type = "oneshot";
          RemainAfterExit = true;
        };
        script = ''
          ${pkgs.util-linux}/bin/mountpoint --quiet -- ${lib.escapeShellArg spec.mountPoint}
          actual_uuid="$(${pkgs.util-linux}/bin/findmnt --noheadings --raw --mountpoint ${lib.escapeShellArg spec.mountPoint} --output UUID)"
          if [ "$actual_uuid" != ${lib.escapeShellArg uuid} ]; then
            echo "The mounted ${label} filesystem does not have the configured UUID." >&2
            exit 1
          fi
        '';
      };
    };

  primaryCfg = mkStorageConfig {
    label = "storage";
    spec = cfg.storage;
    readyUnit = "homelab-storage-ready";
  };

  ssdCfg = mkStorageConfig {
    label = "ssdData";
    spec = ssd;
    readyUnit = "homelab-data-ssd-ready";
    # Docker data-root lives on ssdData; container builds/helpers may need setuid.
    noSuid = false;
  };
in
lib.mkMerge [
  (lib.mkIf cfg.storage.enable primaryCfg)
  (lib.mkIf ssdEnabled (lib.mkMerge [
    ssdCfg
    {
      assertions = [
        {
          assertion = ssd.mountPoint != cfg.storage.mountPoint;
          message = "ssdData.mountPoint must differ from storage.mountPoint.";
        }
        {
          assertion = lib.toLower (if ssd.uuid == null then "" else ssd.uuid) != lib.toLower (if cfg.storage.uuid == null then "" else cfg.storage.uuid);
          message = "ssdData.uuid must differ from storage.uuid.";
        }
      ];
    }
  ]))
]
