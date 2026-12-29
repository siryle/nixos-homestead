{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.httpsProxy;
  hdPort = toString homestead.harbordesk.port;
  upstreamHost =
    if homestead.harbordesk.host == "0.0.0.0" || homestead.harbordesk.host == "::" || homestead.harbordesk.host == ""
    then "127.0.0.1"
    else if lib.hasInfix ":" homestead.harbordesk.host && !(lib.hasPrefix "[" homestead.harbordesk.host)
    then "[${homestead.harbordesk.host}]"
    else homestead.harbordesk.host;
  trustedIfaces = homestead.samba.trustedInterfaces;
in
lib.mkIf cfg.enable {
  assertions = [
    {
      assertion = cfg.domain != "" && !(lib.hasInfix " " cfg.domain);
      message = "homestead.httpsProxy.domain must be a valid hostname (e.g. nas.example.com) when httpsProxy.enable = true.";
    }
    {
      assertion = !cfg.ddns.enable || (cfg.ddns.protocol != "" && cfg.ddns.passwordFile != null && lib.hasPrefix "/" cfg.ddns.passwordFile);
      message = "homestead.httpsProxy.ddns requires a valid protocol and absolute passwordFile path when enabled.";
    }
    {
      assertion = cfg.openFirewall || trustedIfaces != [ ];
      message = "Set samba.trustedInterfaces or enable httpsProxy.openFirewall when exposing HTTPS.";
    }
  ];

  # Enforce Cookie Secure and loopback trusted proxy automatically when HTTPS proxy is active.
  homestead.harbordesk.cookieSecure = lib.mkDefault true;
  homestead.harbordesk.trustedProxies = lib.mkDefault "127.0.0.1,::1";

  services.caddy = {
    enable = true;
    email = lib.mkIf (cfg.acmeEmail != "") cfg.acmeEmail;
    virtualHosts.${cfg.domain} = {
      extraConfig = ''
        ${lib.optionalString cfg.internalTLS "tls internal"}
        encode zstd gzip
        header {
          Strict-Transport-Security "max-age=31536000; includeSubDomains"
          X-Content-Type-Options "nosniff"
          Referrer-Policy "strict-origin-when-cross-origin"
        }
        reverse_proxy ${upstreamHost}:${hdPort} {
          header_up X-Real-IP {remote_host}
        }
        ${cfg.extraConfig}
      '';
    };
  };

  networking.firewall = lib.mkIf cfg.openFirewall {
    allowedTCPPorts = [ 80 443 ];
  };

  services.ddclient = lib.mkIf cfg.ddns.enable {
    enable = true;
    protocol = cfg.ddns.protocol;
    server = lib.mkIf (cfg.ddns.server != "") cfg.ddns.server;
    username = lib.mkIf (cfg.ddns.username != "") cfg.ddns.username;
    passwordFile = cfg.ddns.passwordFile;
    domains = [ cfg.domain ];
    interval = cfg.ddns.interval;
    usev4 = cfg.ddns.usev4;
    usev6 = cfg.ddns.usev6;
  };
}
