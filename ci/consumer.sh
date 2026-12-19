#!/usr/bin/env bash
# Evaluate two independent consumers without access to any deployment repository.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
rev=$(jq -r .nodes.nixpkgs.locked.rev flake.lock)
cat > "$work/flake.nix" <<NIX
{
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/$rev";
  inputs.magickuma.url = "path:$PWD";
  inputs.magickuma.inputs.nixpkgs.follows = "nixpkgs";
  outputs = inputs@{ nixpkgs, magickuma, ... }:
    let
      examples = import (magickuma.outPath + "/examples/nixos.nix");
      system = module: nixpkgs.lib.nixosSystem {
        system = "x86_64-linux";
        specialArgs = { inherit inputs; };
        modules = [ module { system.stateVersion = "26.05"; } ];
      };
    in {
      nixosConfigurations.web = system examples.client;
      nixosConfigurations.monitor = system examples.server;
    };
}
NIX
cd "$work"
nix eval --raw .#nixosConfigurations.web.config.systemd.services.magickuma-publish.serviceConfig.ExecStart | grep -q 'publish'
nix eval --raw .#nixosConfigurations.monitor.config.systemd.services.magickuma-server.serviceConfig.ExecStart | grep -q 'serve'
