{
  hostName = "homeserver";
  timeZone = "Asia/Shanghai";

  admin = {
    name = "sean";
    uid = 1000;
    gid = 1000;
    # Password login over SSH is enabled as configured during installation.
    allowPasswordAuth = true;
    # Allow SSH password login as root (PermitRootLogin = yes).
    allowRootPasswordLogin = true;
    authorizedKeys = [
      "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAILQjnstbM39OtWrSL1OfWI4nrv84xIqNHTODBHovF/DG nixos-homestead"
    ];
  };

  network = {
    mode = "static";
    interface = "eno1";
    address = "10.10.10.10";
    prefixLength = 24;
    gateway = "10.10.10.254";
    dns = [ "10.10.10.254" ];
  };

  storage = {
    # Existing 1.8T XFS data disk: auto-mounts on boot or hotplug via udev.
    enable = true;
    uuid = "1b56c28a-d39c-4677-847d-6d77b1c22979";
    fsType = "xfs";
    mountPoint = "/srv/storage";
  };

  ssdData = {
    # Remainder partition (/dev/nvme1n1p4) on the system disk: Docker data-root + HarborDesk-only files.
    enable = true;
    uuid = "d9ea3f41-d8e5-4e42-aae2-4e4f8e93feb6";
    fsType = "xfs";
    mountPoint = "/srv/data-ssd";
  };

  samba = {
    enable = true;
    trustedInterfaces = [ "eno1" ];
    shares = {
      data = "data";
      media = "media";
      public = "public";
    };
  };

  docker = {
    # Allow VPN gateway container mirage (bridge mode) to reach HarborDesk, Samba, and host-mode ports.
    trustedBridgeContainers = [ "mirage" ];
  };

  harbordesk = {
    enable = true;
    host = "0.0.0.0";
    port = 80;
    openFirewall = true;
    enableFFmpeg = true;
    flakeAttr = "homeserver-prod";
  };

  hardware = {
    lecooEcHwmon = true;
  };
}
