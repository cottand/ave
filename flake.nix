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
              bun install --frozen-lockfile --ignore-scripts --no-progress --cpu='*' --os='*' --libc='*'
            '';
            installPhase = ''
              mkdir -p $out
              cp -R node_modules $out/
            '';
            outputHashMode = "recursive";
            outputHashAlgo = "sha256";
            outputHash = "sha256-y+jN516iscvMZEDhescSi8YxvcFpt33WdzUa5qHY+ww=";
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

          # Claude Code is unfree; allow just it, for the claude-cli agent.
          claude-code =
            (import nixpkgs {
              inherit (pkgs.stdenv.hostPlatform) system;
              config.allowUnfreePredicate = pkg: lib.getName pkg == "claude-code";
            }).claude-code;

          docker = pkgs.dockerTools.buildLayeredImage {
            name = "ghcr.io/cottand/ave";
            tag = version;
            contents = [
              pkgs.cacert
              claude-code
            ];
            # The CLI needs a named user, and a home it can write to; keeping it
            # under /data persists `claude auth login` across restarts.
            fakeRootCommands = ''
              mkdir -p data/home tmp etc
              chmod 1777 tmp
              chown -R 1000:1000 data
              echo 'root:x:0:0:root:/root:/bin/false' > etc/passwd
              echo 'ave:x:1000:1000:ave:/data/home:/bin/false' >> etc/passwd
              echo 'root:x:0:' > etc/group
              echo 'ave:x:1000:' >> etc/group
            '';
            config = {
              Entrypoint = [ (lib.getExe ave) ];
              Cmd = [ "serve" ];
              User = "1000:1000";
              WorkingDir = "/data";
              Env = [
                "AVE_LISTEN_HOST=0.0.0.0"
                "AVE_DATABASE_PATH=/data/ave.db"
                "AVE_AGENT_CLAUDE_CLI_COMMAND=${lib.getExe claude-code}"
                "HOME=/data/home"
                "USER=ave"
                # Keep the claude CLI from sending telemetry, error reports or
                # update checks, including when run by hand (e.g. to log in).
                "DISABLE_TELEMETRY=1"
                "DISABLE_ERROR_REPORTING=1"
                "DISABLE_AUTOUPDATER=1"
                "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"
              ];
              ExposedPorts."5955/tcp" = { };
              Volumes."/data" = { };
              Labels."org.opencontainers.image.source" = "https://github.com/cottand/ave";
            };
          };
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
        };
      });

      formatter = forAllSystems (pkgs: pkgs.nixfmt);
    };
}
