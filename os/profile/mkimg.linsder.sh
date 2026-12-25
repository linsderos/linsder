# Image recipes for Alpine's mkimage.sh (sourced after mkimg.base.sh, mkimg.arm.sh, mkimg.uboot.sh).
#   linsder         PCs, 64-bit and 32-bit, BIOS and UEFI   -> .iso
#   linsder_rpi     Raspberry Pi 3, 4, 5, Zero 2 W          -> .img.gz
#   linsder_boards  other 64-bit ARM boards, UEFI or U-Boot -> .img.gz

# Firmware for network cards. Alpine's update-kernel adds the rest of linux-firmware by itself and
# keeps the files that the kernel's drivers can ask for. Graphics firmware is among them, and some
# cards show no picture without it. The first password appears on the screen, so it stays.
LINSDER_FIRMWARE="ath10k ath11k ath12k ath6k ath9k_htc bnx2 bnx2x brcm cypress e100 intel libertas
	mediatek mrvl mwl8k mwlwifi other qca rsi rtl_nic rtlwifi rtw88 rtw89 ti-connectivity tigon"

linsder_common() {
	profile_base
	profile_abbrev="linsder"
	hostname="linsder"
	apkovl="genapkovl-linsder.sh"
	kernel_addons=""
	modloop_sign="yes"

	apks="alpine-base"
	for f in /work/os/packages.txt /work/.stage-apks.txt /work/.stage-runtime-deps.txt; do
		[ -f "$f" ] || continue
		while IFS= read -r pkg; do
			case "$pkg" in
				""|\#*) continue ;;
			esac
			apks="$apks $pkg"
		done < "$f"
	done

	section_kernels() {
		local _f _fw _pkgs id
		for _f in $kernel_flavors; do
			_pkgs="linux-$_f wireless-regdb"
			for _fw in $LINSDER_FIRMWARE; do
				_pkgs="$_pkgs linux-firmware-$_fw"
			done
			id=$( (echo "$initfs_features::$_hostkeys" ; apk fetch --root "$APKROOT" --simulate alpine-base $_pkgs | sort) | checksum)
			# mkimage names a folder after all arguments. With this many packages the name
			# would be longer than a file system allows, so they go another way.
			LINSDER_KERNEL_PKGS="$_pkgs"
			build_section linsderkernel $ARCH $_f $id
		done
	}
}

build_linsderkernel() {
	# No 32-bit PC has an NVIDIA card from 2018 or later, and their firmware would double the image.
	[ "$ARCH" != x86 ] || export MKSQUASHFS_OPTS="-wildcards -ef /work/os/profile/no-firmware-x86.txt"
	build_kernel "$1" "$2" "$3" $LINSDER_KERNEL_PKGS
}

profile_linsder() {
	linsder_common
	title="Linsder for PCs"
	desc="Operating system for a radio ground station"
	image_ext="iso"
	output_format="iso"
	arch="x86 x86_64"
	kernel_flavors="lts"
	boot_addons="amd-ucode intel-ucode"
	initrd_ucode="/boot/amd-ucode.img /boot/intel-ucode.img"
	# The last console is the main one, so start-up messages appear on the screen.
	kernel_cmdline="consoleblank=600 console=ttyS0,115200 console=tty0"
	syslinux_serial="0 115200"
	syslinux_timeout="10"
	output_filename="linsder-$RELEASE-pc-$ARCH.iso"
}

profile_linsder_rpi() {
	linsder_common
	title="Linsder for Raspberry Pi"
	desc="Radio ground station for Raspberry Pi 3, 4, 5 and Zero 2 W"
	image_ext="img.gz"
	output_format="linsdercard"
	arch="aarch64"
	kernel_flavors="rpi"
	kernel_cmdline="consoleblank=600 console=tty1"
	initfs_features="base squashfs mmc usb kms dhcp https"
	grub_mod=
	output_filename="linsder-$RELEASE-raspberrypi.img.gz"
}

profile_linsder_boards() {
	linsder_common
	title="Linsder for ARM boards"
	desc="Radio ground station for 64-bit ARM boards with UEFI or U-Boot"
	image_ext="img.gz"
	output_format="linsdercard"
	arch="aarch64"
	kernel_flavors="lts"
	# No console= here: the kernel then takes the serial port named by the board itself.
	kernel_cmdline="consoleblank=600"
	initfs_features="base ext4 kms mmc nvme phy raid scsi squashfs usb virtio"
	uboot_install="yes"
	output_filename="linsder-$RELEASE-arm64-boards.img.gz"
}

gen_volid() {
	case "$output_format" in
		linsdercard) printf 'LINSDER' ;;
		*) printf 'linsder %s %s' "$RELEASE" "$ARCH" | cut -c1-32 ;;
	esac
}

build_linsder_files() {
	echo "linsder" > "$DESTDIR/linsder.marker"
	cp /work/config/README.txt "$DESTDIR/README.txt"
	if [ -f /work/config/linsder.conf ]; then
		cp /work/config/linsder.conf "$DESTDIR/linsder.conf"
	else
		cp /work/config/linsder.conf.example "$DESTDIR/linsder.conf"
	fi
}

section_linsder_files() {
	case "$PROFILE" in linsder*) ;; *) return 0 ;; esac
	build_section linsder_files "$(cat /work/config/README.txt /work/config/linsder.conf* | checksum)"
}

section_linsder_rpi() {
	[ "$PROFILE" = "linsder_rpi" ] || return 0
	build_section rpi_config $( (rpi_gen_cmdline ; rpi_gen_config) | checksum )
	build_section rpi_blobs
}

# One FAT32 partition that starts at 16 MiB. The space before it is where the boot loaders of
# Allwinner (8 KiB) and Rockchip (32 KiB) boards belong. The data partition is added at the first start.
create_image_linsdercard() {
	local img="${OUTDIR}/${output_filename%.gz}" start=32768 mb
	mb=$(( $(du -L -k -s "$DESTDIR" | cut -f1) / 1024 + 48 ))
	rm -f "$img" "$img.gz"
	truncate -s "$((16 + mb))M" "$img"
	echo "start=$start, type=c, bootable" | sfdisk --quiet "$img"
	mkfs.vfat -n LINSDER -F 32 --offset "$start" "$img" "$((mb * 1024))"
	mcopy -s -i "$img@@$((start * 512))" "$DESTDIR"/* "$DESTDIR"/.alpine-release ::
	pigz -9 "$img" || gzip -9 "$img"
}
