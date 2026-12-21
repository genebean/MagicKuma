# Changelog

## Unreleased

## v0.1.0

First release of MagicKuma for distributed, declarative monitoring with AutoKuma 2.0.0 and Uptime Kuma 2.5.13. Supported checks include HTTP, keyword, JSON query, TCP port and ping.

### Installation

- Pin the flake with `github:genebean/MagicKuma/v0.1.0`.
- Choose a Linux amd64, Linux arm64 or macOS Apple Silicon archive and verify it against SHA256SUMS before installation.
- Pull `ghcr.io/genebean/magickuma:v0.1.0` on Linux amd64 or arm64. Run AutoKuma and Uptime Kuma separately.

See the [installation guide](https://github.com/genebean/MagicKuma/blob/v0.1.0/docs/install.md) for commands and persistent storage requirements.

### Features

- Accept complete HTTPS publications with per-client policies, rotating tokens, stable identities and last-known-good state.
- Provide standalone Go commands and NixOS modules for the publisher, receiver and AutoKuma.
- Inspect stale clients, preview policy changes and acknowledge retirements over local administration. Run `magickuma doctor --verbose` to diagnose failures.
- Export Prometheus metrics with optional reader observations. Include Grafana dashboards and alert examples tested with Prometheus and VictoriaMetrics.

### Before upgrading a development installation

Back up the complete receiver state, AutoKuma ownership database and Kuma history. Follow the [initialization and recovery instructions](https://github.com/genebean/MagicKuma/blob/v0.1.0/docs/runbook.md). A pre-marker installation requires explicit adoption. Existing markers gain an inventory of persisted clients. Earlier builds that only understand a single-line marker require a matching backup for rollback. A missing check continues to run until explicitly paused in Kuma.
