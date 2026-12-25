#!/bin/sh
# Builds Linsder images with Docker. Results go to dist/.
#   ./build.sh            64-bit PCs
#   ./build.sh x86        32-bit PCs
#   ./build.sh arm64      Raspberry Pi and other 64-bit ARM boards (quick only on an ARM computer)
# Copy config/linsder.conf.example to config/linsder.conf to build your own settings in.
set -eu
cd "$(dirname "$0")"
. ./build/versions.env
case "${1:-x86_64}" in
	x86_64|amd64) platform=linux/amd64 ;;
	x86|i386|386) platform=linux/386 ;;
	arm64|aarch64) platform=linux/arm64 ;;
	*) echo "usage: $0 [x86_64|x86|arm64]" >&2; exit 1 ;;
esac
exec docker run --rm --platform "$platform" -v "$PWD":/work -w /work \
	-e LINSDER_VERSION -e LINSDER_TARGETS "alpine:${ALPINE_VER}" sh build/build-in-alpine.sh
