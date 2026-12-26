#!/bin/sh
set -eu

WORK="/work"
STAGE="$WORK/.stage"
CACHE="$WORK/.cache"
mkdir -p "$STAGE/usr/local/bin" "$STAGE/etc/linsder/tle" "$CACHE/src"

. "$WORK/build/versions.env"

# The native SDR tools take ~15 min to compile and rarely change. Their result (.stage) is
# reused when nothing that affects them changed; linsderd is always rebuilt.
STAMP="$WORK/.stage-native.stamp"
ARCH="$(apk --print-arch)"
case "$ARCH" in
	x86_64)  GO_ENV="GOARCH=amd64 GOAMD64=v1"; CF_ARCH=amd64 ;;
	x86)     GO_ENV="GOARCH=386 GO386=sse2";   CF_ARCH=386 ;;
	aarch64) GO_ENV="GOARCH=arm64";            CF_ARCH=arm64 ;;
	*) echo "ERROR: no Linsder build for $ARCH" >&2; exit 1 ;;
esac
VERSION="${LINSDER_VERSION:-$(date -u +%Y%m%d)}"
NATIVE_KEY="$ARCH $(cat "$WORK/build/versions.env" "$WORK/build/build-native.sh" "$WORK"/tools/js8decode/* "$WORK"/tools/hfdecoders/*.c "$WORK"/tools/hfdecoders/*.h "$WORK"/tools/hfdecoders/CMakeLists.txt | sha256sum | cut -d' ' -f1)"
REUSE_NATIVE=0
if [ "$(cat "$STAMP" 2>/dev/null)" = "$NATIVE_KEY" ] && [ -x "$STAGE/usr/local/bin/readsb" ]; then
	REUSE_NATIVE=1
	echo "==> Reusing previously compiled native tools"
else
	rm -rf "$STAMP" "$STAGE"
	mkdir -p "$STAGE/usr/local/bin" "$STAGE/etc/linsder/tle"
	: > "$WORK/.stage-apks.txt"
fi
rm -f "$WORK/.stage-runtime-deps.txt"

apk update

want_apk() {
	if apk search -q -x "$1" 2>/dev/null | grep -qx "$1"; then
		echo "$1"
	fi
}

. "$WORK/build/build-native.sh"

if [ "$REUSE_NATIVE" = "1" ]; then
	apk add --no-cache go pax-utils binutils curl
else
	build_native
	echo "$NATIVE_KEY" > "$STAMP"
fi

mkdir -p "$STAGE/usr/local/share/licenses/linsder"
cp "$WORK/LICENSE" "$WORK/THIRD_PARTY.md" "$STAGE/usr/local/share/licenses/linsder/"

# The station program
echo "==> Building linsderd $VERSION for $ARCH"
(
	cd "$WORK/server"
	# shellcheck disable=SC2086
	env CGO_ENABLED=0 GOOS=linux $GO_ENV go build \
		-buildvcs=false -trimpath \
		-ldflags "-s -w -X github.com/linsderos/linsder/server/internal/api.Version=$VERSION" \
		-o "$STAGE/usr/local/bin/linsderd" ./cmd/linsderd
	# shellcheck disable=SC2086
	env CGO_ENABLED=0 GOOS=linux $GO_ENV go build \
		-buildvcs=false -trimpath \
		-ldflags "-s -w" \
		-o "$STAGE/usr/local/bin/linsder-cli" ./cmd/linsder-cli
	ln -sf linsder-cli "$STAGE/usr/local/bin/linsder"
)

# Pre-seed satellite TLEs for offline first boot (non-fatal if CelesTrak is busy)
for catnr in 57166 59051 25544; do
	curl -fsSL --max-time 15 "https://celestrak.org/NORAD/elements/gp.php?CATNR=${catnr}&FORMAT=TLE" \
		-o "$STAGE/etc/linsder/tle/${catnr}.txt" || rm -f "$STAGE/etc/linsder/tle/${catnr}.txt"
done

# Slim stage: remove headers, static libs, docs, cmake metadata (keep satdump share/lib!)
rm -rf "$STAGE/usr/local/include" \
       "$STAGE/usr/local/share/man" \
       "$STAGE/usr/local/share/doc" \
       "$STAGE/usr/local/lib/cmake" \
       "$STAGE/usr/local/lib/pkgconfig"
find "$STAGE/usr/local/lib" -name '*.a' -delete 2>/dev/null || true

# Strip ELF files
find "$STAGE/usr/local" -type f | while IFS= read -r f; do
	case "$f" in
		*.so*)
			strip --strip-unneeded "$f" 2>/dev/null || true
			;;
		*)
			if [ -x "$f" ]; then
				strip --strip-unneeded "$f" 2>/dev/null || true
			fi
			;;
	esac
done


# Log CLI help output so flags are verified in CI
echo "=== acarsdec -h ==="
LD_LIBRARY_PATH="$STAGE/usr/local/lib:/usr/local/lib" "$STAGE/usr/local/bin/acarsdec" -h 2>&1 || true
echo "=== satdump --help ==="
LD_LIBRARY_PATH="$STAGE/usr/local/lib:/usr/local/lib" "$STAGE/usr/local/bin/satdump" --help 2>&1 | head -40 || true
echo "=== readsb --help ==="
LD_LIBRARY_PATH="$STAGE/usr/local/lib:/usr/local/lib" "$STAGE/usr/local/bin/readsb" --help 2>&1 | head -30 || true

# Resolve exact runtime shared-library dependencies via scanelf -> apk packages
echo "==> Resolving runtime shared-library dependencies"
PROVIDED=$(find "$STAGE" -name '*.so*' -exec basename {} \; | sort -u)
NEEDED=$(scanelf -nRBF '%n#F' "$STAGE" | awk '{print $1}' | tr ',' '\n' | grep -v '^$' | sort -u)
DEPS=""
for soname in $NEEDED; do
	case "$soname" in
		libc.musl-*|ld-musl-*) continue ;;
	esac
	if printf '%s\n' "$PROVIDED" | grep -qx "$soname"; then
		continue
	fi
	pkg=$(apk search -q --exact "so:${soname}" 2>/dev/null | head -n1 || true)
	if [ -z "$pkg" ]; then
		pkg=$(apk info -W "/usr/lib/${soname}" 2>/dev/null | awk '{print $NF}' | sed 's/-[0-9].*//' || true)
	fi
	if [ -z "$pkg" ]; then
		echo "ERROR: Cannot map runtime soname '$soname' to an Alpine package!" >&2
		exit 1
	fi
	DEPS="$DEPS
$pkg"
done
printf '%s\n' "$DEPS" | grep -v '^$' | sort -u > "$WORK/.stage-runtime-deps.txt"
echo "==> Runtime deps:"
cat "$WORK/.stage-runtime-deps.txt"
echo "==> Stage size:"
du -sh "$STAGE" "$STAGE/usr/local/bin" "$STAGE/usr/local/share" 2>/dev/null || true
