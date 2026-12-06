# Wink Hub v1 (ASSY 40-00007-01): hardware and bring-up notes

## Board

| Ref | Part | Notes |
|---|---|---|
| SoC | i.MX283 (MCIMX283DVM4B), ARM926 | 1 Ethernet MAC (FEC0) |
| RAM | Nanya NT5TU32M16, 64 MB DDR2 | |
| NAND U5 | Spansion S34ML01G1, 128 MiB SLC, TSOP48 | UBI/UBIFS |
| PHY U3 | Microchip/SMSC LAN8742A-CZ, QFN-24, RMII | not fitted at the factory; hand-fitted |
| L1 | 0603, not fitted at the factory | **required**: feeds PHY VDD1A/VDD2A. Murata BLM18KG601SN1D (600 Ω @ 100 MHz, 1.3 A) or a solder bridge |
| R16 | 0603, not fitted | next to L1; not needed |
| P1 | Ethernet jack footprint: 10 signal holes + LEDs 11–14 | see "Ethernet jack" below |

Radio and peripheral chips: Zigbee EM357 + SiGe 2432L FEM. Z-Wave Sigma SD3502A
(500 series) + M95128 EEPROM. Lutron STM32L100RBT6 (U14) + TI CC110L (U10).
Kidde PIC16F883 (U12) + TI CC110L. Wi-Fi/BT Broadcom BCM4334 module (U16, SEMCO).

Headers:

- JP5: debug UART (3V3/TX/RX/GND, 115200 8N1).
- P2: i.MX JTAG pads (2x5 Cortex-style). Pin 10 is the i.MX reset.
- P3: EM357 SWD (2x5 Cortex-style).
- JP7: Lutron STM32 JTAG (1x10, 2.0 mm).
- JP6: Z-Wave EEPROM SPI (1x10, 2.0 mm).
- J4: IDC debug.
- J8: unpopulated micro-USB (i.MX USB, a possible recovery path).

## Ethernet

- PHY at MDIO address **0**, ID **0007:C131** (LAN8742A rev 1). Straps: MODE=111, PHYAD=0.
- Clocking: RMII, with the 50 MHz REF_CLK driven **out** of the i.MX (ENET_CLK). The PHY has no crystal.
- **PHY reset (nRST, pin 15) is GPIO1_11, pad LCD_D11, active low.** This is not the EVK's GPIO4_13. Stock U-Boot leaves it low, so the PHY stays in reset and `mii info` shows nothing.
- The stock 2.6.35 kernel has no FEC driver, so Ethernet under Linux needs a new kernel.
- No MAC address was ever assigned (U-Boot env `ethaddr` is the placeholder 00:04:00:00:00:00). The build uses the unit's Bluetooth address (`bd_addr` in the U-Boot env) with the locally-administered bit set.

PHY voltages with Linux running: VDD1A/VDD2A 3.3 V (1.3 V without L1), VDDIO 3.3 V,
VDDCR 1.2 V, nRST 3.3 V, CLKIN about 1.7 V DC average.

To release the PHY reset in stock U-Boot (RAM only), before `mii info` or `dhcp`:

```
mw.l 0x80018124 0x00c00000   # MUXSEL2 SET: LCD_D11 -> GPIO1_11
mw.l 0x80018b14 0x800        # DOE1 SET bit 11
mw.l 0x80018714 0x800        # DOUT1 SET bit 11 (nRST high)
```

To read PHY registers from the stock Linux shell (no FEC driver):

```sh
devmem 0x800F0044 32 0x3E                 # MSCR: MDC divider
devmem 0x800F0004 32 0x00800000           # clear EIR.MII
devmem 0x800F0040 32 $((0x60020000 | (PHY<<23) | (REG<<18)))   # MMFR read frame
usleep 2000; devmem 0x800F0040            # low 16 bits = value
```

### Ethernet jack

- Abracon **ARJM11B1-009-AB-EW2** (8-pin, tab down, LEDs) fits P1 **holes 2–9**, with its LEDs in holes 11–14.
- P1 is a combined 8/10-pin footprint. Holes 1 and 10 are only for 10-pin PoE jacks. The 10-pin jacks that fit this layout are gigabit/PoE parts with a different pinout, so don't use them.
- P1's right LED pair expects the reverse polarity, so standard jacks (Abracon, HALO HFJ11) leave the yellow LED dark. The PHY drives the pin, and link speed is readable in software (PHY reg 31 bits 4:2). A jack with bi-colour LEDs (Würth 7499010441, footprint unverified) might fix it.
- `p1-map/` has the hole-by-hole map.

## Stock firmware

- Wink 4.3.60 rootfs (Buildroot 2016.05), app kernel 2.6.35.3 (MX28EVK board file), U-Boot 2014.01.
- With the root method from the community NAND-glitch guide, the U-Boot env autoboots with `init=/bin/sh` after a 10 s countdown. To stop in U-Boot, send a key as soon as `Hit any key to stop autoboot` appears.
- In that shell there is no ctty, so Ctrl-C doesn't work. The rootfs is 100% full, so work in a tmpfs.
- U-Boot env: `loadaddr` 0x42000000. `app_boot` reads only **4 MiB** from app-kernel, so the NAND kernel must stay under that.
- The stock rootfs extracts with `ubireader_extract_files` from a dump of mtd5. Its tools are a good protocol reference.

### NAND layout

