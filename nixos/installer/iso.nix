{ lib, modulesPath, nixpkgs, pkgs, projectSrc, ... }:

let
  homelabInstall = pkgs.writeShellApplication {
    name = "homelab-install";
    runtimeInputs = with pkgs; [
      bash
      coreutils
      dosfstools
      e2fsprogs
      gawk
      gnugrep
      gnused
      gptfdisk
      iproute2
      jq
      nixos-install-tools
      parted
      util-linux
      xfsprogs
    ];
    text = builtins.readFile ./homelab-install.sh;
  };

  harbordeskPkg = pkgs.callPackage ../packages/harbordesk { };

  # Reference homeserver system closure baked into the ISO so nixos-install works offline.
  refHost = {
    hostName = "homeserver";
    timeZone = "Asia/Shanghai";
    admin = {
      name = "admin";
      uid = 1000;
      gid = 1000;
      allowPasswordAuth = true;
      authorizedKeys = [ ];
    };
    network = {
      mode = "dhcp";
      interface = null;
      address = null;
      prefixLength = null;
      gateway = null;
      dns = [ ];
    };
    storage = {
      enable = true;
      uuid = "1b56c28a-d39c-4677-847d-6d77b1c22979";
      fsType = "xfs";
      mountPoint = "/srv/storage";
    };
    ssdData = {
      enable = true;
      uuid = "00000000-0000-4000-8000-000000000000";
      fsType = "xfs";
      mountPoint = "/srv/data-ssd";
    };
    samba = {
      enable = true;
      trustedInterfaces = [ "eth0" ];
      shares = {
        data = "data";
        media = "media";
        public = "public";
      };
    };
    harbordesk = {
      enable = true;
      host = "0.0.0.0";
      port = 80;
      openFirewall = true;
      enableFFmpeg = true;
    };
  };

  refHardware = { modulesPath, ... }: {
    imports = [ "${modulesPath}/installer/scan/not-detected.nix" ];
    boot.initrd.availableKernelModules = [ "nvme" "xhci_pci" "ahci" "usb_storage" "sd_mod" ];
    fileSystems."/" = { device = "/dev/disk/by-label/NIXOS_ROOT"; fsType = "ext4"; };
    fileSystems."/boot" = { device = "/dev/disk/by-label/NIXOS_EFI"; fsType = "vfat"; };
    swapDevices = [ { device = "/dev/disk/by-label/NIXOS_SWAP"; } ];
    boot.loader.systemd-boot.enable = true;
    boot.loader.efi.canTouchEfiVariables = true;
    system.stateVersion = "26.11";
  };

  refSystem = nixpkgs.lib.nixosSystem {
    system = "x86_64-linux";
    specialArgs = { host = refHost; };
    modules = [
      refHardware
      ../modules/base.nix
      ../modules/net-fallback.nix
      ../modules/storage.nix
      ../modules/samba.nix
      ../modules/containers.nix
      ../modules/harbordesk.nix
      ../modules/harbordesk-syshelper.nix
      ../modules/lecoo-ec-hwmon.nix
    ];
  };
in
{
  imports = [
    "${modulesPath}/installer/cd-dvd/installation-cd-minimal.nix"
  ];

  nix.settings.experimental-features = [ "nix-command" "flakes" ];
  boot.supportedFilesystems = [ "xfs" "ext4" "vfat" ];

  image.baseName = lib.mkForce "nixos-homestead-installer-26.11-x86_64";

  isoImage = {
    volumeID = "NIXOS_HOMESTEAD_26_11";
    squashfsCompression = "zstd -Xcompression-level 6";
    storeContents = [
      refSystem.config.system.build.toplevel
      nixpkgs
    ];
  };

  environment.etc = {
    "nixos/nixos-homestead-template".source = projectSrc;
    "nixos/nixpkgs-offline".source = nixpkgs;
    "nixos/nixpkgs-offline-path".text = "${nixpkgs}\n";
  };

  # Bundle build-time helpers needed for offline nixos-install reconfiguration
  # (generating hardware-specific etc/units/initrd/smb.conf/sshd/wrappers checks).
  system.extraDependencies = with pkgs; [
    stdenvNoCC
    bash
    coreutils
    findutils
    gnugrep
    gnused
    gawk
    jq
    perl
    lndir
    libxslt
    texinfo
    desktop-file-utils
    envsubst
    getconf
    diffutils
    libcap-text-verifier
    shellcheck-minimal
    nukeReferences
    cpio
    kmod
    kmod.dev
    makeWrapper
    dieHook
    zstd
    xz
    findXMLCatalogs
    nixos-install-tools
    refSystem.config.boot.kernelPackages.kernel.modules
  ];

  environment.systemPackages = with pkgs; [
    homelabInstall
    harbordeskPkg
    parted
    xfsprogs
    dosfstools
    e2fsprogs
    gptfdisk
    jq
    git
    vim
    pciutils
    usbutils
  ];

  # Auto-launch the interactive installer once on tty1 after boot.
  # Keeps the YES wipe confirmation and interactive password prompts for safety.
  programs.bash.loginShellInit = lib.mkAfter ''
    if [ "$(tty 2>/dev/null || true)" = "/dev/tty1" ] && [ ! -e "/tmp/homelab-install-started-$UID" ]; then
      touch "/tmp/homelab-install-started-$UID"
      sudo homelab-install || echo "[homelab-install] Exited. Run 'sudo homelab-install' to retry."
    fi
  '';

  services.getty.helpLine = lib.mkAfter ''

    === NixOS Homestead Offline Installer ===
    The installer launches automatically on tty1 (requires YES before wiping).
    To run manually or preview:
      sudo homelab-install
      sudo homelab-install --dry-run
  '';

  system.stateVersion = "26.11";
}
