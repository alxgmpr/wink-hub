#!/bin/bash
# Build the Buildroot rootfs inside the VM. Output: kernel/out/rootfs.squashfs
# The first build takes a while (toolchain). Usage: build-rootfs.sh [buildroot make args]
set -euo pipefail
REPO=$(cd "$(dirname "$0")/.." && pwd)
if [ "$(uname -s)" = Darwin ]; then
	exec orb -m wink-build bash "$REPO/scripts/build-rootfs.sh" "$@"
fi
BR=$HOME/src/buildroot
OBJ=$HOME/build/br
mkdir -p "$OBJ" "$REPO/out"
make -s -C "$BR" O="$OBJ" WINK_TOP="$REPO/.." BR2_DEFCONFIG="$REPO/buildroot/wink_defconfig" defconfig
make -C "$BR" O="$OBJ" WINK_TOP="$REPO/.." "$@"
cp "$OBJ/images/rootfs.squashfs" "$OBJ/images/rootfs.ubi" "$REPO/out/"
ls -l "$REPO/out/rootfs.squashfs" "$REPO/out/rootfs.ubi"
