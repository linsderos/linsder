#!/bin/sh
# Collects the exact sources of the programs that build-native.sh compiled, for the release page.
set -eu
cd "$(dirname "$0")/.."
VERSION="${LINSDER_VERSION:-$(date -u +%Y%m%d)}"
[ -d .cache/src ] || { echo "nothing was compiled in this folder" >&2; exit 1; }
mkdir -p dist
tar -cJf "dist/linsder-$VERSION-sources.tar.xz" --exclude=.git -C .cache/src .
ls -lh "dist/linsder-$VERSION-sources.tar.xz"
