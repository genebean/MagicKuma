# Verification

Run these commands from the repository root. CI requires at least 90% combined Go statement coverage. The race suite needs TCP loopback, Unix sockets and permission to start temporary child processes.

```sh
go vet ./...
go test -race -shuffle=on -count=1 -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
bash ci/live.sh
nix build -L --no-link .#checks.x86_64-linux.publication
```

The live wrapper fetches the pinned upstream sources and verifies the release artifact checksums. Run it on Linux amd64 with Go, Node, npm, curl, tar and OpenSSL. The NixOS command needs a Linux runner with KVM.

The live fixture creates fresh loopback services, certificates, accounts and state. It uses only the Kuma Socket.IO interface and runs the released AutoKuma executable. It verifies the real numeric monitor ID, zero redirects, recoverable state, retained checks and coexistence with a manual monitor.

To use locally provisioned upstream builds instead, set KUMA_SOURCE to a checkout of louislam/uptime-kuma at 2.5.13 with production npm dependencies and the matching release dist installed. Set AUTOKUMA to BigBoot/AutoKuma v2.0.0's Linux executable and MAGICKUMA to the built CLI. Run node tests/live.cjs. Node, openssl and a loopback-capable Linux environment are required. The fixture prints the location of its disposable logs on failure. Treat those logs and its files as private.

The flake pins the nixpkgs revision for packaging and VM evaluation. The live fixture pins the upstream pair independently so consumer nixpkgs overrides cannot silently redefine the compatibility claim.

GitHub Actions runs formatting, module consistency, go vet and cross-compilation first. Race tests run next. The live upstream and multi-node NixOS jobs depend on the unit job. Each test job publishes JUnit XML and a job summary. Go results name individual cases. The live and VM reports each wrap a suite invocation. Read the corresponding job log for the failing integration step. Go coverage is available beside the unit report. Fork PRs need only read permission. The flake VM requires a Linux runner with KVM.

The static job also scans the complete checkout with Betterleaks v2.0.3 and runs govulncheck against the Go source. Betterleaks uses redacted output with live credential validation disabled. The secret-scan JUnit artifact contains only the result and duration. The image job extracts the shipped executable and runs binary-mode govulncheck against it.


## What the integration checks prove

- The Go suite uses a real HTTPS proxy, a running receiver and a separate owner-only socket. It checks revoked credentials, invalid proxy receipts, pending retirement, offline isolation, failed writes and startup recovery. Reader tests launch disposable child processes and verify generation replacement and cleanup.
- The multi-machine test runs nginx, the publisher, the receiver, the dedicated reader, AutoKuma 2.0.0 and Uptime Kuma 2.5.13 from the locked nixpkgs revision. It provisions throwaway credentials, checks the monitor ID through Kuma, kills the reader supervisor, rotates and revokes publisher credentials, changes a NixOS generation, removes storage and verifies recovery.
- The standalone fixture uses independently pinned release artifacts. It checks a real HTTP request, a JSON-query assertion configuration, monitor edits, manual coexistence and history-preserving retirement. A passing publication receipt alone cannot satisfy these assertions.

CI draws a numeric Go shuffle seed for each run and prints the exact replay command before gotestsum. Local `-shuffle=on` selects a fresh seed. Use the printed number to reproduce a failure. Race detection remains enabled and `-count=1` bypasses the test result cache.

The live job creates state with the pinned pre-release #21 binary, then restores and modifies it with the candidate binary. Set PRIOR_RECEIVER to an absolute path to reproduce this locally. The VM job uses two independent publishers with overlapping local IDs, fills a disposable export volume, restarts Kuma independently and restores a cold backup to a fresh guest. It checks the original heartbeat timestamp as well as the monitor ID. See [metrics testing](observability.md#test-the-queries) for the independent dashboard job.

The live revocation scenario removes a network grant while preserving the publisher token. It verifies the preview leaves the export intact, then checks that restart withdraws the monitor from the reader, reports pending retirement and rejects the destination under a fresh ID. Kuma retains the active check until the test operator pauses it. Acknowledging that pause restores readiness. The same token can still publish an empty snapshot. This distinction matters for incident response. To stop traffic immediately, pause the check or block egress at the executor.
