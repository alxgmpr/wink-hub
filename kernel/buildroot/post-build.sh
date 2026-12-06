#!/bin/sh
# $1 = target dir. Trim linux-firmware to what this board uses.
set -e
T="$1"
if [ -d "$T/lib/firmware/brcm" ]; then
	find "$T/lib/firmware/brcm" ! -type d ! -name 'brcmfmac4334-sdio*' ! -name 'BCM4334B0*' -delete
fi
find "$T/lib/firmware" -mindepth 1 -maxdepth 1 ! -name brcm ! -name regulatory.db ! -name regulatory.db.p7s -exec rm -rf {} +
# dropbear: allow key login for root, no passwords
grep -q '^DROPBEAR_ARGS' "$T/etc/default/dropbear" 2>/dev/null || { mkdir -p "$T/etc/default"; echo 'DROPBEAR_ARGS="-s"' > "$T/etc/default/dropbear"; }
# dropbear refuses keys unless ~/.ssh is private
if [ -d "$T/root/.ssh" ]; then
	chmod 700 "$T/root/.ssh"
	chmod 600 "$T/root/.ssh/authorized_keys" 2>/dev/null || true
fi
# winkd btproxy owns hci0 through a raw HCI socket; bluetoothd would fight it
# for the controller. bluetoothctl/btmgmt stay for manual debugging.
rm -f "$T/etc/init.d/S40bluetoothd"
