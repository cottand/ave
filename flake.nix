{
  description = "ave: Go webserver with an embedded SvelteKit SPA";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      version = self.shortRev or self.dirtyShortRev or "dev";
    in
    {
      packages = forAllSystems (
        pkgs:
        let
          inherit (pkgs) lib;

          frontend = pkgs.callPackage ./nix/frontend.nix { inherit version; };

          ave = pkgs.buildGoModule {
            pname = "ave";
            inherit version;
            src = ./backend;
            vendorHash = null;
            tags = [ "embed" ];
            env.CGO_ENABLED = 0;
            # The browser stream tests run its python3 byte relay.
            nativeCheckInputs = [ pkgs.python3 ];
            preBuild = ''
              cp -R ${frontend} web/dist
            '';
            ldflags = [
              "-s"
              "-w"
              "-X github.com/cottand/ave/cmd.version=${version}"
            ];
            passthru = { inherit frontend; };
            meta.mainProgram = "ave";
          };

          # Claude Code is unfree; allow just it, for the claude-cli agent.
          claude-code =
            (import nixpkgs {
              inherit (pkgs.stdenv.hostPlatform) system;
              config.allowUnfreePredicate = pkg: lib.getName pkg == "claude-code";
            }).claude-code;

          docker = pkgs.callPackage ./nix/docker.nix { inherit ave claude-code version; };
        in
        {
          inherit ave frontend;
          default = ave;
        }
        // lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux { inherit docker; }
      );

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            gopls
            gotools
            golangci-lint
            bun
            nodejs
          ];
          # Version managers like mise export these, which would point Nix's go
          # at another toolchain and break the build.
          shellHook = ''
            unset GOROOT GOBIN
          '';
        };
      });

      formatter = forAllSystems (pkgs: pkgs.nixfmt);
    };
}
