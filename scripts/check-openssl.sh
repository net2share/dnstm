#!/usr/bin/env bash
# Fails when the slipstream binaries this dnstm installs include an older
# OpenSSL than the latest release of the same series. System updates do not
# reach that copy: see "OpenSSL in slipstream" in docs/DEVELOPMENT.md.
set -euo pipefail

cd "$(dirname "$0")/.."
repo="https://github.com/net2share/slipstream-rust-build"

pin=$(awk '/^\tBinarySlipstreamServer: \{/ {found = 1} found && /PinnedVersion:/ {gsub(/[",]/, "", $2); print $2; exit}' internal/binary/binary.go)
if [[ ! "$pin" =~ ^v[0-9.]+$ ]]; then
  echo "Cannot find slipstream-server's pinned version in internal/binary/binary.go" >&2
  exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

status=0
for arch in amd64 arm64; do
  file="$tmp/slipstream-server-$arch"
  curl -sSfL --retry 3 -o "$file" "$repo/releases/download/$pin/slipstream-server-linux-$arch"
  included=$(grep -aoE 'OpenSSL [0-9]+\.[0-9]+\.[0-9]+[a-z]* ' "$file" | sort -u | cut -d' ' -f2 || true)
  if [[ ! "$included" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "slipstream-server $pin ($arch): cannot tell its OpenSSL version, found: ${included:-none}" >&2
    exit 1
  fi
  series=${included%.*}
  latest=$(git ls-remote --tags --refs https://github.com/openssl/openssl "openssl-$series.*" |
    sed -nE 's|.*/openssl-([0-9]+\.[0-9]+\.[0-9]+)$|\1|p' | sort -V | tail -n 1)
  if [[ -z "$latest" ]]; then
    echo "Cannot find the latest OpenSSL $series release" >&2
    exit 1
  fi
  echo "slipstream-server $pin ($arch): OpenSSL $included, latest $series release: $latest"
  if [[ "$included" != "$latest" ]]; then
    status=1
  fi
done

if ((status)); then
  echo "Outdated: release slipstream-rust-build with the latest OpenSSL, then pin that release in dnstm and release dnstm." >&2
fi
exit "$status"
