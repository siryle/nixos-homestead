{ ... }:

{
  imports = [
    ./options.nix
    ./base.nix
    ./net-fallback.nix
    ./storage.nix
    ./samba.nix
    ./containers.nix
    ./harbordesk.nix
    ./harbordesk-syshelper.nix
    ./data-backup.nix
    ./ups.nix
    ./snapraid.nix
    ./lecoo-ec-hwmon.nix
    ./maintenance.nix
  ];
}
