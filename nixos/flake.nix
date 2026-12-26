{
  description = "NixOS Homestead - declarative home server";

  # NixOS 26.11 stable; the verified input is recorded in flake.lock.
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/1fbe61b5b2777efca71359c92e61e1a638760997";

  outputs = { self, nixpkgs, ... }:
    let
      system = "x86_64-linux";
      host = import ./hosts/homeserver/settings.nix;
      hostProd = import ./hosts/homeserver-prod/settings.nix;
      pkgs = import nixpkgs { inherit system; };
      harbordesk = pkgs.callPackage ./packages/harbordesk { };
    in
    {
      nixosConfigurations.homeserver = nixpkgs.lib.nixosSystem {
        inherit system;
        specialArgs = { inherit host; };
        modules = [ ./hosts/homeserver ];
      };

      nixosConfigurations.homeserver-prod = nixpkgs.lib.nixosSystem {
        inherit system;
        specialArgs = { host = hostProd; };
        modules = [ ./hosts/homeserver-prod ];
      };

      nixosConfigurations.installer = nixpkgs.lib.nixosSystem {
        inherit system;
        specialArgs = { inherit nixpkgs; projectSrc = self; };
        modules = [ ./installer/iso.nix ];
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
