#!/bin/sh
# Collects the exact sources of the programs that build-native.sh compiled, for the release page.
set -eu
cd "$(dirname "$0")/.."
[ -d .cache/src ] || { echo "nothing was compiled in this folder" >&2; exit 1; }
tar -cJf .sources.tar.xz --exclude=.git -C .cache/src .
ls -lh .sources.tar.xz
