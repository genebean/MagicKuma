{ self }:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  inherit (lib) mkOption types;
  cfg = config.services.magickuma.server;
  list =
    type: description: example:
    mkOption {
      type = types.listOf type;
      default = [ ];
      inherit description example;
    };
  indexed =
    name: p:
    lib.imap0 (i: path: {
      inherit path;
      key = "hash-${name}-${toString i}";
    }) p.tokenHashFiles;
  credentials = lib.concatLists (lib.mapAttrsToList indexed cfg.clients);
  statePaths = [
    "/var/lib/magickuma"
    (builtins.dirOf cfg.generatedFile)
  ];
  serverConfig = pkgs.writeText "magickuma-server.json" (
    builtins.toJSON {
      listen = "${
        if lib.hasInfix ":" cfg.listenAddress then "[${cfg.listenAddress}]" else cfg.listenAddress
      }:${toString cfg.port}";
      stateDir = "/var/lib/magickuma";
      inherit (cfg) generatedFile staleAfter;
      readerDir = if cfg.reconciler.enable then "/run/magickuma-reader" else "";
      clients = lib.mapAttrs (
        name: p:
        p
        // {
          tokenHashFiles = map (x: "credential:${x.key}") (indexed name p);
        }
      ) cfg.clients;
    }
  );
