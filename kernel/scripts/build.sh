#!/bin/bash
# Build the Wink Hub kernel inside the OrbStack VM "wink-build".
# Run from the Mac:  kernel/scripts/build.sh [extra make targets]
# Output: kernel/out/{zImage,imx28-wink-hub.dtb,uImage-dtb,config}
# The test initramfs (out/initramfs.cpio.gz) is embedded if present.
# NAND=1: build the NAND install kernel instead (out/uImage-nand): no initramfs,
# root on UBIFS in app-rootfs (mtd5), and it must fit U-Boot's 4 MiB app_boot read.
# WINK_BDADDR (the unit's U-Boot env bd_addr, e.g. 00:21:CC:xx:xx:xx) is required,
# from the environment or kernel/site.env; it sets the DT Bluetooth address and,
# with the locally-administered bit, the Ethernet MAC.
set -euo pipefail
REPO=$(cd "$(dirname "$0")/.." && pwd)
[ -f "$REPO/site.env" ] && . "$REPO/site.env"
: "${WINK_BDADDR:?set WINK_BDADDR (U-Boot env bd_addr) in the environment or kernel/site.env}"
if [ "$(uname -s)" = Darwin ]; then
	exec orb -m wink-build env KVER="${KVER:-6.18}" NO_INITRAMFS="${NO_INITRAMFS:-}" NAND="${NAND:-}" \
		bash "$REPO/scripts/build.sh" "$@"
fi

# KVER=6.18 (default, LTS, ~/src/linux) or KVER=7.3 (~/src/linux-7.3)
KVER=${KVER:-6.18}
case "$KVER" in
6.18) SRC=$HOME/src/linux; OBJ=$HOME/build/wink ;;
7.3) SRC=$HOME/src/linux-7.3; OBJ=$HOME/build/wink-7.3 ;;
*) echo "unknown KVER=$KVER" >&2; exit 1 ;;
esac
OUT=$REPO/out
if [ -n "${NAND:-}" ]; then OBJ=$OBJ-nand; NO_INITRAMFS=1; fi
DTSDIR=$SRC/arch/arm/boot/dts/nxp/mxs
export ARCH=arm CROSS_COMPILE=arm-linux-gnueabi-
# Release is "6.18.x-wink": no git "-dirty"/"+" suffix from the scratch tree
export LOCALVERSION=
mkdir -p "$OBJ" "$OUT"

# Board DTS into the tree (the tree is a scratch clone; the repo is the source of truth)
IFS=: read -r a b c d e f <<<"$(echo "$WINK_BDADDR" | tr A-F a-f)"
eth0=$(printf %02x $((0x$a | 2)))
sed -e "s/local-bd-address = \[[^]]*\]/local-bd-address = [$f $e $d $c $b $a]/" \
	-e "s/local-mac-address = \[[^]]*\]/local-mac-address = [$eth0 $b $c $d $e $f]/" \
	"$REPO/dts/imx28-wink-hub.dts" >"$DTSDIR/imx28-wink-hub.dts"
grep -q "local-bd-address = \[$f $e" "$DTSDIR/imx28-wink-hub.dts"
grep -q imx28-wink-hub.dtb "$DTSDIR/Makefile" ||
	echo 'dtb-$(CONFIG_ARCH_MXS) += imx28-wink-hub.dtb' >> "$DTSDIR/Makefile"

cd "$SRC"
KCONFIG_CONFIG="$OBJ/.config" scripts/kconfig/merge_config.sh -m -O "$OBJ" \
	arch/arm/configs/mxs_defconfig "$REPO/configs/wink.config" >/dev/null
# Embed the busybox initramfs (scripts/build-initramfs.sh); it carries the
# Buildroot squashfs when one was built. NO_INITRAMFS=1: none.
INITRD=""
[ -f "$OUT/initramfs.cpio.gz" ] && INITRD=$OUT/initramfs.cpio.gz
if [ -n "$INITRD" ] && [ -z "${NO_INITRAMFS:-}" ]; then
	echo "initramfs: $INITRD"
	scripts/config --file "$OBJ/.config" --set-str INITRAMFS_SOURCE "$INITRD"
