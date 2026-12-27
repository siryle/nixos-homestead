{
  description = "NixOS Homestead - declarative home server";

  # Track the NixOS 26.11 stable channel; exact verified commit is pinned in flake.lock.
  # Updating flake.lock pulls minor/security/component updates; switch branch for major upgrades.
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";

  outputs = { self, nixpkgs, ... }:
    let
      system = "x86_64-linux";
      lib = nixpkgs.lib;
      host = import ./hosts/homeserver/settings.nix;
      hasProd = builtins.pathExists ./hosts/homeserver-prod/settings.nix;
      pkgs = import nixpkgs { inherit system; };
      harbordesk = pkgs.callPackage ./packages/harbordesk { };
    in
    {
      nixosConfigurations = {
        homeserver = lib.nixosSystem {
          inherit system;
          specialArgs = { inherit host; };
          modules = [ ./hosts/homeserver ];
        };

        installer = lib.nixosSystem {
          inherit system;
          specialArgs = { inherit nixpkgs; projectSrc = self; };
          modules = [ ./installer/iso.nix ];
        };
      } // lib.optionalAttrs hasProd {
        homeserver-prod = lib.nixosSystem {
          inherit system;
          specialArgs = { host = import ./hosts/homeserver-prod/settings.nix; };
          modules = [ ./hosts/homeserver-prod ];
        };
      };

      packages.${system} = {
        inherit harbordesk;
        installerIso = self.nixosConfigurations.installer.config.system.build.isoImage;
      };

      checks.${system} = {
        inherit harbordesk;
        storage = import ./tests/storage.nix { inherit pkgs; };
        dockerPublishedFirewall = pkgs.runCommand "docker-published-firewall-tests" {
          nativeBuildInputs = [ pkgs.python3 ];
        } ''
          python3 ${./.}/tests/docker-published-firewall.py
          touch "$out"
        '';
      };
    };
}