in
{
  options.services.magickuma.server = {
    enable = lib.mkEnableOption "MagicKuma receiver";
    package = mkOption {
      type = types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "inputs.magickuma.packages.\${system}.default";
      description = "MagicKuma CLI and service executable.";
    };
    listenAddress = mkOption {
      type = types.str;
      default = "127.0.0.1";
      description = "Loopback IP behind the TLS proxy.";
      example = "::1";
    };
    port = mkOption {
      type = types.port;
      default = 8085;
      description = "Local HTTP port used by the proxy.";
    };
    generatedFile = mkOption {
      type = types.str;
      default = "/var/lib/magickuma-export/snapshot.json";
      description = "Aggregate in a dedicated writable directory.";
    };
    staleAfter = mkOption {
      type = types.str;
      default = "1h";
      description = "Publication age before the freshness probe fails. Existing checks keep running.";
      example = "45m";
    };
    reconciler = {
      enable = lib.mkEnableOption "a dedicated AutoKuma reader for MagicKuma";
      package = lib.mkPackageOption pkgs "autokuma" { };
      environmentFile = mkOption {
        type = types.str;
        description = "Runtime systemd EnvironmentFile containing the upstream Kuma connection settings.";
      };
    };
    clients = mkOption {
      default = { };
      description = "Policies keyed by client ID. Restarting applies grants and queues unauthorized checks for retirement.";
      type = types.attrsOf (
        types.submodule {
          options = {
            tokenHashFiles =
              list types.str
                "Absolute runtime paths to SHA-256 hashes. Restart the receiver after rotation. An empty list revokes publication."
                [ "/run/secrets/web.sha256" ];
            allowedDomains =
              list types.str
                "Exact DNS names or a wildcard for one label. Restrict resolved addresses at the executor."
                [
                  "web.example.org"
                  "*.apps.example.org"
                ];
            allowedNetworks =
              list types.str
                "Canonical IPv4 and IPv6 CIDRs for literal targets. DNS names use allowedDomains independently."
                [
                  "192.0.2.0/24"
                  "2001:db8::/48"
                ];
            allowedPorts =
              list types.port "Allowed HTTP, HTTPS and TCP destination ports. Include default ports explicitly."
                [
                  443
                  22
                ];
            allowedMonitorTypes =
              list types.str "Allow only the needed types from http, keyword, json-query, port and ping."
                [
                  "http"
                  "keyword"
                ];
            unrestricted = mkOption {
              type = types.bool;
              default = false;
              description = "Trust all destinations, ports and implemented types. Quotas and field checks still apply.";
            };
            maxMonitors = mkOption {
              type = types.ints.between 1 10000;
              default = 100;
              description = "Check quota including outstanding retirements.";
            };
            minInterval = mkOption {
              type = types.ints.between 1 86400;
              default = 60;
              description = "Minimum interval in seconds between scheduled checks.";
            };
          };
        }
      );
    };
  };
  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion = lib.all (n: builtins.match "[a-z0-9][a-z0-9-]{0,62}" n != null) (
          builtins.attrNames cfg.clients
        );
        message = "MagicKuma client names must be lowercase IDs.";
      }
      {
        assertion = lib.all (
          x: lib.hasPrefix "/" x.path && !(lib.hasPrefix "/nix/store/" x.path)
        ) credentials;
        message = "MagicKuma hash files must be runtime paths.";
      }
    ];
    users.groups.magickuma-reader = lib.mkIf cfg.reconciler.enable { };
    users.users.magickuma-reader = lib.mkIf cfg.reconciler.enable {
      isSystemUser = true;
      group = "magickuma-reader";
      extraGroups = [ "magickuma" ];
    };
    systemd.services.magickuma-reader = lib.mkIf cfg.reconciler.enable {
      unitConfig = {
        RequiresMountsFor = statePaths ++ [ "/var/lib/magickuma-autokuma" ];
        ConditionPathExists = "/var/lib/magickuma/magickuma-state-v1";
      };
      description = "AutoKuma reader for immutable MagicKuma snapshots";
      wantedBy = [ "multi-user.target" ];
      after = [
        "network-online.target"
        "magickuma-server.service"
      ];
      environment.AUTOKUMA__DATA_PATH = "/var/lib/magickuma-autokuma";
      serviceConfig = {
        User = "magickuma-reader";
        Group = "magickuma";
        StateDirectory = "magickuma-autokuma";
        StateDirectoryMode = "0700";
        RuntimeDirectory = "magickuma-reader";
        RuntimeDirectoryMode = "0750";
        WorkingDirectory = "/var/lib/magickuma-autokuma";
        EnvironmentFile = cfg.reconciler.environmentFile;
        ExecStart = lib.escapeShellArgs [
          (lib.getExe cfg.package)
          "run-autokuma"
          "-snapshot"
          cfg.generatedFile
          "-program"
          (lib.getExe cfg.reconciler.package)
          "-work-dir"
          "/run/magickuma-reader"
        ];
        Restart = "always";
        RestartSec = "5s";
        KillMode = "mixed";
        TimeoutStopSec = "25s";
        ProtectSystem = "strict";
        ProtectHome = true;
        PrivateTmp = true;
        NoNewPrivileges = true;
        UMask = "0077";
      };
    };
    users.groups.magickuma = { };
    users.users.magickuma = {
      isSystemUser = true;
      group = "magickuma";
    };
    environment.systemPackages = [ cfg.package ];
    # Evaluate from the proposed flake before switch-to-configuration.
    system.build.magickumaPreview = pkgs.writeShellScript "magickuma-preview" ''
      exec ${pkgs.systemd}/bin/systemd-run --wait --pipe --collect \
        -p User=magickuma -p Group=magickuma -p ProtectSystem=strict \
        ${lib.escapeShellArgs (map (x: "--property=LoadCredential=${x.key}:${x.path}") credentials)} \
        ${lib.getExe cfg.package} validate -config ${serverConfig}
    '';
    # Explicitly started by the administrator once. Never initialize on boot.
    systemd.services.magickuma-init = {
      description = "Initialize MagicKuma storage";
      unitConfig.RequiresMountsFor = statePaths;
      serviceConfig = {
        Type = "oneshot";
        User = "magickuma";
        Group = "magickuma";
        StateDirectory = [
          "magickuma"
          "magickuma-export"
        ];
        StateDirectoryMode = "0750";
        LoadCredential = map (x: "${x.key}:${x.path}") credentials;
        ExecStart = "${lib.getExe cfg.package} init -config ${serverConfig}";
        UMask = "0077";
        NoNewPrivileges = true;
        ProtectSystem = "strict";
        ProtectHome = true;
      };
    };
    systemd.services.magickuma-validate = {
      description = "Preview MagicKuma policy changes with runtime credentials";
      unitConfig.RequiresMountsFor = statePaths;
      serviceConfig = {
        Type = "oneshot";
        User = "magickuma";
        Group = "magickuma";
        LoadCredential = map (x: "${x.key}:${x.path}") credentials;
        ExecStart = "${lib.getExe cfg.package} validate -config ${serverConfig}";
        ProtectSystem = "strict";
        ProtectHome = true;
        NoNewPrivileges = true;
      };
    };
    systemd.services.magickuma-server = {
      unitConfig = {
        RequiresMountsFor = statePaths;
        ConditionPathExists = "/var/lib/magickuma/magickuma-state-v1";
      };
      description = "MagicKuma publication receiver";
      wantedBy = [ "multi-user.target" ];
      serviceConfig = {
        User = "magickuma";
        Group = "magickuma";
        StateDirectory = [
          "magickuma"
          "magickuma-export"
        ];
        StateDirectoryMode = "0750";
        LoadCredential = map (x: "${x.key}:${x.path}") credentials;
        ExecStart = "${lib.getExe cfg.package} serve -config ${serverConfig}";
        Restart = "on-failure";
        RestartSec = "5s";
        ProtectSystem = "strict";
        ProtectHome = true;
        PrivateTmp = true;
        PrivateDevices = true;
        NoNewPrivileges = true;
        CapabilityBoundingSet = "";
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectControlGroups = true;
        RestrictSUIDSGID = true;
        ReadWritePaths = [ (builtins.dirOf cfg.generatedFile) ];
        RestrictAddressFamilies = [
          "AF_UNIX"
          "AF_INET"
          "AF_INET6"
        ];
        UMask = "0027";
      };
    };
  };
}
