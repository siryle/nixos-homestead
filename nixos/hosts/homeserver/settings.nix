{
  hostName = "homeserver";
  timeZone = "Asia/Shanghai";

  admin = {
    name = "admin";
    # Match existing ownership on the 1.8T XFS disk (Unraid directories will be chowned to 1000:1000).
    uid = 1000;
    gid = 1000;
    # Allow SSH login with the password configured during installation.
    allowPasswordAuth = true;
    authorizedKeys = [ ];
  };

  network = {
    # "dhcp" or "static". The installer wizard prompts interactively for IP/mask/gateway/DNS.
    mode = "dhcp";
    interface = null;
    address = null;
    prefixLength = null;
    gateway = null;
    dns = [ ];
  };

  storage = {
    # Primary data disk (existing 1.8T XFS). Enable only after confirming the real UUID.
    enable = false;
    uuid = null;
    fsType = null;
    mountPoint = "/srv/storage";
  };

  ssdData = {
    # Optional secondary data partition (e.g. p4 on the 512GB system disk).
    # Hosts Docker data-root (/srv/data-ssd/docker) and HarborDesk-only files (/srv/data-ssd/files).
    # Not exposed via Samba. Activated only when storage.enable is also true.
    enable = false;
    uuid = null;
    fsType = null;
    mountPoint = "/srv/data-ssd";
  };

  samba = {
    # Activated only when storage.enable is also true (depends only on primary storage).
    enable = true;
    # Fill in the LAN interface name before enabling storage, e.g. "enp3s0".
    trustedInterfaces = [ ];
    # Relative paths under storage.mountPoint to share (authenticated admin access only).
    shares = {
      data = "data";
      media = "media";
      public = "public";
    };
  };

  harbordesk = {
    # Activated only when storage.enable is also true.
    enable = true;
    # Listen on all interfaces for LAN access; firewall restricts to samba.trustedInterfaces.
    host = "0.0.0.0";
    port = 8090;
    # Open port and proxyPort on trustedInterfaces in the NixOS firewall.
    openFirewall = true;
    # Enable Linky HTTPS SNI reverse proxy. Match this port if changed in HarborDesk Gateway Settings
    # (required for router port forwarding to reach Linky through the NixOS firewall).
    enableProxy = true;
    proxyPort = 7999;
    # Install ffmpeg for video thumbnail extraction in FileShelf.
    enableFFmpeg = true;
  };
}
