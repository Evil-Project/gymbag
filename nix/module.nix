{ config, lib, pkgs, ... }:

let
  cfg = config.services.gymbag;
  jsonFormat = pkgs.formats.json { };
  hasSettings = cfg.settings != { };

  rawConfig =
    if cfg.configFile != null then cfg.configFile
    else if cfg.configText != null then pkgs.writeText "Gymbagfile" cfg.configText
    else if hasSettings then jsonFormat.generate "gymbag.json" cfg.settings
    else null;

  canCheck = pkgs.stdenv.buildPlatform.canExecute pkgs.stdenv.hostPlatform;

  effectiveConfig =
    if rawConfig != null && cfg.checkConfig && cfg.configFile == null && canCheck then
      let
        ext = if cfg.configText != null then "Gymbagfile" else "gymbag.json";
      in
      pkgs.runCommand "gymbag-validated-${ext}" { } ''
        ${lib.getExe cfg.package} validate --config ${lib.escapeShellArg "${rawConfig}"}
        cp ${lib.escapeShellArg "${rawConfig}"} "$out"
      ''
    else
      rawConfig;

  firewallPorts =
    lib.filter (p: p != null) [
      cfg.httpPort
      cfg.httpsPort
      cfg.sshPort
      cfg.minecraftPort
      cfg.verifyPort
    ]
    ++ cfg.extraFirewallPorts;

  useDynamicUser = cfg.user == null;
