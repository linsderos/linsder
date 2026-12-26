#!/bin/sh
# Turns the compiled programs in .stage into bootable images in dist/.
# Runs in a throwaway container, so temporary folders are simply left behind.
set -eu

WORK="/work"
. "$WORK/build/versions.env"
ARCH="$(apk --print-arch)"
VERSION="${LINSDER_VERSION:-$(date -u +%Y%m%d)}"
case "$ARCH" in
	aarch64) TARGETS="${LINSDER_TARGETS:-rpi boards}" ;;
	*) TARGETS="pc" ;;
esac

PKGS="abuild apk-tools alpine-conf busybox fakeroot xorriso squashfs-tools mtools grub grub-efi
	dosfstools git openssl coreutils sfdisk pigz"
[ "$ARCH" = aarch64 ] || PKGS="$PKGS syslinux"
# shellcheck disable=SC2086
apk add --no-cache $PKGS

mkdir -p "$WORK/dist"

# mkimage.sh must not run as root.
id builder >/dev/null 2>&1 || adduser -D -G abuild builder
mkdir -p /home/builder/.abuild
chown -R builder:abuild /home/builder/.abuild
if ! ls /home/builder/.abuild/*.rsa >/dev/null 2>&1; then
	HOME=/home/builder su -s /bin/sh builder -c 'abuild-keygen -a -n'
fi
cp /home/builder/.abuild/*.rsa.pub /etc/apk/keys/
PACKAGER_PRIVKEY="$(ls /home/builder/.abuild/*.rsa | head -n1)"
export PACKAGER_PRIVKEY

APORTS="/tmp/aports"
[ -d "$APORTS/.git" ] || git clone --quiet --depth=1 --branch "${ALPINE_VER}-stable" \
	https://github.com/alpinelinux/aports.git "$APORTS"
cp "$WORK/os/profile/mkimg.linsder.sh" "$WORK/os/profile/genapkovl-linsder.sh" "$APORTS/scripts/"
chmod 0755 "$APORTS/scripts/genapkovl-linsder.sh"

chown -R builder:abuild "$WORK/dist"
chmod -R a+rX "$WORK/os" "$WORK/build" "$WORK/config" "$WORK/.stage" "$APORTS/scripts"
chmod a+r "$WORK/.stage-apks.txt" "$WORK/.stage-runtime-deps.txt"

fail() { echo "FAIL: $1" >&2; exit 1; }

# One 32-bit number as four bytes, lowest first, written the way printf understands.
le32() {
	printf '\\%03o\\%03o\\%03o\\%03o' $(($1 & 255)) $((($1 >> 8) & 255)) $((($1 >> 16) & 255)) $((($1 >> 24) & 255))
}

# A small FAT partition behind the ISO, so that Windows, macOS and Linux can all open and
# edit linsder.conf on a finished stick.
add_settings_partition() {
	iso="$1"
	cfg="$(mktemp)"
	truncate -s 16M "$cfg"
	mkfs.vfat -F 16 -s 1 -n LINSDERCFG "$cfg" >/dev/null
	conf="$WORK/config/linsder.conf"
	[ -f "$conf" ] || conf="$WORK/config/linsder.conf.example"
	mcopy -i "$cfg" "$conf" ::linsder.conf
	mcopy -i "$cfg" "$WORK/config/README.txt" ::README.txt
	truncate -s "%1M" "$iso"
	start=$(($(stat -c %s "$iso") / 512))
	cat "$cfg" >> "$iso"
	before="$(dd if="$iso" bs=1 skip=446 count=32 2>/dev/null | sha256sum)"
	# Third entry of the partition table: not bootable, type 0x0e (FAT16), start, length.
	# shellcheck disable=SC2059
	printf "\\000\\376\\377\\377\\016\\376\\377\\377$(le32 "$start")$(le32 32768)" |
		dd of="$iso" bs=1 seek=478 conv=notrunc 2>/dev/null
	after="$(dd if="$iso" bs=1 skip=446 count=32 2>/dev/null | sha256sum)"
	[ "$before" = "$after" ] || fail "the partition table was damaged"
	sfdisk -l "$iso" | grep -qE "[[:space:]]${start}[[:space:]].*FAT16" || fail "settings partition is not in the table"
	mdir -i "$iso@@$((start * 512))" ::linsder.conf >/dev/null || fail "settings partition is not readable"
}

# What every image must contain, and what none may contain.
check_tree() {
	t="$1"
	flavor="$2"
	[ -f "$t/linsder.marker" ] || fail "linsder.marker missing"
	[ -f "$t/apks/$ARCH/APKINDEX.tar.gz" ] || fail "offline package index missing"
	ls "$t/apks/$ARCH"/kmod-[0-9]*.apk >/dev/null 2>&1 || fail "kmod missing (busybox modprobe ignores soft dependencies)"
	list="$(mktemp)"
	unsquashfs -l "$t/boot/modloop-$flavor" > "$list"
	missing=""
	for m in rtl8192se r8169 realtek r8152 iwlwifi ath9k_htc ath10k_pci rt2800usb rtw88_core brcmfmac; do
		grep -q "/$m\.ko" "$list" || missing="$missing driver:$m"
	done
	for f in regulatory.db rtl_nic/rtl8168h-2.fw rtlwifi/ ath9k_htc/ mediatek/ rtw88/ rt2870.bin brcm/brcmfmac; do
		grep -q "firmware/$f" "$list" || missing="$missing firmware:$f"
	done
	if [ "$flavor" = lts ]; then
		grep -q 'firmware/.*iwlwifi-' "$list" || missing="$missing firmware:iwlwifi"
	fi
	[ "$ARCH" != x86 ] || ! grep -q 'firmware/nvidia/ad1' "$list" || fail "the firmware list for 32-bit PCs was not used"
	echo "==> Network firmware files: $(grep -c 'firmware/.*\.' "$list")"
	# The Raspberry Pi kernel leaves out drivers for cards that do not fit into a Pi.
	if [ "$flavor" = lts ]; then
		[ -z "$missing" ] || fail "missing in the driver archive:$missing"
	else
		echo "==> Not in the $flavor kernel:${missing:- nothing}"
		grep -q 'firmware/brcm/brcmfmac' "$list" || fail "Raspberry Pi Wi-Fi firmware missing"
	fi

	ovl="$(mktemp -d)"
	tar -xzf "$t/linsder.apkovl.tar.gz" -C "$ovl"
	for b in linsderd linsder-cli linsder decode_ft8 js8decode wefaxdecode navtexdecode rttydecode cwdecode readsb acarsdec rtl_fm rtl_sdr rtl_biast cloudflared; do
		[ -x "$ovl/usr/local/bin/$b" ] || fail "$b missing"
	done
	if [ ! -x "$ovl/usr/local/bin/satdump" ]; then
		[ "$ARCH" = x86 ] || fail "satdump missing"
		echo "==> NOTE: this 32-bit image has no SatDump, so no weather pictures"
	fi
	[ -f "$ovl/usr/local/share/licenses/linsder/LICENSE" ] || fail "licences missing"
	# No password, network or token may ever be built into an image.
	for f in etc/shadow etc/linsder/root.shadow etc/conf.d/linsderd etc/wpa_supplicant data; do
		[ ! -e "$ovl/$f" ] || fail "$f must not be in an image"
	done
	if [ ! -f "$WORK/config/linsder.conf" ]; then
		cmp -s "$t/linsder.conf" "$WORK/config/linsder.conf.example" || fail "linsder.conf is not the empty example"
		if grep -qE '^(WIFI_SSID|WIFI_PSK|WIFI_BSSID|ADMIN_PASSWORD|TUNNEL_TOKEN|STATIC_IPS)=.' "$t/linsder.conf"; then
			fail "linsder.conf has values in it"
		fi
	fi
}

for target in $TARGETS; do
	case "$target" in
		pc) profile=linsder; flavor=lts; out="linsder-$VERSION-pc-$ARCH.iso" ;;
		rpi) profile=linsder_rpi; flavor=rpi; out="linsder-$VERSION-raspberrypi.img.gz" ;;
		boards) profile=linsder_boards; flavor=lts; out="linsder-$VERSION-arm64-boards.img.gz" ;;
		*) fail "unknown target $target" ;;
	esac
	echo "==> Building $out"
	made="$(mktemp -d)"
	chown builder:abuild "$made"
	HOME=/home/builder LINSDER_TARGET="$target" su -s /bin/sh builder -c "cd '$APORTS/scripts' && sh ./mkimage.sh \
		--tag '$VERSION' --outdir '$WORK/dist' --arch '$ARCH' --hostkeys \
		--repository 'https://dl-cdn.alpinelinux.org/alpine/${ALPINE_BRANCH}/main' \
		--repository 'https://dl-cdn.alpinelinux.org/alpine/${ALPINE_BRANCH}/community' \
		--profile '$profile' --workdir '$made'"
	[ -f "$WORK/dist/$out" ] || fail "$out was not made"
	tree="$(ls -d "$made"/image-*-"$ARCH-$profile" | head -n1)"
	check_tree "$tree" "$flavor"
	[ "$target" != pc ] || add_settings_partition "$WORK/dist/$out"
	# Which package versions are inside, for bug reports and for the offer of sources. The kernel,
	# its firmware and the boot files are not in the package folder, so Alpine's index names them.
	{
		(cd "$tree/apks/$ARCH" && ls -- *.apk | sed 's/\.apk$//')
		for p in "linux-$flavor" linux-firmware wireless-regdb intel-ucode amd-ucode syslinux grub-efi \
			raspberrypi-bootloader u-boot; do
			case "$target:$p" in
				pc:raspberrypi*|pc:u-boot|rpi:*ucode|rpi:syslinux|rpi:grub*|rpi:u-boot) continue ;;
				boards:*ucode|boards:syslinux|boards:raspberrypi*) continue ;;
			esac
			apk --no-cache search -x "$p"
		done
	} | sort -u > "$WORK/dist/${out%%.i*}.packages.txt"
	kver="$(unsquashfs -l "$tree/boot/modloop-$flavor" | sed -n 's|.*/modules/\([0-9][^/]*\)-[0-9]*-'"$flavor"'$|\1|p' | head -n1)"
	grep -q "^linux-$flavor-$kver-" "$WORK/dist/${out%%.i*}.packages.txt" || fail "the package list names another kernel than $kver"
done

ls -lh "$WORK/dist"
