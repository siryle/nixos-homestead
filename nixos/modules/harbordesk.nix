{ config, host, lib, pkgs, ... }:

let
  cfg = host.harbordesk;
  openFirewall = cfg.openFirewall or false;
  trustedInterfaces = host.samba.trustedInterfaces or [ ];
  firewallPorts = [ cfg.port ];
  probeHost =
    if cfg.host == "0.0.0.0" then "127.0.0.1"
    else if cfg.host == "::" then "::1"
    else cfg.host;

  ssd = host.ssdData or { enable = false; mountPoint = "/srv/data-ssd"; };
  ssdEnabled = host.storage.enable && ssd.enable;

  dataPath = "${host.storage.mountPoint}/appdata/harbordesk";
  mountsPath = "${dataPath}/mounts";
  stacksPath = "${host.storage.mountPoint}/stacks";
  ssdFilesPath = "${ssd.mountPoint}/files";
  harbordeskPkg = pkgs.callPackage ../packages/harbordesk { };

  dirsToPrepare = [ dataPath mountsPath stacksPath ]
    ++ lib.optional ssdEnabled ssdFilesPath;

  serviceDeps = [ "docker.service" "homelab-storage-ready.service" ]
    ++ lib.optional ssdEnabled "homelab-data-ssd-ready.service";

  adminName = host.admin.name;

  # Only create missing directories on mounted data disks; never chown existing trees.
  prepareDirs = pkgs.writeShellScript "harbordesk-prepare-dirs" ''
    set -eu
    for directory in ${lib.concatMapStringsSep " " lib.escapeShellArg dirsToPrepare}; do
      if [ ! -d "$directory" ]; then
        ${pkgs.coreutils}/bin/install -d -m 0770 -o ${lib.escapeShellArg adminName} -g ${lib.escapeShellArg adminName} -- "$directory"
      fi
    done
  '';

  # Enter dataPath after prepareDirs creates it so systemd does not fail CHDIR on first start.
  startHarborDesk = pkgs.writeShellScript "harbordesk-start" ''
    set -eu
    cd ${lib.escapeShellArg dataPath}
    exec ${harbordeskPkg}/bin/harbordesk
  '';

  # Remove one-time bootstrap credentials created by homelab-install once an admin user exists.
  # Probes both the declarative port and any TCP listener owned by MAINPID (in case the port
  # was later changed through the HarborDesk UI), and warns if the file still remains on timeout.
  cleanupBootstrap = pkgs.writeShellScript "harbordesk-cleanup-bootstrap" ''
    set -eu
    env_file="/etc/homelab/harbordesk-bootstrap.env"
    if [ ! -f "$env_file" ]; then
      exit 0
    fi
    i=0
    while [ "$i" -lt 120 ]; do
      ports="${toString cfg.port}"
      if [ -n "''${MAINPID:-}" ]; then
        detected="$(${pkgs.iproute2}/bin/ss -H -t -l -n -p 2>/dev/null \
          | ${pkgs.gawk}/bin/awk -v target="pid=$MAINPID," -v target_end="pid=$MAINPID)" '
            index($0, target) || index($0, target_end) {
              if (match($4, /:[0-9]+$/)) {
                print substr($4, RSTART + 1, RLENGTH - 1)
              }
            }' || true)"
        if [ -n "$detected" ]; then
          ports="$detected $ports"
        fi
      fi
      for port in $ports; do
        if ${pkgs.curl}/bin/curl -fsS --max-time 2 "http://${probeHost}:''${port}/api/system/info" 2>/dev/null \
          | ${pkgs.gnugrep}/bin/grep -qE '"needsSetup"[[:space:]]*:[[:space:]]*false'; then
          ${pkgs.coreutils}/bin/rm -f "$env_file"
          exit 0
        fi
      done
      i=$((i + 1))
      ${pkgs.coreutils}/bin/sleep 1
    done
    echo "WARNING: $env_file was not removed within 120s; HarborDesk may still need setup or listen on an unexpected address." >&2
    exit 0
  '';
in
lib.mkIf (host.storage.enable && cfg.enable) {
  assertions = [
    {
      assertion = config.virtualisation.docker.enable;
      message = "HarborDesk requires Docker to be enabled (modules/containers.nix).";
    }
    {
      assertion = cfg.host != "";
      message = "Set harbordesk.host to a bind address (e.g. 0.0.0.0 or 127.0.0.1).";
    }
    {
      assertion = builtins.isInt cfg.port && cfg.port > 0 && cfg.port <= 65535;
      message = "Set harbordesk.port to a valid TCP port between 1 and 65535.";
    }
    {
      assertion = (!openFirewall) || trustedInterfaces != [ ];
      message = "Set samba.trustedInterfaces before enabling harbordesk.openFirewall.";
    }
  ];

  environment.systemPackages = [ harbordeskPkg ];

  networking.firewall.interfaces = lib.mkIf openFirewall (
    lib.genAttrs trustedInterfaces (_: {
      allowedTCPPorts = firewallPorts;
    })
  );

  systemd.services.harbordesk = {
    description = "HarborDesk NAS workbench";
    wantedBy = [ "multi-user.target" ] ++ serviceDeps;
    wants = [ "network-online.target" ];
    requires = serviceDeps;
    after = [ "network-online.target" ] ++ serviceDeps;
    bindsTo = serviceDeps;

    path = [
      pkgs.bash
      config.virtualisation.docker.package
      pkgs.coreutils
    ] ++ lib.optional cfg.enableFFmpeg pkgs.ffmpeg;

    environment = {
      HOME = dataPath;
      HOST = cfg.host;
      PORT = toString cfg.port;
      HARBORDESK_DATA_DIR = dataPath;
      HARBORDESK_STACKS_DIR = stacksPath;
      HARBORDESK_AUTO_MNT_DIR = mountsPath;
      HARBORDESK_MOUNTS = "storage:${host.storage.mountPoint}:rw";
      HARBORDESK_DEMO = "0";
      DOCKER_HOST = "unix:///var/run/docker.sock";
      # Set to "1" only when accessing the workbench over HTTPS.
      HARBORDESK_COOKIE_SECURE = "0";
      TZ = host.timeZone;
    };

    serviceConfig = {
      Type = "simple";
      User = adminName;
      Group = adminName;
      SupplementaryGroups = [ "docker" ];
      EnvironmentFile = [ "-/etc/homelab/harbordesk-bootstrap.env" ];
      ExecStartPre = [ "+${prepareDirs}" ];
      ExecStart = "${startHarborDesk}";
      ExecStartPost = [ "+${cleanupBootstrap}" ];
      Restart = "on-failure";
      RestartSec = "5s";
      TimeoutStopSec = "45s";
      UMask = "0007";
      # Allow privileged HTTP ports without running the workbench as root.
      AmbientCapabilities = [ "CAP_NET_BIND_SERVICE" ];
      CapabilityBoundingSet = [ "CAP_NET_BIND_SERVICE" ];
      NoNewPrivileges = true;
      PrivateTmp = true;
      ProtectSystem = "full";
    };
  };
}
