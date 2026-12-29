{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.dataBackup;
in
lib.mkIf (homestead.storage.enable && cfg.enable) {
  # Install restic and rclone globally so HarborDesk data-backup jobs, USB one-click
  # backups, and manual CLI recovery all work out of the box (and are cached in the ISO).
  environment.systemPackages = with pkgs; [
    restic
    rclone
  ];
}
