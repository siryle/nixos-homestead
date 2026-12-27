{ config, lib, pkgs, ... }:

let
  enabled = config.homestead.hardware.lecooEcHwmon;
  kernel = config.boot.kernelPackages.kernel;

  lecooEcHwmon = pkgs.stdenv.mkDerivation {
    pname = "lecoo-ec-hwmon";
    version = "0.2.0";

    dontUnpack = true;
    nativeBuildInputs = kernel.moduleBuildDependencies;

    buildPhase = ''
      runHook preBuild
      cp ${./lecoo-ec-hwmon.c} lecoo_ec_hwmon.c
      printf 'obj-m += lecoo_ec_hwmon.o\n' > Makefile
      make -C ${kernel.dev}/lib/modules/${kernel.modDirVersion}/build \
        M="$PWD" \
        modules
      runHook postBuild
    '';

    installPhase = ''
      runHook preInstall
      install -Dm644 lecoo_ec_hwmon.ko "$out/lib/modules/${kernel.modDirVersion}/extra/lecoo_ec_hwmon.ko"
      # NixOS 26.11 aggregateModules expects a per-module .ko.cer file for external modules.
      touch "$out/lib/modules/${kernel.modDirVersion}/extra/lecoo_ec_hwmon.ko.cer"
      runHook postInstall
    '';

    meta = {
      description = "Read-only fan RPM hwmon kernel module for Lecoo MINI PRO-AHP";
      platforms = [ "x86_64-linux" ];
    };
  };
in
lib.mkIf enabled {
  boot.extraModulePackages = [ lecooEcHwmon ];
  # DMI modalias auto-loads lecoo_ec_hwmon only on Lecoo MINI PRO-AHP hosts.
  # On non-matching hardware (e.g. validation VMs), init returns -ENODEV.
  boot.kernelModules = [ ];
}
