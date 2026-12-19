{ self }:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  inherit (lib) mkOption types;
  cfg = config.services.magickuma.client;
  manifest = pkgs.writeText "magickuma-manifest.json" (
    builtins.toJSON {
      schemaVersion = 1;
      inherit (config.monitoring.magickuma) monitors;
    }
  );
  enqueue = "${pkgs.systemd}/bin/systemctl --no-block start magickuma-publish.service";
in
{
  options.monitoring.magickuma.monitors = mkOption {
    type = types.attrsOf (types.attrsOf (pkgs.formats.json { }).type);
    default = { };
    description = "Native monitor declarations. These values enter the Nix store.";
  };
  options.services.magickuma.client = {
    enable = lib.mkEnableOption "MagicKuma snapshot publication";
    package = mkOption {
      type = types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "inputs.magickuma.packages.\${system}.default";
      description = "MagicKuma CLI and service executable.";
    };
    url = mkOption {
      type = types.strMatching "https://[^/]+/?";
      description = "Receiver HTTPS origin.";
    };
    tokenFile = mkOption {
      type = types.str;
      description = "Absolute path to the runtime token.";
    };
    interval = mkOption {
      type = types.str;
      default = "15min";
      description = "Systemd timer interval after each publication.";
      example = "10min";
    };
    jitter = mkOption {
      type = types.str;
      default = "90s";
      description = "Maximum random timer delay to spread requests across hosts.";
      example = "30s";
    };
    retryDelay = mkOption {
      type = types.str;
      default = "1min";
      description = "Retry delay for transient publication errors.";
      example = "2min";
    };
    triggerServices = mkOption {
      type = types.listOf (types.strMatching "[a-zA-Z0-9_@.-]+[.]service");
      default = [ ];
      description = "Queue a non-blocking publication after these units start or restart.";
      example = [ "nginx.service" ];
    };
  };
  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion = lib.hasPrefix "/" cfg.tokenFile && !(lib.hasPrefix "/nix/store/" cfg.tokenFile);
        message = "MagicKuma tokenFile must name an absolute runtime file outside the Nix store.";
      }
    ];
    systemd.services = lib.mkMerge [
      {
        magickuma-publish = {
          after = [ "network-online.target" ];
          wants = [ "network-online.target" ];
          startLimitIntervalSec = 0;
          serviceConfig = {
            Type = "oneshot";
            DynamicUser = true;
            NoNewPrivileges = true;
            ProtectSystem = "strict";
            ProtectHome = true;
            PrivateTmp = true;
            LoadCredential = "token:${cfg.tokenFile}";
            ExecStart = lib.escapeShellArgs [
              (lib.getExe cfg.package)
              "publish"
              "-url"
              cfg.url
              "-manifest"
              "${manifest}"
              "-token-file"
              "%d/token"
            ];
            Restart = "on-failure";
            RestartPreventExitStatus = [
              2
              3
            ];
            RestartSec = cfg.retryDelay;
          };
        };
        # The activation unit remains active, giving switch-to-configuration
        # something to restart even after the network oneshot has exited.
        magickuma-manifest = {
          wantedBy = [ "multi-user.target" ];
          restartTriggers = [ manifest ];
          serviceConfig = {
            Type = "oneshot";
            RemainAfterExit = true;
            ExecStart = enqueue;
          };
        };
      }
      (lib.genAttrs (map (lib.removeSuffix ".service") cfg.triggerServices) (_: {
        serviceConfig.ExecStartPost = lib.mkAfter [ "-+${enqueue}" ];
      }))
    ];
    systemd.timers.magickuma-publish = {
      wantedBy = [ "timers.target" ];
      timerConfig = {
        OnBootSec = "1min";
        OnUnitInactiveSec = cfg.interval;
        RandomizedDelaySec = cfg.jitter;
        Unit = "magickuma-publish.service";
      };
    };
  };
}
