{ host, lib, pkgs, ... }:

let
  allowPasswordAuth = host.admin.allowPasswordAuth or false;
  net = host.network or {
    mode = "dhcp";
    interface = null;
    address = null;
    prefixLength = null;
    gateway = null;
    dns = [ ];
  };
  netMode = net.mode or "dhcp";
  isStaticNet = netMode == "static";
  dnsList = net.dns or [ ];
  dnsValue = lib.concatStringsSep ";" dnsList + ";";
  ipv4Octet = "(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])";
  validIpv4 = ip:
    builtins.isString ip
    && builtins.match "${ipv4Octet}\\.${ipv4Octet}\\.${ipv4Octet}\\.${ipv4Octet}" ip != null;
in
{
  assertions = [
    {
      assertion = allowPasswordAuth || host.admin.authorizedKeys != [ ];
      message = "Set admin.authorizedKeys or enable admin.allowPasswordAuth before installing.";
    }
    {
      assertion = builtins.elem netMode [ "dhcp" "static" ];
      message = "Set network.mode to \"dhcp\" or \"static\".";
    }
  ] ++ lib.optionals isStaticNet [
    {
      assertion = builtins.isString (net.interface or null) && net.interface != "";
      message = "Set network.interface when network.mode = \"static\".";
    }
    {
      assertion = validIpv4 (net.address or null);
      message = "Set network.address to a valid IPv4 address when network.mode = \"static\".";
    }
    {
      assertion = builtins.isInt (net.prefixLength or null) && net.prefixLength >= 1 && net.prefixLength <= 32;
      message = "Set network.prefixLength to an integer between 1 and 32 when network.mode = \"static\".";
    }
    {
      assertion = validIpv4 (net.gateway or null);
      message = "Set network.gateway to a valid IPv4 address when network.mode = \"static\".";
    }
    {
      assertion = builtins.isList dnsList && lib.all validIpv4 dnsList;
      message = "Set network.dns to a list of valid IPv4 DNS addresses.";
    }
  ];

  networking.hostName = host.hostName;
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
  time.timeZone = host.timeZone;

  # Include redistributable Linux firmware on the installed system (RTL8125 NIC,
  # AMD Radeon 780M amdgpu, AMD CPU microcode, etc.). Already bundled in the offline ISO.
  hardware.enableRedistributableFirmware = true;

  nix.settings.experimental-features = [ "nix-command" "flakes" ];

  users.groups.${host.admin.name}.gid = host.admin.gid;
  users.users.${host.admin.name} = {
    isNormalUser = true;
    uid = host.admin.uid;
    group = host.admin.name;
    extraGroups = [ "wheel" ];
    openssh.authorizedKeys.keys = host.admin.authorizedKeys;
  };
  security.sudo.wheelNeedsPassword = true;

  services.openssh = {
    enable = true;
    settings = {
      PermitRootLogin = if allowPasswordAuth then "yes" else "prohibit-password";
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
