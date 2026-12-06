# wink-hub

This repo runs mainline Linux and a Buildroot userland on a Wink Hub v1 (i.MX28,
64 MB RAM, ASSY 40-00007-01), in place of the stock firmware. The hub's radios
then serve a local Home Assistant install, with no cloud.

| Radio | What runs | In Home Assistant |
|---|---|---|
| Zigbee (EM357) | `winkd zigbee`: a router in an existing Zigbee2MQTT network | Z2M router |
| Z-Wave (SD3502) | ser2net on :6639; the chip joins another controller's network as a secondary/repeater | Z-Wave JS node |
| Bluetooth (BCM4334) | `winkd btproxy`: LE scanner and GATT connections (3 slots), Noise-encrypted ESPHome native API on :6053 | Bluetooth proxy, plus the status LED (RGB light) and hub health sensors |
| Lutron Clear Connect | stock `lutron-core` on ttyAPP2; winkd pairs Picos through it | a "Pair Lutron Pico" button; each Pico becomes a device with button events |
| Kidde | ser2net on :6641 | unused |

This is a personal project for one board. It works on my unit. It is not a
polished distribution.

## Layout

- `kernel/`: Linux 6.18 LTS support files:
  - device tree (`dts/imx28-wink-hub.dts`);
  - config fragment;
  - build scripts;
  - Buildroot defconfig, overlay and init scripts.

  It builds `out/uImage-nand` (app-kernel, mtd4) and `out/rootfs.ubi` (UBIFS, mtd5). Stock U-Boot and its env are left alone.
- `winkd/`: one static Go binary with the radio daemons (the EZSP Zigbee router and the raw-HCI ESPHome Bluetooth proxy), plus Python bring-up tools for the EM357 and the Z-Wave Serial API.
- `lutron/`: reverse-engineering notes on the serial protocol between lutron-core and the coprocessor (`PROTOCOL.md`), and helper scripts.
- `p1-map/`: board photos and a map of the P1 Ethernet-jack footprint.
- `NOTES.md`: hardware and bring-up notes, including the Ethernet rework, the NAND layout, the in-place update procedure and each radio.

## What you supply

The repo has no Wink, Broadcom or Lutron binaries. Take them from your own hub's
stock rootfs (`ubireader_extract_files` on a dump of mtd5). They go in
`kernel/blobs/`, which is gitignored and applied as a Buildroot overlay after
`kernel/buildroot/overlay`:

```
kernel/blobs/
  lib/firmware/brcm/BCM4334B0.hcd                       BT patch (stock)
  lib/firmware/brcm/brcmfmac4334-sdio.bin               Wi-Fi firmware (linux-firmware)
  lib/firmware/brcm/brcmfmac4334-sdio.wink,hub-v1.txt   Wi-Fi nvram (stock)
  opt/lutron/{lutron-core,lutron-core-client,lutron-db.sqlite,lib/}   stock Lutron stack
  root/.ssh/authorized_keys                             your ssh key (dropbear, key login only)
  etc/ntp.conf                                          optional: LAN NTP server if the hub has no internet
```

Before building the kernel, set `WINK_BDADDR` to the `bd_addr` value from your
hub's U-Boot env, for example in `kernel/site.env` (gitignored):

```
WINK_BDADDR=00:21:CC:xx:xx:xx
```

The build puts that address in the DT as the Bluetooth address. With the
locally-administered bit set, it also becomes the Ethernet MAC.

## Build

Run the builds from a Mac. The kernel scripts re-run themselves inside an
OrbStack Linux VM called `wink-build`, which has an arm-linux-gnueabi
cross-compiler, a Linux 6.18 tree in `~/src/linux` and Buildroot in
`~/src/buildroot`. To use another Linux host, run the same scripts there
directly.

```sh
winkd/build.sh                       # tests, then a static ARMv5 winkd
NAND=1 kernel/scripts/build.sh       # out/uImage-nand and out/modules-nand
kernel/scripts/build-rootfs.sh       # out/rootfs.ubi (includes winkd and the modules)
```

Getting root on the stock firmware needs the community NAND-glitch method.
Back up all of NAND before writing anything. `NOTES.md` covers the partition
layout, the install and in-place updates.

## License

MIT (see `LICENSE`), except the device tree, which is derived from the
upstream `imx28-evk.dts` and stays `GPL-2.0-or-later`. The kernel config
fragment is `GPL-2.0-or-later OR MIT`.

Wink, Lutron, Clear Connect and Kidde are trademarks of their owners. This
project is not affiliated with any of them.
