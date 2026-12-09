{
  description = "Grid Engine UI frontend and backend";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.05";

  outputs = { self, nixpkgs, ... }: {
    packages = nixpkgs.lib.genAttrs [ "x86_64-linux" "aarch64-linux" ] (system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
      in {
        default = pkgs.buildGoModule {
          pname = "ageui";
          version = "0.0.1-alpha";

          src = pkgs.lib.fileset.toSource {
            root = ./.;
            fileset = pkgs.lib.fileset.unions [
              ./go.mod
              ./go.sum
              ./backend
              ./frontend
              ./internal
            ];
          };

          vendorHash = "sha256-jXaA+E5GsnHnsBdPETa4lVLlZV9yfGjealuH4D1yaGM=";
          ldflags = [ "-X main.buildRevision=${self.shortRev or (builtins.substring 7 12 (self.narHash or "sha256-dev"))}" ];
          subPackages = [ "backend" "frontend" ];
          env.CGO_ENABLED = 0;

          postInstall = ''
            mv "$out/bin/backend" "$out/bin/ageui-backend"
            mv "$out/bin/frontend" "$out/bin/ageui-frontend"
          '';
        };
      });
  };
}
