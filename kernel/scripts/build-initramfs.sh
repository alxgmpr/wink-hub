#!/bin/bash
# Build a static busybox and the test initramfs (cpio.gz) inside the VM.
# Output: ~/wink-hub/kernel/out/initramfs.cpio.gz (embedded by build.sh).
# Includes out/rootfs.squashfs if built; /init then switches to it.
set -euo pipefail
REPO=/path/to/wink-hub/kernel
if [ "$(uname -s)" = Darwin ]; then
	exec orb -m wink-build bash "$REPO/scripts/build-initramfs.sh" "$@"
fi
BB=$HOME/src/busybox-1.37.0
ROOT=$HOME/build/initramfs
export ARCH=arm CROSS_COMPILE=arm-linux-gnueabi-

cd "$BB"
if [ ! -f .config ]; then
	make -s defconfig
	sed -i -e 's/^# CONFIG_STATIC is not set/CONFIG_STATIC=y/' \
	       -e 's/^CONFIG_TC=y/# CONFIG_TC is not set/' \
	       -e 's/^CONFIG_FEATURE_TC_INGRESS=y/# CONFIG_FEATURE_TC_INGRESS is not set/' \
	       -e 's/^CONFIG_SHA1_HWACCEL=y/# CONFIG_SHA1_HWACCEL is not set/' \
	       -e 's/^CONFIG_SHA256_HWACCEL=y/# CONFIG_SHA256_HWACCEL is not set/' .config
	yes "" | make -s oldconfig >/dev/null 2>&1
fi
make -s -j"$(nproc)"

rm -rf "$ROOT"; mkdir -p "$ROOT"/{bin,sbin,etc,proc,sys,dev,tmp,run,root,usr/bin,usr/sbin}
make -s CONFIG_PREFIX="$ROOT" install >/dev/null
install -m 755 "$REPO/initramfs/init" "$ROOT/init"
install -m 755 "$REPO/initramfs/udhcpc.script" "$ROOT/etc/udhcpc.script"
# Buildroot rootfs (scripts/build-rootfs.sh): /init mounts it if present
[ -f "$REPO/out/rootfs.squashfs" ] && install -m 644 "$REPO/out/rootfs.squashfs" "$ROOT/rootfs.squashfs"
# Local blobs (firmware from the stock rootfs), if staged
if [ -d "$REPO/blobs/lib/firmware" ]; then mkdir -p "$ROOT/lib"; cp -r "$REPO/blobs/lib/firmware" "$ROOT/lib/"; fi
echo 'root::0:0:root:/root:/bin/sh' > "$ROOT/etc/passwd"
echo 'root:x:0:' > "$ROOT/etc/group"
cd "$ROOT"
find . -print0 | cpio --null -o -H newc --owner=0:0 --quiet | gzip -9 > "$REPO/out/initramfs.cpio.gz"
ls -l "$REPO/out/initramfs.cpio.gz"
