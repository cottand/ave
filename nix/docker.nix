{
  lib,
  dockerTools,
  cacert,
  ave,
  claude-code,
  version,
}:
dockerTools.buildLayeredImage {
  name = "ghcr.io/cottand/ave";
  tag = version;
  contents = [
    cacert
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
}
