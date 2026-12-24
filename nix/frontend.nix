{
  lib,
  stdenvNoCC,
  bun,
  nodejs,
  version,
}:
let
  # Fixed-output derivation so bun can reach the network. Installing for
  # every os/cpu keeps the hash identical across systems.
  nodeModules = stdenvNoCC.mkDerivation {
    pname = "ave-node-modules";
    version = "0";
    src = lib.fileset.toSource {
      root = ../frontend;
      fileset = lib.fileset.unions [
        ../frontend/package.json
        ../frontend/bun.lock
      ];
    };
    nativeBuildInputs = [ bun ];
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
in
stdenvNoCC.mkDerivation {
  pname = "ave-frontend";
  inherit version;
  src = ../frontend;
  nativeBuildInputs = [
    bun
    nodejs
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
  passthru = { inherit nodeModules; };
}
