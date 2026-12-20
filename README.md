# MagicKuma

Distributed, declarative monitoring for Uptime Kuma.

A host can publish the checks for its own services, even when another team runs monitoring and the two hosts use different configuration repositories. An administrator assigns the host a token and limits which destinations and monitor types it may declare. The last accepted configuration survives a publishing host going offline.

MagicKuma accepts HTTPS snapshots. AutoKuma synchronizes the definitions into Uptime Kuma. Uptime Kuma runs the checks and holds their history. Only the reconciler needs Kuma credentials.

**AI authorship.** OpenAI Codex (GPT-6) produced the initial implementation, tests, and documentation from requirements and design decisions supplied by the maintainer. Agent-authored commits identify the model in a co-author trailer.

## Start here

- [Choose the Nix flake, a standalone binary or the container](docs/install.md)
- [Add a host, verify a check or recover from an alert](docs/runbook.md)
- [NixOS client and server](examples/nixos.nix) and [flake configuration](docs/configuration.md)
- [Standalone installation](docs/operations.md) and [publication with curl](docs/api.md)

## Try it

From a checkout with Go installed, run the following commands. The first two build the CLI and validate a sample monitor locally. The third creates the publisher token and its receiver-side hash in a private directory outside the checkout.

```sh
go build -o magickuma ./cmd/magickuma
./magickuma validate -manifest examples/monitors.json
secrets=$(mktemp -d) || exit 1
./magickuma token generate -token-file "$secrets/web.token" -hash-file "$secrets/web.sha256"
printf 'Credential directory: %s\n' "$secrets"
```

Transfer the raw token to the publisher and the hash to the receiver. Follow the installation guide for your platform before initializing storage. Keep the files in your secret manager and remove temporary copies after provisioning. AutoKuma 2.0.0 and Uptime Kuma 2.5.13 have been tested together with a disposable Linux instance. An empty publication withdraws the declaration and flags the running check for explicit retirement, preserving its history.

- [Standalone setup, supported checks, rotation and retirement](docs/operations.md)
- [Example server configuration](examples/server.json)
- [Example JSON-query monitor](examples/monitors.json)
- [Live integration test](docs/testing.md)

## Project documents

- [Upstream compatibility and architecture](docs/architecture.md)
- [Security and operating assumptions](docs/security.md) and [pre-release security audit](docs/security-audit.md)
- [Publication protocol](docs/api.md)
- [Native and NixOS configuration](docs/configuration.md) and [client/server flake example](examples/nixos.nix)
- [Implementation dependencies and acceptance tests](docs/plan.md)

Apache-2.0. This repository is under development.

## Monitor MagicKuma itself

Run `sudo magickuma doctor --verbose` on the receiver. See [Grafana dashboards, Prometheus and VictoriaMetrics alerts, and VictoriaLogs queries](docs/observability.md).

Keep the receiver's health and readiness checks in central AutoKuma configuration or create them directly in Uptime Kuma. They use the real HTTPS endpoint without a publishing credential. An optional freshness probe detects missed publications. [Central monitor examples](examples/central-monitors) · [Probe meanings and proxy configuration](docs/operations.md#monitor-the-receiver-from-uptime-kuma)

## Project maintenance

[Changes and upgrades](CHANGELOG.md) · [Contribute](CONTRIBUTING.md) · [Review and release](MAINTAINERS.md) · [Design decisions](docs/decisions.md)
