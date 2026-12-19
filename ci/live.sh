#!/usr/bin/env bash
set -euo pipefail
project=$(pwd)
kuma_version=2.5.13
autokuma_version=2.0.0
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
source_dir="$work/uptime-kuma"
mkdir "$source_dir"
curl --fail --silent --show-error --location --retry 3 \
  "https://codeload.github.com/louislam/uptime-kuma/tar.gz/949f45d0deb5a2d16631e8b4cf1c3e0ac25a8b05" |
  tar -xz --strip-components=1 -C "$source_dir"
test "$(node -p "require('$source_dir/package.json').version")" = "$kuma_version"
curl --fail --silent --show-error --location --retry 3 \
  "https://github.com/louislam/uptime-kuma/releases/download/$kuma_version/dist.tar.gz" -o "$work/dist.tar.gz"
(cd "$work" && echo '1b31b32c0973ddab317f1cad577bc4a24f5de836b325c1679cfdedb84ef1bc55  dist.tar.gz' | sha256sum -c -)
tar -xzf "$work/dist.tar.gz" -C "$source_dir"
(cd "$source_dir" && npm ci --omit=dev --no-audit --no-fund)
curl --fail --silent --show-error --location --retry 3 \
  "https://github.com/BigBoot/AutoKuma/releases/download/v$autokuma_version/autokuma-linux" -o "$work/autokuma"
(cd "$work" && echo '844c3e7be680a7b4216e80148635316bf156dde706c9cea3b039c4b00edea286  autokuma' | sha256sum -c -)
chmod +x "$work/autokuma"
go build -o "$work/magickuma" ./cmd/magickuma
KUMA_SOURCE="$source_dir" AUTOKUMA="$work/autokuma" MAGICKUMA="$work/magickuma" node "$project/tests/live.cjs"
