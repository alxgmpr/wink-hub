# Lutron coprocessor link (ttyAPP2): reverse-engineering notes

Started 2026-12-06. Target: stock Wink `lutron-core` 00.06.00a000 talking to the
Lutron Clear Connect coprocessor (STM32L100RBT6 + CC110L), coproc fw 3.1.2,
serial (unit-specific), device class 0x19010201.

## Sources
- Binaries: `kernel/blobs/opt/lutron/` (lutron-core, lutron-core-client, own glibc).
  Stripped, but RTTI keeps ~400 C++ class names (HDLC link, per-mode coproc links,
  SQLite DB layer, JSON parsers).
- Stock rootfs (`backup/mtd5_rootfs.bin`, extract with `uvx --from ubi_reader ubireader_extract_files`):
  `mfgtests/sdk/tools/lutron-coproc-init.sh` (JSON examples),
  `usr/sbin/lutron-coproc-firmware-update-app` (serial bootloader client; likely embeds the
  coproc firmware `os.s19`), `etc/lutron.d/coproc-os-version`.
- Captures (not in git): an strace of a lutron-core restart and one Ping; `tools/crc8_bruteforce.py` takes the extracted frames.

## Capturing traffic
`strace` is on the hub. Attaching to a running lutron-core (`strace -f -p PID ...`) logs
harmless "Received signal: -1" lines. Launching lutron-core *under* strace makes strace
ignore TERM/INT; stop it with `/etc/init.d/S62lutron-core stop`, then start the service again.
Serial port is fd 7, 115200 8N1 raw; the reader thread logs `read(7 <unfinished>` / `<... read resumed>`.

## Link layer (confirmed on 20/20 frames)
`7E | addr | ctrl | payload... | crc8 | 7E`
- Byte stuffing: 0x7E/0x7D inside the frame → `7D, b^0x20`.
- CRC-8, poly 0x07, init 0x00, no reflection, xorout 0 (CRC-8/SMBUS), over addr+ctrl+payload, unstuffed.
- addr: commands to coproc `02`, commands to host `01`; acknowledgments carry the sender's own address.
- ctrl, I-frame: `NS<<4 | 0x08 | NR` (NS = sender sequence, NR = next expected).
- ctrl, RR (receive ready): `0x88 | NR`.
- ctrl, link setup: host `FC` → coproc `CE`.
- Every I-frame is acknowledged with RR; replies come as separate I-frames.

## Application layer
Payload = 16-bit big-endian opcode + args. Reply opcode = request + 1.

| Opcode | Dir | Args | Meaning |
|---|---|---|---|
| 0x0000 | → | none | coprocessor info request |
| 0x0001 | ← | `19010201 <serial> 03 01 02 1A` | device class, serial, fw 3.1.2, 0x1A (subnet channel?) |
| 0x0002 | → | none | ? (reply 0x0003, no args); likely RF link properties request |
| 0x0004 | → | `1A FFFF 01 00` | set RF link props: channel 0x1A, subnet 0xFFFF, repeater chain 1, link addr 0 |
| 0x0005 | ← | none | ack for 0x0004 |
| 0x0006 | → | none | ? (no I-frame reply); probably "link started / enter normal mode" |
| 0xE203 | → | none | Ping |
| 0xE204 | ← | `00` | Ping response, Status 0 |

## JSON API (lutron-core-client, socket /tmp/lutron-core.sock)
Envelope `{"cmd":"<Name>","args":{...}}`, e.g.
`lutron-core-client.sh -s /tmp/lutron-core.sock -d '{"cmd":"Ping","args":{}}' -o '{"cmd":"PingResponse"}' -t 5`
→ `{"cmd":"PingResponse","args":{"Status":0}}`.
Commands found in strings: Ping, GoToLevel, Raise, Lower, RaiseLowerStop, PresetActivate,
RuntimePropertyQuery/Update, RequestEnterAddressingMode, RequestExitAddressingMode,
RequestAddressDevice, RequestUnaddressDevice, ReportDeviceOOB, RequestUpdateObjectName,
RequestAdd/Update/DeletePresetAssignment, RequestAdd/DeleteColumnProgramming,
SetFunctionTestsComplete (stock factory script runs this to "enable RF").

## Opcode tables (static RE, 2026-12-06)

Sources: `decomp/rx-opcodes.txt` (from `tools/rx_opcodes.py`: each lutron-core `*_CMD_PROCESSOR`
registers its opcode in a map) and the coprocessor firmware's dispatcher
(`decomp/coproc-os-03.01.02_0x08003000.bin.c`, around line 9100). Convention: request N,
failure N+1, success N+2 (simple requests: reply N+1). Names are lutron-core class names.

### Coprocessor → host (handled by lutron-core)
| Op | Name |
|---|---|
| 0x0001 | coproc info response |
| 0x0003 | RF info response |
| 0x0005 | addressed-devices response |
| 0x0101 / 0x0102 | enter link addressing: failure / success |
| 0x0104 | link addressing exited |
| 0x0105 | addressing: device identify (device found while pairing) |
| 0x0107 / 0x0108 | assign device address: failure / success |
| 0x010A / 0x010B | unaddress device: failure / success |
| 0x0115 / 0x0116 | partial OOB device: failure / success |
| 0x0118 | report device OOB |
| 0x0201 / 0x0202 | transfer preset: failure / success |
| 0x0204 / 0x0205 | delete preset: failure / success |
| 0x0300 | transfer component record (coproc-initiated) |
| 0x0301 / 0x0302 | transfer component record: failure / success |
| 0x0304 / 0x0305 | extract component record: failure / success |
| 0x0307 / 0x0308 | sync runtime databases: failure / success |
| 0x0311 / 0x0312 | affiliate command source with destination: failure / success |
| 0x0500 | report event |
| 0x0501 | preset activate (incoming, e.g. remote button) |
| 0x050D / 0x0510 / 0x0513 | raise / lower / raise-lower stop (incoming) |
| 0x0514 / 0x0515 | assignment command: failure / success |
| 0x0521 | report property update (e.g. level changed) |
| 0x0523 / 0x0524 | system status query: failure / success |
| 0x0525 | report RF property update |
| 0xE204 | ping response |
| 0xE206 | set-function-tests-complete response |

