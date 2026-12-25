#!/bin/sh
# Runs inside an Alpine container of the wanted processor type. See ../build.sh.
#   LINSDER_TARGETS  rpi, boards (space separated, ARM only)
#   LINSDER_VERSION  shown in the web page and in the file names
set -eu
sh /work/build/build-apps.sh
sh /work/build/build-image.sh
