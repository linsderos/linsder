#!/bin/sh
# Compiles the radio programs. Sourced by build-apps.sh, which keeps the result until this file,
# versions.env or the JS8 decoder changes. Anything that changes often belongs in build-apps.sh.
# shellcheck disable=SC2154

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

# 3b. hfdecoders (in-repo zero-dependency C11 WEFAX / NAVTEX / RTTY / CW decoders)
echo "==> Building hfdecoders (C11, -lm only)"
rm -rf /tmp/b-hfdec
cmake -S "$WORK/tools/hfdecoders" -B /tmp/b-hfdec -G Ninja \
	-DCMAKE_BUILD_TYPE=Release \
	-DCMAKE_INSTALL_PREFIX=/usr/local \
	-DHF_BUILD_TESTS=ON
cmake --build /tmp/b-hfdec -j"$JOBS"
/tmp/b-hfdec/hf_selftest
DESTDIR="$STAGE" cmake --install /tmp/b-hfdec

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
		if [ -f "$f" ]; then cp "$f" "$lic/"; fi
	done
done
}
