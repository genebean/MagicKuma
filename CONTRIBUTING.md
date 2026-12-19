# Contributing

Open an issue describing the operator problem, expected behavior and how to reproduce it. Use synthetic inputs. Remove credentials, real destinations and private logs. Report sensitive issues privately to the maintainer.

Use a focused branch from main. Include a failing example or regression test, the smallest clear fix and any changed operator instructions. Explain what you tested in the pull request. Read [the design decisions](docs/decisions.md) before changing publication, storage or reader behavior.

Start with these commands from the repository root using a supported Go toolchain.

```sh
gofmt -l cmd internal
go vet ./...
go test -race -count=1 -shuffle=on -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
```

The [integration guide](docs/testing.md) explains how to run the disposable fixtures. Never point them at a production account. Update the changelog for user-visible behavior. Follow the commit and testing conventions in [AGENTS.md](AGENTS.md). Contributions use the repository's Apache-2.0 license.
