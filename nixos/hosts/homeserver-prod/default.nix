{ ... }:

{
  imports = [
    ./hardware-configuration.nix
    ../../modules/base.nix
    ../../modules/net-fallback.nix
    ../../modules/storage.nix
    ../../modules/samba.nix
    ../../modules/containers.nix
    ../../modules/harbordesk.nix
    ../../modules/harbordesk-syshelper.nix
    ../../modules/lecoo-ec-hwmon.nix
  ];

  boot.loader.systemd-boot.enable = true;
  boot.loader.efi.canTouchEfiVariables = true;

  # Keep this at the initial installation version when upgrading Nixpkgs later.
  system.stateVersion = "26.11";
}
