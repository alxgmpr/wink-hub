#!/bin/bash
# Build the Wink Hub kernel inside the OrbStack VM "wink-build".
# Run from the Mac:  ~/wink-hub/kernel/scripts/build.sh [extra make targets]
# Output: ~/wink-hub/kernel/out/{zImage,imx28-wink-hub.dtb,uImage-dtb,config}
# The test initramfs (out/initramfs.cpio.gz) is embedded if present.
set -euo pipefail
REPO=/path/to/wink-hub/kernel
if [ "$(uname -s)" = Darwin ]; then
	exec orb -m wink-build env KVER="${KVER:-6.18}" NO_INITRAMFS="${NO_INITRAMFS:-}" \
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
DTSDIR=$SRC/arch/arm/boot/dts/nxp/mxs
export ARCH=arm CROSS_COMPILE=arm-linux-gnueabi-
mkdir -p "$OBJ" "$OUT"

# Board DTS into the tree (the tree is a scratch clone; the repo is the source of truth)
cp "$REPO/dts/imx28-wink-hub.dts" "$DTSDIR/"
grep -q imx28-wink-hub.dtb "$DTSDIR/Makefile" ||
	echo 'dtb-$(CONFIG_ARCH_MXS) += imx28-wink-hub.dtb' >> "$DTSDIR/Makefile"

cd "$SRC"
KCONFIG_CONFIG="$OBJ/.config" scripts/kconfig/merge_config.sh -m -O "$OBJ" \
	arch/arm/configs/mxs_defconfig "$REPO/configs/wink.config" >/dev/null
# Embed a rootfs as initramfs: the Buildroot one (scripts/build-rootfs.sh) if
# built, else the busybox one (scripts/build-initramfs.sh). NO_INITRAMFS=1: none.
INITRD=""
for f in "$OUT/rootfs.cpio.gz" "$OUT/initramfs.cpio.gz"; do
	[ -f "$f" ] && { INITRD=$f; break; }
done
if [ -n "$INITRD" ] && [ -z "${NO_INITRAMFS:-}" ]; then
	echo "initramfs: $INITRD"
	scripts/config --file "$OBJ/.config" --set-str INITRAMFS_SOURCE "$INITRD"
else
	scripts/config --file "$OBJ/.config" --set-str INITRAMFS_SOURCE ""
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

cp "$OBJ/arch/arm/boot/zImage" "$OUT/"
cp "$OBJ/arch/arm/boot/dts/nxp/mxs/imx28-wink-hub.dtb" "$OUT/"
cp "$OBJ/.config" "$OUT/config"
cat "$OUT/zImage" "$OUT/imx28-wink-hub.dtb" > "$OUT/zImage-dtb"
mkimage -A arm -O linux -T kernel -C none -a 0x40008000 -e 0x40008000 \
	-n "Linux-$(make -s O="$OBJ" kernelrelease)" -d "$OUT/zImage-dtb" "$OUT/uImage-dtb" >/dev/null
cp "$OUT/uImage-dtb" "$OUT/uImage-dtb-$KVER"
ls -l "$OUT"