Also registered with small values: 0x0004 (AD status "device exists with conflict"),
0x000A (device identified, generic), 0x002B (preset processor). These are likely status or
sub-type codes inside a message, not link opcodes.

### Host → coprocessor (accepted by coproc fw 3.1.2)
Startup: 0x0000 info, 0x0002 RF info, 0x0004 set RF link props, 0x0006 (link started).
Dispatcher: 0x0100 0x0103 0x0106 0x0109 0x010C 0x010D 0x0110 0x0111 0x0114 0x0117,
0x0200 0x0203, 0x0300 0x0303 0x0306 0x0309 0x030D 0x0310, 0x0400 0x0404,
0x0501 0x0504 0x0507 0x050A 0x050D 0x0510 0x0513 0x0516 0x0519 0x051C 0x0522 0x0526,
0x0600-0x061F (every 3), 0xE100 0xE101 0xE203 0xE205.
Inferred names from response pairs: 0x0100 enter addressing, 0x0103 exit addressing,
0x0106 assign device address, 0x0109 unaddress device, 0x0114 partial OOB, 0x0200 transfer preset,
0x0203 delete preset, 0x0300 transfer component record, 0x0303 extract component record,
0x0306 sync runtime DBs, 0x0310 affiliate src/dest, 0x0501 preset activate, 0x050D raise,
0x0510 lower, 0x0513 stop, 0x0522 system status query, 0xE203 ping, 0xE205 set function tests complete.
Unknown: which of 0x0504-0x051C is GoToLevel / assignment command; 0x04xx, 0x06xx (likely diagnostics), 0xE1xx.

### Button reports (captured 2026-12-06)
Captured by `winkd lutron-relay` (a pty between lutron-core and ttyAPP2) from a 4-button
Pico, class 0x01070221, serial SSSSSSSS, link address 5, buttons on / raise / lower / off
on components 8 / 9 / 10 / 11. Every press and every release is one 0x0500 report.
lutron-core does not pass these to its JSON clients, and logs "Could not find a component
record" for components missing from its DB.

```
0500 | seq | serial (4) | component (2) | action | len | data
05 00  81   SS SS SS SS   00 08           00       00          on pressed
05 00  82   SS SS SS SS   00 08           01       00          on released
```
- action: 0 press, 1 release. A held button is a press and, later, a release.
- seq cycles 0x81, 0x82, 0x83, 0x84.

The coprocessor follows a report with the programmed action:

| Frame | When |
|---|---|
| `0501 82 SSSSSSSS 0020 0000` | on released (preset 0x20) |
| `0501 82 SSSSSSSS 0021 0000` | off released (preset 0x21) |
| `050D 81 SSSSSSSS` | raise pressed |
| `0510 83 SSSSSSSS` | lower pressed |
| `0513 .. SSSSSSSS 0001 0052`, `0000 0069`, `0100 C3` | raise/lower released (stop); trailing bytes not decoded |

### Pairing (JSON, lutron-core 00.06.00)
`RequestEnterAddressingMode` → `AddressingModeResponse` {Status 0}. The held device arrives as
`DevicePresentResponse` {SerialNumber, DeviceClass, LinkAddress 0x7F, FirmwareRevision "255.255",
Status 3}. Then `RequestAddressDevice` {Name, SerialNumber, DeviceClass} → `AddressDeviceResponse`
(Status 0, or 12 when the class matches no `SupportedDevices` row), and lutron-core exits
addressing itself. `RequestUnaddressDevice` {SerialNumber} → `UnaddressDeviceResponse` {Status 0}.
Replies are broadcast to every connected client.

## Coprocessor firmware
Embedded in `stock/lutron-coproc-firmware-update-app` as a scrambled S-record file; extracted
with `tools/extract_coproc_fw.py` (printable-char shift cipher, key = 0x30EE mod 95, +1 per char).
- `stock/coproc-os-03.01.02.s19`: 5963 records, all checksums valid. S0 = "bin/CoProcApplication/CoProcApplication…".
- `stock/coproc-os-03.01.02_0x08003000.bin` (`tools/srec2bin.py`): 95,268 bytes, 0x08003000-0x0801FB10,
  SP 0x20002800, reset 0x080186A1. Bootloader occupies 0x08000000-0x08002FFF (not in the image).
- Ghidra projects (`ghidra/`): `lutron` (lutron-core, RTTI classes recovered), `updater`, `coproc`
  (raw Cortex-M3 at 0x08003000). Full decompiles in `decomp/`.

## Open
- Payload layouts: GoToLevel/assignment command, the tail of 0x0513, pairing (0x0100-0x0108), property update 0x0521.
- Whether RF is enabled on this unit (SetFunctionTestsComplete state).
- RF layer inside the coproc firmware (CC110L driver, Clear Connect packet format).
