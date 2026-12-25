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
NATIVE_KEY="$ARCH $(cat "$WORK/build/versions.env" "$WORK/build/build-apps.sh" "$WORK"/tools/js8decode/* | sha256sum | cut -d' ' -f1)"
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

build_native() {
# Build dependencies (Alpine 3.23 uses libvolk-dev; skip any optional names missing)
BUILD_PKGS=""
for p in build-base cmake samurai git pkgconf linux-headers libusb-dev fftw-dev libvolk-dev \
         nng-dev zstd-dev jemalloc-dev libpng-dev libjpeg-turbo-dev tiff-dev \
         curl-dev sqlite-dev ncurses-dev zlib-dev alsa-lib-dev go pax-utils curl \
         libxml2-dev jansson-dev bzip2-dev openssl-dev python3; do
	found=$(want_apk "$p" || true)
	[ -n "$found" ] && BUILD_PKGS="$BUILD_PKGS $found"
done
echo "==> Installing build dependencies:$BUILD_PKGS"
apk add --no-cache $BUILD_PKGS
for req in gcc g++ cmake ninja git go pkg-config scanelf python3; do
	command -v "$req" >/dev/null 2>&1 || { echo "ERROR: required tool '$req' missing after apk add!" >&2; exit 1; }
done

# On GitHub runners .cache/ is restored by actions/cache with the runner's uid, while this
# container runs as root. Without this, git refuses to read the trees ("dubious ownership"),
# rtl-sdr-blog gets an empty VERSION and CMake aborts the whole build.
git config --global --add safe.directory '*'

# No -march here. Alpine's compiler then builds for the oldest processor that Alpine itself
# supports, so the programs run on every machine on which the rest of the system runs.
export CFLAGS="-O2 -pipe"
export CXXFLAGS="$CFLAGS"
# Alpine 3.23 ships CMake 4.1.x which rejects older cmake_minimum_required (< 3.5)
export CMAKE_POLICY_VERSION_MINIMUM=3.5
export PKG_CONFIG_PATH="/usr/local/lib/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"
JOBS="$(nproc 2>/dev/null || echo 2)"

clone_or_reuse() {
	dir="$CACHE/src/$1"
	url="$2"
	ref="$3"
	if [ -d "$dir/.git" ]; then
		echo "==> Reusing cached $1"
		return 0
	fi
	echo "==> Cloning $1 ($ref)"
	git clone --recursive "$url" "$dir"
	git -C "$dir" checkout "$ref"
	git -C "$dir" submodule update --init --recursive || true
}

# 1. rtl-sdr-blog (mandatory for RTL-SDR Blog V4 R828D + HF upconverter)
clone_or_reuse rtl-sdr-blog https://github.com/rtlsdrblog/rtl-sdr-blog.git "$RTLSDR_TAG"
rm -rf /tmp/b-rtlsdr
cmake -S "$CACHE/src/rtl-sdr-blog" -B /tmp/b-rtlsdr -G Ninja \
	-DCMAKE_BUILD_TYPE=Release \
	-DCMAKE_INSTALL_PREFIX=/usr/local \
	-DDETACH_KERNEL_DRIVER=ON \
	-DINSTALL_UDEV_RULES=OFF
cmake --build /tmp/b-rtlsdr -j"$JOBS"
cmake --install /tmp/b-rtlsdr
DESTDIR="$STAGE" cmake --install /tmp/b-rtlsdr
ldconfig /usr/local/lib 2>/dev/null || true

# 2. ft8_lib (decode_ft8 CLI)
clone_or_reuse ft8_lib https://github.com/kgoba/ft8_lib.git "$FT8_COMMIT"
make -C "$CACHE/src/ft8_lib" clean || true
make -C "$CACHE/src/ft8_lib" -j"$JOBS" CFLAGS="$CFLAGS -DHAVE_STPCPY -I. -include stdio.h"
install -m 0755 "$CACHE/src/ft8_lib/decode_ft8" "$STAGE/usr/local/bin/decode_ft8"

# 3. js8decode (best-effort headless JS8 decoder)
echo "==> Building js8decode (experimental, non-fatal)"
if (
	clone_or_reuse gfsk8-modem-clean https://github.com/jfrancis42/gfsk8-modem-clean.git "$GFSK8_COMMIT"
	build_js8() {
		rm -rf /tmp/b-js8
		cmake -S "$WORK/tools/js8decode" -B /tmp/b-js8 -G Ninja \
			-DCMAKE_BUILD_TYPE=Release \
			-DGFSK8_DIR="$CACHE/src/gfsk8-modem-clean"
		cmake --build /tmp/b-js8 -j"$JOBS"
	}
	if ! build_js8; then
		echo "==> Retrying js8decode with constexpr cround patch"
		python3 - "$CACHE/src/gfsk8-modem-clean" <<'PYEOF'
import os, re, sys
root = sys.argv[1]
for name in ("src/js8codec.cpp", "src/JS8.cpp"):
    p = os.path.join(root, name)
    if not os.path.exists(p):
        continue
    s = open(p).read()
    if "cround(" in s:
        continue
    s = s.replace("std::round(", "cround(").replace("using std::round;", "auto round = [](double x) constexpr { return cround(x); };")
    ms = list(re.finditer(r"^#include.*$", s, re.M))
    if ms:
        m = ms[-1]
        s = s[:m.end()] + "\nconstexpr double cround(double x){ return x<0?-(double)(long long)(-x+0.5):(double)(long long)(x+0.5);}\n" + s[m.end():]
    open(p, "w").write(s)
PYEOF
		build_js8
	fi
	install -m 0755 /tmp/b-js8/js8decode "$STAGE/usr/local/bin/js8decode"
); then
	echo "==> js8decode built successfully"
else
	echo "==> WARNING: js8decode build failed; JS8 mode will be marked unavailable"
fi

# 4. libacars + acarsdec (without -march=native, which would tie the program to the build machine)
clone_or_reuse libacars https://github.com/szpajder/libacars.git "$LIBACARS_TAG"
rm -rf /tmp/b-libacars
cmake -S "$CACHE/src/libacars" -B /tmp/b-libacars -G Ninja \
	-DCMAKE_BUILD_TYPE=Release \
	-DCMAKE_INSTALL_PREFIX=/usr/local
cmake --build /tmp/b-libacars -j"$JOBS"
cmake --install /tmp/b-libacars
DESTDIR="$STAGE" cmake --install /tmp/b-libacars

clone_or_reuse acarsdec https://github.com/TLeconte/acarsdec.git "$ACARSDEC_TAG"
sed -i 's/-march=native//g; s/-Ofast/-O2/g' "$CACHE/src/acarsdec/CMakeLists.txt"
rm -rf /tmp/b-acarsdec
cmake -S "$CACHE/src/acarsdec" -B /tmp/b-acarsdec -G Ninja \
	-DCMAKE_BUILD_TYPE=Release \
	-DCMAKE_INSTALL_PREFIX=/usr/local \
	-Drtl=ON
cmake --build /tmp/b-acarsdec -j"$JOBS"
DESTDIR="$STAGE" cmake --install /tmp/b-acarsdec

# 5. readsb (1090 MHz ADS-B; Makefile reads OPTIMIZE)
clone_or_reuse readsb https://github.com/wiedehopf/readsb.git "$READSB_COMMIT"
make -C "$CACHE/src/readsb" clean || true
make -C "$CACHE/src/readsb" -j"$JOBS" RTLSDR=yes OPTIMIZE="$CFLAGS"
install -m 0755 "$CACHE/src/readsb/readsb" "$STAGE/usr/local/bin/readsb"

# 6. direwolf (APRS / Sat-APRS)
if [ -n "$(want_apk direwolf || true)" ]; then
	echo "==> Using Alpine direwolf package"
	echo "direwolf" >> "$WORK/.stage-apks.txt"
else
	echo "==> Building direwolf $DIREWOLF_TAG from source"
	clone_or_reuse direwolf https://github.com/wb2osz/direwolf.git "$DIREWOLF_TAG"
	rm -rf /tmp/b-direwolf
	cmake -S "$CACHE/src/direwolf" -B /tmp/b-direwolf -G Ninja \
		-DCMAKE_BUILD_TYPE=Release \
		-DCMAKE_INSTALL_PREFIX=/usr/local \
		-DUNITTEST=OFF
	cmake --build /tmp/b-direwolf -j"$JOBS"
	install -m 0755 /tmp/b-direwolf/src/direwolf "$STAGE/usr/local/bin/direwolf"
fi

# 7. SatDump (no window, no OpenCL, no processor-specific plugins, RTL-SDR only)
build_satdump() (
set -e
clone_or_reuse SatDump https://github.com/SatDump/SatDump.git "$SATDUMP_TAG"
rm -rf /tmp/b-satdump
cmake -S "$CACHE/src/SatDump" -B /tmp/b-satdump -G Ninja \
	-DCMAKE_BUILD_TYPE=Release \
	-DCMAKE_C_FLAGS="$CFLAGS -std=gnu17" \
	-DCMAKE_CXX_FLAGS="$CXXFLAGS -Wno-template-body -include ctime -include cstdint" \
	-DCMAKE_INSTALL_PREFIX=/usr/local \
	-DBUILD_GUI=OFF \
	-DBUILD_OPENCL=OFF \
	-DPLUGINS_ALL=OFF \
	-DPLUGIN_METEOR=ON \
	-DPLUGIN_ANALOG=ON \
	-DPLUGIN_CUBESAT=ON \
	-DPLUGIN_INMARSAT=ON \
	-DPLUGIN_OTHERS=ON \
	-DPLUGIN_OFFICIAL_PRODUCTS=ON \
	-DPLUGIN_SIMD_SSE41=OFF \
	-DPLUGIN_SIMD_AVX2=OFF \
	-DPLUGIN_SIMD_NEON=OFF \
	-DPLUGIN_RTLSDR_SDR_SUPPORT=ON \
	-DPLUGIN_AIRSPY_SDR_SUPPORT=OFF \
	-DPLUGIN_AIRSPYHF_SDR_SUPPORT=OFF \
	-DPLUGIN_HACKRF_SDR_SUPPORT=OFF \
	-DPLUGIN_LIMESDR_SDR_SUPPORT=OFF \
	-DPLUGIN_PLUTOSDR_SDR_SUPPORT=OFF \
	-DPLUGIN_SDRPLAY_SDR_SUPPORT=OFF \
	-DPLUGIN_BLADERF_SDR_SUPPORT=OFF \
	-DPLUGIN_USRP_SDR_SUPPORT=OFF \
	-DPLUGIN_MIRISDR_SDR_SUPPORT=OFF \
	-DPLUGIN_SPYSERVER_SUPPORT=OFF \
	-DPLUGIN_RTLTCP_SUPPORT=OFF \
	-DPLUGIN_SDRPP_SERVER_SUPPORT=OFF \
	-DPLUGIN_RFNM_SDR_SUPPORT=OFF \
	-DPLUGIN_NET_SOURCE_SDR_SUPPORT=OFF \
	-DPLUGIN_REMOTE_SDR_SUPPORT=OFF \
	-DPLUGIN_SOAPY_SDR_SUPPORT=OFF
cmake --build /tmp/b-satdump -j"$JOBS"
DESTDIR="$STAGE" cmake --install /tmp/b-satdump
)
if [ "$ARCH" = x86 ]; then
	# SatDump is not made for 32-bit processors. If it fails there, the web page says that
	# weather pictures are not available and everything else works.
	build_satdump || { echo "==> WARNING: no SatDump for 32-bit PCs"; rm -f "$STAGE/usr/local/bin/satdump"; }
else
	build_satdump
fi

# 8. cloudflared
if [ -n "$(want_apk cloudflared || true)" ]; then
	echo "==> Using Alpine cloudflared package"
	echo "cloudflared" >> "$WORK/.stage-apks.txt"
else
	echo "==> Downloading the official cloudflared program"
	curl -fsSL "https://github.com/cloudflare/cloudflared/releases/download/${CLOUDFLARED_VER}/cloudflared-linux-${CF_ARCH}" \
		-o "$STAGE/usr/local/bin/cloudflared"
	chmod 0755 "$STAGE/usr/local/bin/cloudflared"
fi

# The licence of every program that is compiled here travels with the image.
for src in "$CACHE"/src/*; do
	lic="$STAGE/usr/local/share/licenses/$(basename "$src")"
	mkdir -p "$lic"
	for f in "$src"/LICEN[CS]E* "$src"/COPYING* "$src"/README.md; do
		[ -f "$f" ] && cp "$f" "$lic/"
	done
done
mkdir -p "$STAGE/usr/local/share/licenses/linsder"
cp "$WORK/LICENSE" "$WORK/THIRD_PARTY.md" "$STAGE/usr/local/share/licenses/linsder/"
}

if [ "$REUSE_NATIVE" = "1" ]; then
	apk add --no-cache go pax-utils binutils curl
else
	build_native
	echo "$NATIVE_KEY" > "$STAMP"
fi

# 9. linsderd
echo "==> Building linsderd $VERSION for $ARCH"
(
	cd "$WORK/server"
	# shellcheck disable=SC2086
	env CGO_ENABLED=0 GOOS=linux $GO_ENV go build \
		-buildvcs=false -trimpath \
		-ldflags "-s -w -X github.com/nanobiolog/linsder-os/server/internal/api.Version=$VERSION" \
		-o "$STAGE/usr/local/bin/linsderd" ./cmd/linsderd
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