| mtd | Name | Size | Here |
|---|---|---|---|
| 0 | boot | 3 MiB | stock U-Boot, untouched |
| 1 | updater-kernel | 4 MiB | untouched |
| 2 | updater-rootfs | 28 MiB | untouched |
| 3 | database | 8 MiB | untouched |
| 4 | app-kernel | 8 MiB | `out/uImage-nand` |
| 5 | rootfs | 77 MiB | `out/rootfs.ubi` (UBIFS, read-write) |

Dump all six partitions (ECC-corrected and raw with OOB) before writing anything.
This install leaves mtd0–3 and the U-Boot env alone, so restoring mtd4 and mtd5
gives back the stock firmware.

## Mainline Linux

- Linux 6.18 LTS (7.3 also builds and boots with `KVER=7.3`). The DTS and config fragment are in `kernel/`.
- The radio GPIO map (bank 1, GPIO1_6..1_23) and the peripheral pin muxes come from the stock kernel's pin table: `kernel/docs/stock-pinmux.md`.
- Mainline names: the console is `ttyAMA0` (DUART, PL011), and the radios are on `ttyAPP0`–`ttyAPP4`.

| Interface | Linux | Notes |
|---|---|---|
| Ethernet | eth0 (FEC, LAN8742A) | 100 Mbps full duplex |
| Bluetooth | hci0 on ttyAPP0 (serdev, hci_bcm, 3 Mbaud) | BCM4334B0; needs the stock patch `brcm/BCM4334B0.hcd` |
| Z-Wave | ttyAPP1 115200 | Serial API: Z-Wave 3.79, static controller |
| Lutron | ttyAPP2 115200 | the coprocessor sends a `7E 01 FC EF 7E` heartbeat about once a second |
| Kidde | ttyAPP3 9600 | `I` 0xAA CR → `I:AA` (stock alive check) |
| Zigbee | ttyAPP4 57600 XON/XOFF | EM357 NCP, EmberZNet 5.6.0, EZSP v4 |
| Wi-Fi | wlan0 (brcmfmac, SDIO) | linux-firmware brcmfmac4334-sdio.bin; needs the stock nvram as `brcmfmac4334-sdio.wink,hub-v1.txt` |
| RGB LED | `/sys/class/leds/rgb:status` (multicolor PWM) | PWM0 red, PWM1 green, PWM3 blue, active high |

## Userland

- Buildroot 2026.11 on UBIFS in mtd5, with dropbear (key login only) and busybox.
- Wi-Fi and BT drivers are modules, loaded after root mounts.
- A first RAM-boot path (TFTP + `bootm`, with a squashfs inside the initramfs and a tmpfs overlay) is kept for testing. A plain cpio rootfs runs out of memory in 64 MB.
- Update in place over ssh:
  - The rootfs is read-write.
  - Replace a running binary by writing to `/tmp` and `mv`-ing it over the old one.
  - New kernel: `flash_erase /dev/mtd4 0 0 && nandwrite -p /dev/mtd4 uImage-nand`. Verify it with `nanddump | head -c <size> | sha256sum`.
- Busybox has no `stat`, `pgrep` or `nc`.
- The hub has no RTC, so busybox ntpd sets the clock at boot.

## Radios

| Radio | What runs | Notes |
|---|---|---|
| Zigbee | `winkd zigbee` (S60winkd-zigbee) | The NCP is a router in an existing network. EmberZNet 5.6's join scan rejects current Z-Stack coordinators (JOIN_FAILED 0x94), so it is commissioned once with `winkd zigbee-commission`: configured network state, with the network key on stdin. The NCP keeps the network across reboots. |
| Z-Wave | ser2net :6639 | Factory reset the SD3502 (SetDefault), then join it to another controller as a secondary with classic learn mode (`winkd/tools/zw_learn.py`) while that controller runs inclusion. The firmware has no NVM_EXT_READ (0x2A), so the EEPROM can't be backed up through the Serial API. |
| Bluetooth | `winkd btproxy` (S61winkd-btproxy) | Scans over a raw HCI socket (no bluetoothd) and proxies GATT connections through kernel L2CAP ATT sockets (3 slots). The kernel only creates LE connections once LE is enabled through mgmt (`Set LE`), which winkd does at start; its connection scan leaves scanning off, so winkd restarts it. Serves Home Assistant over the ESPHome native API with Noise encryption (key in `/var/lib/winkd/api.key`, created on first start): raw advertisements, scanner state, connections, DeviceCapabilitiesResponse (HA requires messages 149/150). The same API carries the status LED as an RGB light (state saved in `/var/lib/winkd/led`) and CPU temperature, uptime, memory and load sensors. |
| Lutron | stock `lutron-core` 00.06.00 (S62lutron-core), bridged by `winkd btproxy` | A proprietary glibc binary from the stock rootfs, run through its own `ld-linux`. It opens `/dev/ttyLUTRON`, a pty that `winkd lutron-relay` connects byte-for-byte to ttyAPP2; the relay decodes the coprocessor's button reports (0x0500), which lutron-core never passes to its clients, and sends them to btproxy. btproxy keeps one `lutron-core-client -i` session for pairing: `RequestEnterAddressingMode`, the held device arrives as `DevicePresentResponse`, then `RequestAddressDevice`. lutron-core only addresses classes in its catalogue (`SupportedDevices`); `catalog-extra.sql`, applied at every start, adds the 4-button Pico class 0x01070221. Pico buttons come from its SQLite DB (`sqlite3 -readonly`). `TRACE=/file /etc/init.d/S62lutron-core restart` logs every link frame. Coprocessor firmware 3.1.2. See `lutron/PROTOCOL.md`. |
| Kidde | ser2net :6641 | unused |
