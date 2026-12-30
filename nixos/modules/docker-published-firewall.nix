{ config, lib, pkgs, ... }:

let
  enabled = config.homestead.storage.enable && config.networking.firewall.enable;
  helper = pkgs.writeShellApplication {
    name = "homelab-docker-published-fw";
    runtimeInputs = [ pkgs.python3 config.virtualisation.docker.package pkgs.iptables ];
    text = ''
      exec python3 ${./docker-published-firewall.py} "$@"
    '';
  };
in
lib.mkIf enabled {
  # Same-bridge traffic to a published host port reaches docker-proxy through
  # INPUT. Docker's DNAT rules deliberately exclude the destination bridge.
  networking.firewall = {
    extraCommands = ''
      for cmd in iptables ip6tables; do
        "$cmd" -w -N homelab-docker-pub 2>/dev/null || true
        "$cmd" -w -C nixos-fw -j homelab-docker-pub 2>/dev/null || "$cmd" -w -A nixos-fw -j homelab-docker-pub
      done
    '';
    extraStopCommands = ''
      for cmd in iptables ip6tables; do
        "$cmd" -w -D nixos-fw -j homelab-docker-pub 2>/dev/null || true
        "$cmd" -w -F homelab-docker-pub 2>/dev/null || true
        "$cmd" -w -X homelab-docker-pub 2>/dev/null || true
      done
    '';
  };

  systemd.services.homelab-docker-published-fw = {
    description = "Allow Docker bridges to reach published host ports";
    wantedBy = [ "multi-user.target" "docker.service" ];
    requires = [ "docker.service" ];
    after = [ "docker.service" "firewall.service" ];
    bindsTo = [ "docker.service" ];
    serviceConfig = {
      Type = "simple";
      ExecStart = "${helper}/bin/homelab-docker-published-fw";
      ExecStopPost = "${helper}/bin/homelab-docker-published-fw --flush";
      Restart = "on-failure";
      RestartSec = "5s";
      NoNewPrivileges = true;
      PrivateTmp = true;
      ProtectHome = true;
      ProtectHostname = true;
      ProtectClock = true;
      ProtectKernelModules = true;
      ProtectKernelLogs = true;
      ProtectControlGroups = true;
      LockPersonality = true;
      RestrictRealtime = true;
      RestrictSUIDSGID = true;
      SystemCallArchitectures = "native";
    };
  };
}
