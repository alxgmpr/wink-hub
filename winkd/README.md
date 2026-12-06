# winkd

Radio daemons for the Wink Hub v1 running mainline Linux + Buildroot
(see ../kernel). One static ARMv5 Go binary.

- `winkd zigbee`: runs the EM357 NCP (EmberZNet 5.6, EZSP v4, ttyAPP4 57600
  XON/XOFF) as a **router on an existing Zigbee network** (Zigbee2MQTT). The
  NCP stack routes and answers ZDO; winkd restores the network from NCP tokens
  after every reset, answers ZCL Basic reads on endpoint 1, and rejoins if the
  network drops. Started by `/etc/init.d/S60winkd-zigbee`, logs to syslog.
- `winkd zigbee-commission -pan 0x.. -extpan .. -channel N -tc <coordinator IEEE>`:
  one-time commissioning with the network key on stdin (hex [seq]); stop the
  daemon first. Uses EMBER_USE_CONFIGURED_NWK_STATE because EmberZNet 5.6's
  join scan rejects current Z-Stack coordinators (beacon, MAC ACK, association
  and key transport were all verified working by hand; see tools/).
- `winkd zigbee-info`: what the NCP holds (no key material).

Build: `./build.sh` (tests, then out/winkd and out/overlay for Buildroot).

`tools/` has the Python ASH/EZSP diagnostics used to bring this up
(ezsp.py, em357_* scan/beacon/ACK/association tests). They talk to the NCP
through ser2net or a tunnel and must not run while winkd owns the tty.
- `winkd btproxy [-key /var/lib/winkd/api.key]`: an ESPHome native-API device
  for Home Assistant on :6053. It is a Bluetooth proxy (raw advertisements,
  scanner mode, GATT connections through kernel L2CAP ATT sockets) and also
  exposes the status LED as an RGB light and CPU temperature, uptime, memory
  and load as sensors. With `-key`, the API is Noise-encrypted like ESPHome's
  `api: encryption:`; the key file is created on first start and HA asks for
  it when adding the device. Started by `/etc/init.d/S61winkd-btproxy`.
  With `-lutron` (default), it also bridges Lutron Pico remotes through the
  stock lutron-core: a "Pair Lutron Pico" button starts pairing, and each
  paired Pico appears in HA as its own device with a button event entity
  (`on`, `favorite`, `off`, `raise`/`lower` and their `_release`). Presses
  come from `lutron-relay`.
- `winkd lutron-relay` - a pty between lutron-core and the Lutron
  coprocessor UART. It passes every byte through, decodes the link frames,
  and sends button reports to btproxy (`-trace` logs every frame).
