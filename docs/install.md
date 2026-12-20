# Install MagicKuma

The commands below target v0.1.0. Check [GitHub Releases](https://github.com/genebean/MagicKuma/releases) for publication before using them. To test an unreleased checkout, use `nix run . -- version` or [build from source](operations.md).

All packages provide the same MagicKuma executable. The receiver needs persistent storage and a TLS reverse proxy. The dedicated reader needs AutoKuma and its own persistent data directory. Only the reader needs Uptime Kuma credentials. A publisher can also use [curl](api.md).

## Nix flake

Add the input to your own flake. The second line uses your existing nixpkgs pin.

```nix
inputs.magickuma.url = "github:genebean/MagicKuma/v0.1.0";
inputs.magickuma.inputs.nixpkgs.follows = "nixpkgs";
```

Import `inputs.magickuma.nixosModules.client` on each publishing host and `inputs.magickuma.nixosModules.server` on the receiver. Use the [two host example](../examples/nixos.nix) and [first installation steps](runbook.md#first-installation). Keep credential files outside the Nix store.

To run just the CLI on Linux or Apple Silicon, use `nix run github:genebean/MagicKuma/v0.1.0 -- version`. The flake reports the version plus a short revision, such as `v0.1.0+abcdef0`. Your lock file records the precise source commit.

## Standalone archives

| Host | Archive |
| --- | --- |
| Linux x86_64 | magickuma-v0.1.0-linux-amd64.tar.gz |
| Linux aarch64 | magickuma-v0.1.0-linux-arm64.tar.gz |
| macOS Apple Silicon | magickuma-v0.1.0-darwin-arm64.tar.gz |

Run the following in a new empty directory. Set the platform to match your machine. The checksum verifies the selected download against the release manifest.

```sh
(
  set -eu
  platform=linux-amd64
  tag=v0.1.0
  base="https://github.com/genebean/MagicKuma/releases/download/$tag"
  archive="magickuma-$tag-$platform.tar.gz"
  curl -fL "$base/$archive" -o "$archive"
  curl -fL "$base/SHA256SUMS" -o SHA256SUMS
  expected=$(awk -v name="$archive" '$2 == name {print $1}' SHA256SUMS)
  case "$platform" in
    darwin-*) actual=$(shasum -a 256 "$archive") ;;
    linux-*) actual=$(sha256sum "$archive") ;;
  esac
  test "$expected" = "${actual%% *}" || { echo 'Checksum mismatch' >&2; exit 1; }
  tar -xzf "$archive" magickuma
  ./magickuma version
)
```

Expect `v0.1.0`. Install the verified executable in your PATH and follow [standalone operation](operations.md). Linux is the tested service platform. The macOS package targets CLI use.

## Container

Use an exact release tag. Docker selects Linux amd64 or arm64 for the host.

```sh
image=ghcr.io/genebean/magickuma:v0.1.0
docker pull "$image"
docker run --rm "$image" version
```

The image runs as UID and GID 65532. For a Linux receiver, adapt [server.json](../examples/server.json) and provision its hash file first. Use dedicated writable host directories owned by 65532 for state and export. Grant the reader group read and traverse access to the export only. The example shares the Linux host network so a host TLS proxy can reach the receiver on loopback.

```sh
receiver() {
  docker run --rm --network host \\
    -v /etc/magickuma/server.json:/etc/magickuma/server.json:ro \\
    -v /run/secrets/web.sha256:/run/secrets/web.sha256:ro \\
    -v /var/lib/magickuma:/var/lib/magickuma \\
    -v /var/lib/magickuma-export:/var/lib/magickuma-export \\
    "$image" "$@" -config /etc/magickuma/server.json
}
```

After checking the storage mounts, run `receiver init` once for a new installation. Run `receiver serve` under supervision. Never put initialization in an automatic restart loop. Follow [reader setup and recovery](operations.md) to connect the separate AutoKuma process and confirm the first check in Kuma.
