#!/usr/bin/env bash
set -euo pipefail
version=2.0.3
digest=08300905d9c526a19712779ba05084a734ed9fdcc633da72a8ec4a708a6ba2ac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
asset="betterleaks_${version}_linux_x64.tar.gz"
curl --fail --silent --show-error --location --retry 3 \
  "https://github.com/betterleaks/betterleaks/releases/download/v$version/$asset" -o "$work/$asset"
(cd "$work" && printf '%s  %s\n' "$digest" "$asset" | sha256sum -c -)
tar -xzf "$work/$asset" -C "$work" betterleaks
# Git mode scans every checked-out ref. Use an exact tracked tree for the
# filesystem pass so compressed Git objects are never parsed as plain files.
unset BETTERLEAKS_ANALYZE BETTERLEAKS_VALIDATE
"$work/betterleaks" git --redact --validate=false .
git checkout-index --all --prefix="$work/tracked/"
"$work/betterleaks" fs --redact --validate=false "$work/tracked"
