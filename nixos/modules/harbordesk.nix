{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.harbordesk;
  openFirewall = cfg.openFirewall;
  manageFirewall = openFirewall && config.networking.firewall.enable
    && !(builtins.elem cfg.host [ "127.0.0.1" "::1" "localhost" ]);
  cookieSecure = cfg.cookieSecure;
  trustedProxies = cfg.trustedProxies;
  trustedInterfaces = homestead.samba.trustedInterfaces;
  # The firewall reconciler tracks live HarborDesk listeners, including a
  # reserved new port during the workbench restart handoff.
  probeHost =
    if cfg.host == "0.0.0.0" then "127.0.0.1"
    else if cfg.host == "::" then "[::1]"
    else if lib.hasInfix ":" cfg.host && !(lib.hasPrefix "[" cfg.host) then "[${cfg.host}]"
    else cfg.host;

  ssd = homestead.ssdData;
  ssdEnabled = homestead.storage.enable && ssd.enable;

  storageMount = homestead.storage.mountPoint;
  dataPath = if cfg.dataDir != null then cfg.dataDir else "${storageMount}/system/harbordesk";
  legacyDataPath = "${storageMount}/appdata/harbordesk";
  mountsPath = "${dataPath}/mounts";
  alertQueuePath = "/var/lib/harbordesk-alerts";
  stacksPath = "${storageMount}/stacks";
  ssdFilesPath = "${ssd.mountPoint}/files";
  defaultMountsValue =
    if cfg.defaultMounts != null then cfg.defaultMounts
    else "storage:${storageMount}:rw";
  harbordeskPkg = pkgs.callPackage ../packages/harbordesk { };
  checkRelease = pkgs.writeShellScriptBin "harbordesk-check-release" ''
    export HOST=${lib.escapeShellArg cfg.host} PORT=${toString cfg.port}
    export HARBORDESK_DATA_DIR=${lib.escapeShellArg dataPath}
    err_file="$(${pkgs.coreutils}/bin/mktemp)"
    trap '${pkgs.coreutils}/bin/rm -f -- "$err_file"' EXIT
    for attempt in $(${pkgs.coreutils}/bin/seq 1 12); do
      ${lib.optionalString manageFirewall ''
        HD_FIREWALL_PID="$("${pkgs.systemd}/bin/systemctl" show --property MainPID --value harbordesk.service 2>/dev/null)" || HD_FIREWALL_PID=0
        export HD_FIREWALL_PID
      ''}
      if ${harbordeskPkg}/bin/harbordesk -check-release 2>"$err_file"; then
        exit 0
      fi
      if [ "$attempt" -lt 12 ]; then
        ${pkgs.coreutils}/bin/sleep 2
      fi
    done
    if [ -s "$err_file" ]; then
      ${pkgs.coreutils}/bin/cat "$err_file" >&2
    fi
    exit 1
  '';

  validIPv4Octet = "(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])";
  validIPv4 = "${validIPv4Octet}(\\.${validIPv4Octet}){3}";
  validIPv4Prefix = "([0-9]|[12][0-9]|3[0-2])";
  validIPv6Prefix = "([0-9]|[1-9][0-9]|1[01][0-9]|12[0-8])";
  ipv6Group = "[0-9A-Fa-f]{1,4}";
  isValidIPv6Addr = addr:
    let
      parts = lib.splitString "::" addr;
      nParts = builtins.length parts;
      validGroups = gs:
        lib.all (g: builtins.match ipv6Group g != null) gs;
      validGroupOrTail = gs:
        let len = builtins.length gs; in
        if len == 0 then true
        else if builtins.match validIPv4 (lib.last gs) != null then
          validGroups (lib.init gs)
        else
          validGroups gs;
      tailIsV4 = s:
        let gs = lib.splitString ":" s;
        in gs != [ ] && builtins.match validIPv4 (lib.last gs) != null;
      groupWeight = s:
        if s == "" then 0
        else
          let gs = lib.splitString ":" s;
          in builtins.length gs + (if tailIsV4 s then 1 else 0);
    in
    addr != ""
    && !(lib.hasInfix ":::" addr)
    && (
      if nParts == 1 then
        let gs = lib.splitString ":" addr;
        in validGroupOrTail gs && (groupWeight addr) == 8
      else if nParts == 2 then
        let
          left = builtins.elemAt parts 0;
          right = builtins.elemAt parts 1;
          leftGs = if left == "" then [ ] else lib.splitString ":" left;
          rightGs = if right == "" then [ ] else lib.splitString ":" right;
        in
        !(lib.hasPrefix ":" left)
        && !(lib.hasSuffix ":" left)
        && !(lib.hasPrefix ":" right)
        && !(lib.hasSuffix ":" right)
        && validGroups leftGs
        && validGroupOrTail rightGs
        && (groupWeight left + groupWeight right) < 8
      else
        false
    );
  validTrustedProxy = token:
    let
      split = lib.splitString "/" token;
      n = builtins.length split;
      addr = builtins.elemAt split 0;
      prefix = if n == 2 then builtins.elemAt split 1 else "";
    in
    if n == 1 then
      (builtins.match validIPv4 addr != null) || isValidIPv6Addr addr
    else if n == 2 then
      ((builtins.match validIPv4 addr != null) && (builtins.match validIPv4Prefix prefix != null))
      || (isValidIPv6Addr addr && (builtins.match validIPv6Prefix prefix != null))
    else
      false;
  trustedProxiesValid =
    trustedProxies == ""
    || lib.all validTrustedProxy (lib.splitString "," trustedProxies);

  dirsToPrepare = [ dataPath mountsPath alertQueuePath stacksPath ]
    ++ lib.optional ssdEnabled ssdFilesPath;

  serviceDeps = [ "docker.service" "homelab-storage-ready.service" ]
    ++ lib.optional ssdEnabled "homelab-data-ssd-ready.service";

  adminName = homestead.admin.name;

  # Only create missing directories on mounted data disks; never chown existing trees.
  prepareDirs = pkgs.writeShellScript "harbordesk-prepare-dirs" ''
    set -eu
    admin_uid="$(${pkgs.coreutils}/bin/id -u ${lib.escapeShellArg adminName})"
    admin_gid="$(${pkgs.coreutils}/bin/id -g ${lib.escapeShellArg adminName})"
    data_dir=${lib.escapeShellArg dataPath}
    legacy_dir=${lib.escapeShellArg legacyDataPath}
    data_parent="$(${pkgs.coreutils}/bin/dirname -- "$data_dir")"
    if [ "$data_parent" != "/" ] && [ ! -d "$data_parent" ]; then
      ${pkgs.coreutils}/bin/install -d -m 0755 -- "$data_parent"
    fi
    for directory in ${lib.concatMapStringsSep " " lib.escapeShellArg dirsToPrepare}; do
      if [ "$directory" = ${lib.escapeShellArg alertQueuePath} ]; then
        if [ ! -d "$directory" ]; then
          ${pkgs.coreutils}/bin/install -d -m 2770 -o ${lib.escapeShellArg adminName} -g harbordesk-alert -- "$directory"
        else
          ${pkgs.coreutils}/bin/chgrp harbordesk-alert -- "$directory" 2>/dev/null || true
          ${pkgs.coreutils}/bin/chmod 2770 -- "$directory" 2>/dev/null || true
        fi
      elif [ ! -d "$directory" ]; then
        ${pkgs.coreutils}/bin/install -d -m 0770 -o ${lib.escapeShellArg adminName} -g ${lib.escapeShellArg adminName} -- "$directory"
      elif [ "$directory" = "$data_dir" ]; then
        owner_ug="$(${pkgs.coreutils}/bin/stat -c '%u:%g' -- "$directory")"
        if [ "$owner_ug" != "$admin_uid:$admin_gid" ] && ! ${pkgs.util-linux}/bin/runuser -u ${lib.escapeShellArg adminName} -- ${pkgs.coreutils}/bin/test -w "$directory" -a -x "$directory"; then
          echo "ERROR: $directory is owned by $owner_ug and not writable by ${adminName} ($admin_uid:$admin_gid). Fix ownership manually if migrating UID/GID (auto-chown is disabled)." >&2
        fi
      fi
    done
    if [ "$data_dir" != "$legacy_dir" ] && [ ! -e "$data_dir/harbordesk.db" ] && [ -e "$legacy_dir/harbordesk.db" ]; then
      echo "WARNING: Existing HarborDesk database found at $legacy_dir/harbordesk.db, but configured dataDir is $data_dir (no database found there yet)." >&2
      echo "WARNING: Automatic migration is disabled. Stop harbordesk and harbordesk-syshelper, copy or move $legacy_dir to $data_dir preserving ownership/permissions, or set homestead.harbordesk.dataDir = \"$legacy_dir\"." >&2
    fi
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
lib.mkIf (homestead.storage.enable && cfg.enable) {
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
      assertion = (!openFirewall) || (builtins.elem cfg.host [ "127.0.0.1" "::1" "localhost" ]) || trustedInterfaces != [ ];
      message = "Set samba.trustedInterfaces before enabling harbordesk.openFirewall on a non-loopback host.";
    }
    {
      assertion = trustedProxiesValid;
      message = "homestead.harbordesk.trustedProxies must be empty or a comma-separated list of IPv4/IPv6 addresses or CIDRs without spaces.";
    }
  ];

  environment.systemPackages = [ harbordeskPkg checkRelease ];

  systemd.services.homestead-recovery-check = {
    description = "Verify NAS services on the first boot after recovery";
    wantedBy = [ "multi-user.target" ];
    after = [ "harbordesk.service" "harbordesk-syshelper.service" "homelab-storage-ready.service" "docker.service" ]
      ++ lib.optional homestead.samba.enable "samba-smbd.service"
      ++ lib.optional config.networking.firewall.enable "homelab-docker-host-fw.service";
    unitConfig.ConditionPathExists = "/etc/homelab/recovery.pending";
    path = [ pkgs.systemd pkgs.util-linux pkgs.curl config.virtualisation.docker.package ];
    serviceConfig.Type = "oneshot";
    script = ''
      exec > >(tee /var/log/homestead-recovery.log) 2>&1
      mountpoint -q ${lib.escapeShellArg storageMount}
      for unit in harbordesk harbordesk-syshelper docker homelab-storage-ready${lib.optionalString homestead.samba.enable " samba-smbd"}; do
        systemctl is-active --quiet "$unit.service" || { echo "ERROR: $unit.service is not active"; exit 1; }
      done
      ${checkRelease}/bin/harbordesk-check-release
      echo
      docker ps -a --format '{{.Names}} {{.Status}}'
      echo 'Check persistent volumes and redeploy missing Compose stacks after reviewing their data paths.'
      mv /etc/homelab/recovery.pending /etc/homelab/recovery.checked
    '';
  };

  systemd.services.harbordesk = {
    description = "HarborDesk NAS workbench";
    wantedBy = [ "multi-user.target" ] ++ serviceDeps;
    wants = [ "network-online.target" "harbordesk-syshelper.service" ];
    requires = serviceDeps;
    after = [ "network-online.target" "harbordesk-syshelper.service" ] ++ serviceDeps;
    bindsTo = serviceDeps;

    path = [
      pkgs.bash
      pkgs.util-linux
      config.virtualisation.docker.package
      pkgs.coreutils
      pkgs.qrencode
    ] ++ lib.optional cfg.enableFFmpeg pkgs.ffmpeg
      ++ lib.optionals homestead.dataBackup.enable [ pkgs.restic pkgs.rclone ]
      ++ lib.optional (homestead.ups.installClient || homestead.ups.enable) pkgs.nut
      ++ lib.optional homestead.snapraid.enable pkgs.snapraid;

    environment = {
      HOME = dataPath;
      HD_RECYCLE_DIR = if homestead.samba.recycle.enable then homestead.samba.recycle.dirName else "";
      HD_RECYCLE_DAYS = toString homestead.samba.recycle.retentionDays;
      HD_SHARE_PATHS = builtins.toJSON (lib.mapAttrsToList (_: rel: "${homestead.storage.mountPoint}/${rel}") homestead.samba.shares);
      HD_MANAGED_FIREWALL = if manageFirewall then "1" else "0";
      HD_RECOVERY = builtins.toJSON {
        version = 1;
        inherit (homestead) hostName network;
        admin = { inherit (homestead.admin) name uid gid; };
        storage = { inherit (homestead.storage) uuid fsType mountPoint; };
        ssd = { inherit (ssd) uuid fsType mountPoint; };
        inherit (homestead.samba) shares trustedInterfaces;
        firewall = { inherit openFirewall; firewallPorts = [ cfg.port ]; };
        harbordesk = {
          inherit (cfg) flakeAttr cookieSecure trustedProxies;
          dataDir = dataPath;
          defaultMounts = defaultMountsValue;
        };
        hardware = {
          inherit (homestead.hardware) lecooEcHwmon;
        };
        extensions = {
          dataBackup = homestead.dataBackup.enable;
          ups = {
            inherit (homestead.ups) enable mode;
          };
          snapraid = {
            inherit (homestead.snapraid) enable scrubEnable;
          };
        };
      };
      HOST = cfg.host;
      PORT = toString cfg.port;
      HARBORDESK_DATA_DIR = dataPath;
      HD_ALERT_QUEUE_DIR = alertQueuePath;
      HARBORDESK_STACKS_DIR = stacksPath;
      HARBORDESK_AUTO_MNT_DIR = mountsPath;
      HARBORDESK_MOUNTS = defaultMountsValue;
      HARBORDESK_DEMO = "0";
      DOCKER_HOST = "unix:///var/run/docker.sock";
      # Set homestead.harbordesk.cookieSecure = true when serving over HTTPS.
      HARBORDESK_COOKIE_SECURE = if cookieSecure then "1" else "0";
      HARBORDESK_TRUSTED_PROXIES = trustedProxies;
      TZ = homestead.timeZone;
    };

    serviceConfig = {
      Type = "simple";
      User = adminName;
      Group = adminName;
      SupplementaryGroups = [ "docker" "harbordesk-alert" ];
      EnvironmentFile = [ "-/etc/homelab/harbordesk-bootstrap.env" ];
      ExecStartPre = [ "+${prepareDirs}" ];
      ExecStart = "${startHarborDesk}";
      ExecStartPost = [ "+${cleanupBootstrap}" ];
      Restart = "on-failure";
      RestartSec = "5s";
      # Exceed the 120s cleanupBootstrap poll loop so systemd does not kill it at 90s.
      TimeoutStartSec = "150s";
      TimeoutStopSec = "45s";
      UMask = "0007";
      # Allow privileged HTTP ports without running the workbench as root.
      # Do NOT set NoNewPrivileges=true, restrict CapabilityBoundingSet, or enable
      # ProtectSystem/ProtectHome here: the built-in web terminal runs as a child
      # process and must allow admins to run `sudo -i` / `su` with /etc and /root access.
      AmbientCapabilities = [ "CAP_NET_BIND_SERVICE" ];
      NoNewPrivileges = false;
      PrivateTmp = true;
      # Do NOT enable PrivateDevices=true: local terminal PTY needs /dev/ptmx and /dev/pts/*.
      ProtectHostname = true;
      ProtectClock = true;
      ProtectKernelTunables = true;
      ProtectKernelModules = true;
      ProtectKernelLogs = true;
      ProtectControlGroups = true;
      RestrictNamespaces = true;
      LockPersonality = true;
      RestrictRealtime = true;
      RestrictSUIDSGID = true;
      RestrictAddressFamilies = [ "AF_UNIX" "AF_INET" "AF_INET6" "AF_NETLINK" ];
      SystemCallArchitectures = "native";
    };
  };
}