else
	scripts/config --file "$OBJ/.config" --set-str INITRAMFS_SOURCE ""
fi
if [ -n "${NAND:-}" ]; then
	# Appended to the DTB bootargs (console etc.); U-Boot's bootargs are ignored
	scripts/config --file "$OBJ/.config" \
		--set-str CMDLINE "ubi.mtd=5 root=ubi0:rootfs rootfstype=ubifs rw" \
		-d CMDLINE_FROM_BOOTLOADER -e CMDLINE_EXTEND
	# Firmware-loading radio drivers as modules: built in, they probe before
	# the UBIFS root is mounted and miss /lib/firmware.
	scripts/config --file "$OBJ/.config" -m CFG80211 -m BRCMFMAC -m BT -m BT_HCIUART
else
	scripts/config --file "$OBJ/.config" --set-str CMDLINE ""
fi
make -s O="$OBJ" olddefconfig

# Report fragment options that did not take
while read -r line; do
	case "$line" in
	CONFIG_*=*) sym=${line%%=*} ;;
	"# CONFIG_"*" is not set") sym=${line#\# }; sym=${sym%% *}; line="# $sym is not set" ;;
	*) continue ;;
	esac
	case "$line" in "# "*) grep -q "^$sym=" "$OBJ/.config" || continue ;; esac
	grep -qxF "$line" "$OBJ/.config" || echo "WARN: $line -> $(grep -E "^(# )?$sym[= ]" "$OBJ/.config" || echo unset)"
done < "$REPO/configs/wink.config"

make -s O="$OBJ" -j"$(nproc)" zImage nxp/mxs/imx28-wink-hub.dtb "$@"

KREL=$(make -s O="$OBJ" kernelrelease)
DTB=$OBJ/arch/arm/boot/dts/nxp/mxs/imx28-wink-hub.dtb
if [ -n "${NAND:-}" ]; then
	cat "$OBJ/arch/arm/boot/zImage" "$DTB" > "$OBJ/zImage-dtb"
	mkimage -A arm -O linux -T kernel -C none -a 0x40008000 -e 0x40008000 \
		-n "Linux-$KREL" -d "$OBJ/zImage-dtb" "$OUT/uImage-nand" >/dev/null
	cp "$OBJ/.config" "$OUT/config-nand"
	make -s O="$OBJ" -j"$(nproc)" modules
	rm -rf "$OUT/modules-nand"
	make -s O="$OBJ" INSTALL_MOD_PATH="$OUT/modules-nand" INSTALL_MOD_STRIP=1 modules_install
	rm -f "$OUT"/modules-nand/lib/modules/*/build
	echo "modules: $(find "$OUT/modules-nand" -name '*.ko*' | wc -l) in out/modules-nand"
	SZ=$(stat -c %s "$OUT/uImage-nand")
	echo "uImage-nand: $SZ bytes (limit 4194304)"
	if [ "$SZ" -gt 4194304 ]; then echo "ERROR: uImage-nand exceeds app_boot's 4 MiB read" >&2; exit 1; fi
	exit 0
fi
cp "$OBJ/arch/arm/boot/zImage" "$OUT/"
cp "$DTB" "$OUT/"
cp "$OBJ/.config" "$OUT/config"
cat "$OUT/zImage" "$OUT/imx28-wink-hub.dtb" > "$OUT/zImage-dtb"
mkimage -A arm -O linux -T kernel -C none -a 0x40008000 -e 0x40008000 \
	-n "Linux-$KREL" -d "$OUT/zImage-dtb" "$OUT/uImage-dtb" >/dev/null
cp "$OUT/uImage-dtb" "$OUT/uImage-dtb-$KVER"
ls -l "$OUT"
