{
  description = "ave: Go webserver with an embedded SvelteKit SPA";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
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

          # Fixed-output derivation so bun can reach the network. Installing for
          # every os/cpu keeps the hash identical across systems.
          nodeModules = pkgs.stdenvNoCC.mkDerivation {
            pname = "ave-node-modules";
            version = "0";
            src = lib.fileset.toSource {
              root = ./frontend;
              fileset = lib.fileset.unions [
                ./frontend/package.json
                ./frontend/bun.lock
              ];
            };
            nativeBuildInputs = [ pkgs.bun ];
            dontConfigure = true;
            dontFixup = true;
            buildPhase = ''
              export HOME=$TMPDIR
              bun install --frozen-lockfile --ignore-scripts --no-progress --cpu='*' --os='*'
            '';
            installPhase = ''
              mkdir -p $out
              cp -R node_modules $out/
            '';
            outputHashMode = "recursive";
            outputHashAlgo = "sha256";
            outputHash = "sha256-FuFhb28JlZLVJU9+liE+lQWs3DwfE0VilBaQaDlIehw=";
          };

          frontend = pkgs.stdenvNoCC.mkDerivation {
            pname = "ave-frontend";
            inherit version;
            src = ./frontend;
            nativeBuildInputs = [
              pkgs.bun
              pkgs.nodejs
            ];
            configurePhase = ''
              runHook preConfigure
              cp -R ${nodeModules}/node_modules .
              chmod -R u+w node_modules
              patchShebangs node_modules
              runHook postConfigure
            '';
            buildPhase = ''
              runHook preBuild
              export HOME=$TMPDIR
              bun run build
              runHook postBuild
            '';
            installPhase = ''
              runHook preInstall
              cp -R build $out
              runHook postInstall
            '';
          };

          ave = pkgs.buildGoModule {
            pname = "ave";
            inherit version;
            src = ./backend;
            vendorHash = null;
            tags = [ "embed" ];
            env.CGO_ENABLED = 0;
            preBuild = ''
              cp -R ${frontend} web/dist
            '';
            ldflags = [
              "-s"
              "-w"
              "-X github.com/cottand/ave/cmd.version=${version}"
            ];
            passthru = { inherit frontend nodeModules; };
            meta.mainProgram = "ave";
          };
        in
        {
          inherit ave frontend;
          default = ave;
        }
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
        };
      });

      formatter = forAllSystems (pkgs: pkgs.nixfmt-rfc-style);
    };
}