in
{
  options.services.gymbag = {
    enable = lib.mkEnableOption "Gymbag HTTPS reverse proxy and Proof-of-Work WAF";

    package = lib.mkOption {
      type = lib.types.package;
      default = pkgs.gymbag or (pkgs.callPackage ./package.nix { });
      defaultText = lib.literalExpression "pkgs.gymbag";
      description = "The gymbag package to run.";
    };

    installPackage = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = "Add the gymbag package to environment.systemPackages for CLI access.";
    };

    configFile = lib.mkOption {
      type = lib.types.nullOr lib.types.path;
      default = null;
      description = "Path to an external Gymbagfile, Caddyfile, or JSON configuration file.";
    };

    configText = lib.mkOption {
      type = lib.types.nullOr lib.types.lines;
      default = null;
      example = ''
        app.example.com {
            reverse_proxy http://127.0.0.1:3000
            verify 3
        }
      '';
      description = "Inline Gymbagfile configuration text.";
    };

    settings = lib.mkOption {
      type = jsonFormat.type;
      default = { };
      example = {
        http_port = 80;
        https_port = 443;
        sites = [
          {
            domain = "app.example.com";
            upstreams = [ "http://127.0.0.1:3000" ];
            waf.verify_level = 3;
          }
        ];
      };
      description = "Declarative Gymbag configuration rendered to gymbag.json.";
    };

    checkConfig = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = "Validate generated configText or settings with `gymbag validate` at build time.";
    };

    watch = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = "Watch configFile for changes and hot-reload site policies.";
    };

    user = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = "OS user to run the service as. When null, systemd DynamicUser is used.";
    };

    group = lib.mkOption {
      type = lib.types.str;
      default = "gymbag";
      description = "OS group to run the service as when services.gymbag.user is non-null.";
    };

    dataDir = lib.mkOption {
      type = lib.types.str;
      default = "/var/lib/gymbag";
      description = "Working directory and persistent certificate/intel state directory.";
    };

    environment = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      example = {
        GYMBAG_VERIFY_LEVEL = "3";
      };
      description = "Environment variables passed to the Gymbag service.";
    };

    environmentFile = lib.mkOption {
      type = lib.types.nullOr (lib.types.either lib.types.path (lib.types.listOf lib.types.path));
      default = null;
      description = "Optional environment file(s) containing GYMBAG_* overrides or secrets.";
    };

    openFirewall = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = "Whether to open configured Gymbag ports in networking.firewall.";
    };

    httpPort = lib.mkOption {
      type = lib.types.nullOr lib.types.port;
      default = 80;
      description = "HTTP redirect / ACME HTTP-01 port to open when openFirewall is enabled.";
    };

    httpsPort = lib.mkOption {
      type = lib.types.nullOr lib.types.port;
      default = 443;
      description = "HTTPS gateway port to open when openFirewall is enabled.";
    };

    sshPort = lib.mkOption {
      type = lib.types.nullOr lib.types.port;
      default = null;
      description = "Optional SSH protection listener port to open when openFirewall is enabled.";
    };

    minecraftPort = lib.mkOption {
      type = lib.types.nullOr lib.types.port;
      default = null;
      description = "Optional Minecraft Java protection port to open when openFirewall is enabled.";
    };

    verifyPort = lib.mkOption {
      type = lib.types.nullOr lib.types.port;
      default = null;
      description = "Optional shared SSH/Minecraft HTTPS verify portal port (e.g. 8443) to open when openFirewall is enabled.";
    };

    extraFirewallPorts = lib.mkOption {
      type = lib.types.listOf lib.types.port;
      default = [ ];
      description = "Additional TCP ports to open when openFirewall is enabled.";
    };

    readWritePaths = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Additional filesystem paths writable by the Gymbag systemd unit.";
    };

    readOnlyPaths = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Additional filesystem paths readable by the Gymbag systemd unit (e.g. external cert or rules dirs).";
    };

    extraArgs = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Additional CLI arguments passed to `gymbag run`.";
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion =
          effectiveConfig != null
          || cfg.environment != { }
          || cfg.environmentFile != null
          || cfg.extraArgs != [ ];
        message = "services.gymbag requires setting configFile, configText, settings, environment, environmentFile, or extraArgs.";
      }
      {
        assertion =
          (lib.count (x: x) [
            (cfg.configFile != null)
            (cfg.configText != null)
            hasSettings
          ]) <= 1;
        message = "services.gymbag: configFile, configText, and settings are mutually exclusive.";
      }
    ];

    environment.systemPackages = lib.mkIf cfg.installPackage [ cfg.package ];

    networking.firewall.allowedTCPPorts = lib.mkIf cfg.openFirewall firewallPorts;

    users.groups = lib.mkIf (!useDynamicUser && cfg.group == "gymbag") {
      gymbag = { };
    };

    users.users = lib.mkIf (cfg.user == "gymbag") {
      gymbag = {
        isSystemUser = true;
        group = cfg.group;
        home = cfg.dataDir;
        createHome = true;
      };
    };

    systemd.services.gymbag = {
      description = "Gymbag HTTPS Reverse Proxy & Proof-of-Work WAF";
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
      wantedBy = [ "multi-user.target" ];

      environment = {
        GYMBAG_CERT_DIR = "${cfg.dataDir}/certs";
        GYMBAG_AUTO_HOSTS = "off";
      } // cfg.environment;

      serviceConfig = {
        Type = "simple";
        DynamicUser = useDynamicUser;
        User = lib.mkIf (!useDynamicUser) cfg.user;
        Group = lib.mkIf (!useDynamicUser) cfg.group;
        StateDirectory = lib.mkIf (cfg.dataDir == "/var/lib/gymbag") "gymbag";
        WorkingDirectory = cfg.dataDir;
        EnvironmentFile = lib.mkIf (cfg.environmentFile != null) cfg.environmentFile;
        ExecStart = lib.concatStringsSep " " (
          [ "${lib.getExe cfg.package}" "run" ]
          ++ lib.optionals (effectiveConfig != null) [ "--config" (lib.escapeShellArg "${effectiveConfig}") ]
          ++ lib.optional (cfg.configFile != null && cfg.watch) "--watch"
          ++ map lib.escapeShellArg cfg.extraArgs
        );
        Restart = "on-failure";
        RestartSec = "5s";
        LimitNOFILE = 65536;
        AmbientCapabilities = [ "CAP_NET_BIND_SERVICE" ];
        CapabilityBoundingSet = [ "CAP_NET_BIND_SERVICE" ];
        NoNewPrivileges = true;
        ProtectSystem = "strict";
        ProtectHome = true;
        PrivateTmp = true;
        PrivateDevices = true;
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectControlGroups = true;
        RestrictSUIDSGID = true;
        LockPersonality = true;
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
        ReadWritePaths = [ cfg.dataDir ] ++ cfg.readWritePaths;
        ReadOnlyPaths = cfg.readOnlyPaths;
      };
    };
  };
}
