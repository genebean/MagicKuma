# Changelog

## Unreleased

- Accept complete HTTPS publications with per-client policies, rotating tokens, stable identities and last-known-good state.
- Provide standalone Go commands and NixOS modules for the publisher, receiver and AutoKuma.
- Inspect stale clients, preview policy changes and acknowledge retirements over local administration. Run `magickuma doctor --verbose` to diagnose failures.
- Export Prometheus metrics with optional reader observations. Include Grafana dashboards and alert examples tested with Prometheus and VictoriaMetrics.

### Before upgrading a development installation

Back up the complete receiver state, AutoKuma ownership database and Kuma history. Follow the [initialization and recovery instructions](docs/runbook.md). A pre-marker installation requires explicit adoption. Existing markers gain an inventory of persisted clients. Earlier builds that only understand a single-line marker require a matching backup for rollback. A missing check continues to run until explicitly paused in Kuma.
