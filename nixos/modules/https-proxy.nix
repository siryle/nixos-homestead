{ config, lib, pkgs, ... }:

let
  homestead = config.homestead;
  cfg = homestead.httpsProxy;
  hdPort = homestead.harbordesk.port;
  hdPortStr = toString hdPort;
  upstreamHost =
    if homestead.harbordesk.host == "0.0.0.0" || homestead.harbordesk.host == "::" || homestead.harbordesk.host == ""
    then "127.0.0.1"
    else if lib.hasInfix ":" homestead.harbordesk.host && !(lib.hasPrefix "[" homestead.harbordesk.host)
    then "[${homestead.harbordesk.host}]"
    else homestead.harbordesk.host;
  isLoopbackUpstream = upstreamHost == "127.0.0.1" || upstreamHost == "[::1]" || upstreamHost == "::1" || upstreamHost == "localhost";
  trustedProxiesDefault =
    if isLoopbackUpstream then "127.0.0.1,::1"
    else "127.0.0.1,::1,${homestead.harbordesk.host}";
  trustedIfaces = homestead.samba.trustedInterfaces;
in
lib.mkIf cfg.enable {
  assertions = [
    {
      assertion = cfg.domain != "" && !(lib.hasInfix " " cfg.domain);
      message = "homestead.httpsProxy.domain must be a valid hostname (e.g. nas.example.com) when httpsProxy.enable = true.";
    }
    {
      assertion = (!homestead.harbordesk.enable) || (hdPort != 80 && hdPort != 443);
      message = "homestead.harbordesk.port (${hdPortStr}) conflicts with Caddy HTTP/HTTPS ports 80/443 when httpsProxy.enable = true. Set homestead.harbordesk.port to e.g. 8080 (and host = \"127.0.0.1\").";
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

  # Note: options.nix maps settings.nix values with priority 900, which overrides
  # lib.mkDefault (1000) below. Emit a warning if plaintext HarborDesk remains
  # exposed on trusted interfaces while httpsProxy is enabled.
  warnings =
    lib.optional
      (homestead.harbordesk.enable
        && homestead.harbordesk.openFirewall
        && !(builtins.elem homestead.harbordesk.host [ "127.0.0.1" "::1" "localhost" ]))
      "homestead.httpsProxy.enable = true, but homestead.harbordesk.openFirewall is still true and homestead.harbordesk.host is \"${homestead.harbordesk.host}\" (settings.nix values use priority 900 and override httpsProxy's mkDefault false). Plaintext backend port ${hdPortStr} remains exposed on trusted interfaces. Explicitly set homestead.harbordesk.openFirewall = false and homestead.harbordesk.host = \"127.0.0.1\".";

  # Enforce Cookie Secure, matching trusted proxy, and disable direct plaintext firewall port by default.
  homestead.harbordesk.cookieSecure = lib.mkDefault true;
  homestead.harbordesk.trustedProxies = lib.mkDefault trustedProxiesDefault;
  homestead.harbordesk.openFirewall = lib.mkDefault false;

  services.caddy = {
    enable = true;
    email = lib.mkIf (cfg.acmeEmail != "") cfg.acmeEmail;
    virtualHosts.${cfg.domain} = {
      extraConfig = ''
        ${lib.optionalString cfg.internalTLS "tls internal"}
        encode zstd gzip
        header {
          ${lib.optionalString (!cfg.internalTLS) ''Strict-Transport-Security "max-age=31536000; includeSubDomains"''}
          X-Content-Type-Options "nosniff"
          Referrer-Policy "strict-origin-when-cross-origin"
        }
        reverse_proxy ${upstreamHost}:${hdPortStr}
        ${cfg.extraConfig}
      '';
    };
  };

  networking.firewall = lib.mkMerge [
    (lib.mkIf cfg.openFirewall {
      allowedTCPPorts = [ 80 443 ];
    })
    (lib.mkIf (!cfg.openFirewall && trustedIfaces != [ ]) {
      interfaces = lib.genAttrs trustedIfaces (_: {
        allowedTCPPorts = [ 80 443 ];
      });
    })
  ];

  services.ddclient = lib.mkIf cfg.ddns.enable {
    enable = true;
    protocol = cfg.ddns.protocol;
    server = lib.mkIf (cfg.ddns.server != "") cfg.ddns.server;
    zone = lib.mkIf (cfg.ddns.zone != "") cfg.ddns.zone;
    username = lib.mkIf (cfg.ddns.username != "") cfg.ddns.username;
    passwordFile = cfg.ddns.passwordFile;
    domains = [ cfg.domain ];
    interval = cfg.ddns.interval;
    usev4 = cfg.ddns.usev4;
    usev6 = cfg.ddns.usev6;
  };
}
