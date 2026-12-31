{ config, lib, pkgs, ... }:

let
  cfg = config.homestead;
  allowPasswordAuth = cfg.admin.allowPasswordAuth;
  allowRootPasswordLogin = cfg.admin.allowRootPasswordLogin;
  net = cfg.network;
  netMode = net.mode;
  isStaticNet = netMode == "static";
  dnsList = net.dns;
  dnsValue = lib.concatStringsSep ";" dnsList + ";";
  ipv4Octet = "(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])";
  validIpv4 = ip:
    builtins.isString ip
    && builtins.match "${ipv4Octet}\\.${ipv4Octet}\\.${ipv4Octet}\\.${ipv4Octet}" ip != null;
  sshIfaces = lib.unique (
    (lib.optional (isStaticNet && net.interface != null && net.interface != "") net.interface)
    ++ cfg.samba.trustedInterfaces
  );
in
{
  assertions = [
    {
      assertion = allowPasswordAuth || cfg.admin.authorizedKeys != [ ];
      message = "Set admin.authorizedKeys or enable admin.allowPasswordAuth before installing.";
    }
    {
      assertion = builtins.elem netMode [ "dhcp" "static" ];
      message = "Set network.mode to \"dhcp\" or \"static\".";
    }
  ] ++ lib.optionals isStaticNet [
    {
      assertion = builtins.isString net.interface && net.interface != "";
      message = "Set network.interface when network.mode = \"static\".";
    }
    {
      assertion = validIpv4 net.address;
      message = "Set network.address to a valid IPv4 address when network.mode = \"static\".";
    }
    {
      assertion = builtins.isInt net.prefixLength && net.prefixLength >= 1 && net.prefixLength <= 32;
      message = "Set network.prefixLength to an integer between 1 and 32 when network.mode = \"static\".";
    }
    {
      assertion = validIpv4 net.gateway;
      message = "Set network.gateway to a valid IPv4 address when network.mode = \"static\".";
    }
    {
      assertion = builtins.isList dnsList && lib.all validIpv4 dnsList;
      message = "Set network.dns to a list of valid IPv4 DNS addresses.";
    }
  ];

  networking.hostName = cfg.hostName;
  networking.networkmanager.enable = true;
  networking.networkmanager.ensureProfiles.profiles = lib.mkIf isStaticNet {
    homelab-lan = {
      connection = {
        id = "homelab-lan";
        type = "ethernet";
        interface-name = net.interface;
        autoconnect = true;
        autoconnect-priority = 100;
      };
      ipv4 = {
        method = "manual";
        address1 = "${net.address}/${toString net.prefixLength},${net.gateway}";
      } // lib.optionalAttrs (dnsList != [ ]) {
        dns = dnsValue;
      };
      ipv6 = {
        method = "auto";
      };
    };
  };

  networking.firewall.enable = true;
  networking.firewall.interfaces = lib.mkIf (sshIfaces != [ ]) (
    lib.genAttrs sshIfaces (_: {
      allowedTCPPorts = [ 22 ];
    })
  );
  time.timeZone = cfg.timeZone;

  # Include redistributable Linux firmware on the installed system (RTL8125 NIC,
  # AMD Radeon 780M amdgpu, AMD CPU microcode, etc.). Already bundled in the offline ISO.
  hardware.enableRedistributableFirmware = true;

  nix.settings.experimental-features = [ "nix-command" "flakes" ];

  users.groups.${cfg.admin.name}.gid = cfg.admin.gid;
  users.users.${cfg.admin.name} = {
    isNormalUser = true;
    uid = cfg.admin.uid;
    group = cfg.admin.name;
    extraGroups = [ "wheel" ];
    openssh.authorizedKeys.keys = cfg.admin.authorizedKeys;
  };
  security.sudo.wheelNeedsPassword = true;

  services.openssh = {
    enable = true;
    openFirewall = sshIfaces == [ ];
    settings = {
      PermitRootLogin = if allowRootPasswordLogin then "yes" else "prohibit-password";
      PasswordAuthentication = allowPasswordAuth;
      KbdInteractiveAuthentication = false;
    };
  };

  environment.systemPackages = with pkgs; [ git vim xfsprogs ];

  # Remove leading newline from the default NixOS bash prompt.
  programs.bash.promptInit = ''
    if [ "$TERM" != "dumb" ] || [ -n "$INSIDE_EMACS" ]; then
      PROMPT_COLOR="1;31m"
      ((UID)) && PROMPT_COLOR="1;32m"
      if [ -n "$INSIDE_EMACS" ]; then
        # Emacs term mode doesn't support xterm title escape sequence (\e]0;)
        PS1="\[\033[$PROMPT_COLOR\][\u@\h:\w]\\$\[\033[0m\] "
      else
        PS1="\[\033[$PROMPT_COLOR\][\[\e]0;\u@\h: \w\a\]\u@\h:\w]\\$\[\033[0m\] "
      fi
      if test "$TERM" = "xterm"; then
        PS1="\[\033]2;\h:\u:\w\007\]$PS1"
      fi
    fi
  '';
}
