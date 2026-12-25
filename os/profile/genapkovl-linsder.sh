#!/bin/sh -e

HOSTNAME="$1"
if [ -z "$HOSTNAME" ]; then
	echo "usage: $0 hostname"
	exit 1
fi

WORK="/work"
. "$WORK/build/versions.env"

cleanup() {
	rm -rf "$tmp"
}

rc_add() {
	mkdir -p "$tmp/etc/runlevels/$2"
	ln -sf "/etc/init.d/$1" "$tmp/etc/runlevels/$2/$1"
}

tmp="$(mktemp -d)"
trap cleanup EXIT

mkdir -p "$tmp/etc" "$tmp/usr"

# Copy OS overlay and prebuilt /usr/local + pre-seeded /etc/linsder/tle
if [ -d "$WORK/os/overlay" ]; then
	cp -a "$WORK/os/overlay/." "$tmp/"
fi
if [ -d "$WORK/.stage" ]; then
	cp -a "$WORK/.stage/." "$tmp/"
fi

# Ensure init & local.d scripts are executable
chmod 0755 "$tmp"/etc/init.d/* "$tmp"/etc/local.d/* 2>/dev/null || true

# Generate etc/apk/world (all preinstalled packages + runtime shared-lib deps)
mkdir -p "$tmp/etc/apk"
{
	echo "alpine-base"
	for f in "$WORK/os/packages.txt" "$WORK/.stage-apks.txt" "$WORK/.stage-runtime-deps.txt"; do
		[ -f "$f" ] || continue
		while IFS= read -r pkg; do
			case "$pkg" in
				""|\#*) continue ;;
			esac
			echo "$pkg"
		done < "$f"
	done
} | sort -u > "$tmp/etc/apk/world"

# Online repositories (Alpine initramfs automatically prepends the USB /media/*/apks repo)
cat > "$tmp/etc/apk/repositories" <<EOF
https://dl-cdn.alpinelinux.org/alpine/${ALPINE_BRANCH}/main
https://dl-cdn.alpinelinux.org/alpine/${ALPINE_BRANCH}/community
EOF

# Wi-Fi, passwords and everything else personal comes from linsder.conf on the stick or card,
# never from this image.

# OpenRC runlevels
rc_add devfs sysinit
rc_add dmesg sysinit
rc_add mdev sysinit
rc_add hwdrivers sysinit
rc_add modloop sysinit

# A Raspberry Pi usually has no clock that keeps running while it is off.
case "${LINSDER_TARGET:-}" in
	rpi) rc_add swclock boot ;;
	*) rc_add hwclock boot ;;
esac
rc_add modules boot
rc_add sysctl boot
rc_add hostname boot
rc_add bootmisc boot
rc_add syslog boot
rc_add linsder-zram boot

rc_add linsder-data default
rc_add linsder-access default
rc_add linsder-net default
rc_add chronyd default
rc_add dropbear default
rc_add linsderd default
rc_add local default

rc_add killprocs shutdown
rc_add mount-ro shutdown
rc_add savecache shutdown

tar -c -C "$tmp" --owner=0 --group=0 --numeric-owner etc usr | gzip -9n > "${HOSTNAME}.apkovl.tar.gz"
