{ lib, modulesPath, nixpkgs, pkgs, projectSrc, ... }:

let
  homelabInstall = pkgs.writeShellApplication {
    name = "homelab-install";
    runtimeInputs = with pkgs; [
      bash
      coreutils
      ntfs3g
      exfatprogs
      btrfs-progs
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
      unzip
      harbordeskPkg
      xfsprogs
    ];
    text = builtins.readFile ./homelab-install.sh;
  };

  harbordeskPkg = pkgs.callPackage ../packages/harbordesk { };

  # Exclude host-specific production config and local build artifacts from the generic ISO template.
  templateSrc =
    let
      root = toString projectSrc;
      excludedTop = [ ".git" "node_modules" "result" "bin" "data" "coverage" ];
    in
    builtins.path {
      name = "nixos-homestead-template";
      path = root;
      filter = path: _type:
        let
          rel = lib.removePrefix (root + "/") path;
          base = baseNameOf path;
        in
        rel != "hosts/homeserver-prod"
        && !(lib.hasPrefix "hosts/homeserver-prod/" rel)
        && !(builtins.elem base excludedTop)
        && rel != "packages/harbordesk/src/internal/webui/dist"
        && !(lib.hasPrefix "packages/harbordesk/src/internal/webui/dist/" rel);
    };

  # Reference homeserver system closure baked into the ISO so nixos-install works offline.
  baseHost = import ../hosts/homeserver/settings.nix;
  refHost = lib.recursiveUpdate baseHost {
    storage = {
      enable = true;
      uuid = "1b56c28a-d39c-4677-847d-6d77b1c22979";
      fsType = "xfs";
    };
    ssdData = {
      enable = true;
      uuid = "00000000-0000-4000-8000-000000000000";
      fsType = "xfs";
    };
    samba = {
      trustedInterfaces = [ "eth0" ];
    };
    network = {
      mode = "static";
      interface = "eth0";
      address = "10.10.10.10";
      prefixLength = 24;
      gateway = "10.10.10.254";
      dns = [ "10.10.10.254" ];
    };
  };

  refHardware = { modulesPath, ... }: {
    imports = [ "${modulesPath}/installer/scan/not-detected.nix" ];
    boot.initrd.availableKernelModules = [ "nvme" "xhci_pci" "ahci" "usb_storage" "sd_mod" ];
    hardware.cpu.amd.updateMicrocode = true;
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
      ../modules
    ];
  };
in
{
  imports = [
    "${modulesPath}/installer/cd-dvd/installation-cd-minimal.nix"
  ];

  nix.settings.experimental-features = [ "nix-command" "flakes" ];
  boot.supportedFilesystems = [ "xfs" "ext4" "btrfs" "vfat" ];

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
    "nixos/nixos-homestead-template".source = templateSrc;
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
    btrfs-progs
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
      echo "1. Install NixOS Homestead    2. Recover existing NAS"
      read -r -p "Choose [1/2, default 1]: " hd_mode
      if [ "$hd_mode" = 2 ]; then
        while true; do
          read -r -p "Trusted backup ZIP (absolute path on mounted USB, empty to cancel): " hd_zip
          [ -z "$hd_zip" ] && break
          if [ -f "$hd_zip" ]; then
            sudo homelab-install --recover "$hd_zip" && break || echo "Recovery stopped. Check the error above."
          else
            echo "File not found: $hd_zip"
          fi
        done
      else
        sudo homelab-install || echo "[homelab-install] Exited. Run 'sudo homelab-install' to retry."
      fi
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
