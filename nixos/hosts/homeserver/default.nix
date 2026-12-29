{ lib, ... }:

let
  hardwareFile = ./hardware-configuration.nix;
in
{
  imports = [
    ../../modules
  ] ++ lib.optional (builtins.pathExists hardwareFile) hardwareFile;

  assertions = [
    {
      assertion = builtins.pathExists hardwareFile;
      message = "Generate hosts/homeserver/hardware-configuration.nix on the target machine before building the system.";
    }
  ];

  boot.loader.systemd-boot.enable = true;
  boot.loader.efi.canTouchEfiVariables = true;

  # Keep this at the initial installation version when upgrading Nixpkgs later.
  system.stateVersion = "26.11";
}
