#!/bin/bash
# Build the Buildroot rootfs inside the VM. Output: ~/wink-hub/kernel/out/rootfs.cpio.gz
# The first build takes a while (toolchain). Usage: build-rootfs.sh [buildroot make args]
set -euo pipefail
REPO=/path/to/wink-hub/kernel
if [ "$(uname -s)" = Darwin ]; then
	exec orb -m wink-build bash "$REPO/scripts/build-rootfs.sh" "$@"
fi
BR=$HOME/src/buildroot
OBJ=$HOME/build/br
mkdir -p "$OBJ" "$REPO/out"
make -s -C "$BR" O="$OBJ" BR2_DEFCONFIG="$REPO/buildroot/wink_defconfig" defconfig
make -C "$BR" O="$OBJ" "$@"
cp "$OBJ/images/rootfs.cpio.gz" "$REPO/out/rootfs.cpio.gz"
ls -l "$REPO/out/rootfs.cpio.gz"
