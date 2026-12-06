"""Join the Wink EM357 NCP to an existing Zigbee network as a router (dev tool;
the hub daemon does the same). usage: em357_join.py HOST:PORT scan|join [seconds]"""
import struct, sys, time, pathlib
sys.path.insert(0, str(pathlib.Path(__file__).parent))
from ezsp import Ash

CHANNEL, PAN, TXP = 11, 0xEEEC, 8
import os
EXT_PAN = bytes(8) if os.environ.get("ANYEXT") else bytes.fromhex("11754a4fcb376935")[::-1]       # Ember: little-endian
ZA09 = b"ZigBeeAlliance09"
MODEL, MFR = b"WinkHub-EM357-Router", b"Wink"

def cfg(a):
    import os
    txm = int(os.environ.get("TXMODE", "-1"))
    for cid, val in ((0x0C, 2), (0x0D, 5)) + (((0x17, txm),) if txm >= 0 else ()):   # STACK_PROFILE=PRO, SECURITY_LEVEL=5, TX_POWER_MODE
        st = a.ezsp(0x53, struct.pack("<BH", cid, val))[0]
        print("setConfig 0x%02x=%d status 0x%02x" % (cid, val, st))
    # endpoint 1: HA profile, Range Extender (0x0008); in: Basic, Identify
    st = a.ezsp(0x02, struct.pack("<BHHBBB", 1, 0x0104, 0x0008, 0, 2, 0) + struct.pack("<HH", 0x0000, 0x0003))[0]
    print("addEndpoint status 0x%02x" % st)

def basic_attr(aid):
    s = lambda b: bytes([0x42, len(b)]) + b
    return {0x0000: bytes([0x20, 3]), 0x0001: bytes([0x20, 1]), 0x0002: bytes([0x20, 0x56]),
            0x0003: bytes([0x20, 1]), 0x0004: s(MFR), 0x0005: s(MODEL), 0x0006: s(b"20261205"),
            0x0007: bytes([0x30, 1]), 0x4000: s(b"EmberZNet 5.6.0")}.get(aid)

def handle(a, fid, p):
    if fid == 0x19:
        print("stackStatus 0x%02x" % p[0]); return p[0]
    if fid == 0x1B:
        ch, pan = p[0], p[1] | p[2] << 8
        print("  beacon ch %d pan 0x%04x ext %s allowJoin %d profile %d lqi %d rssi %d" %
              (ch, pan, p[3:11][::-1].hex(), p[11], p[12], p[14], struct.unpack("b", p[15:16])[0]))
        return
    if fid == 0x1C:
        print("scanComplete status 0x%02x" % p[1]); return "scan-done"
    if fid == 0x45:  # incomingMessageHandler
        typ = p[0]; prof, clus, sep, dep, opts, grp, seq = struct.unpack("<HHBBHHB", p[1:12])
        sender = p[14] | p[15] << 8; ln = p[18]; msg = p[19:19 + ln]
        print("  rx from 0x%04x prof 0x%04x cluster 0x%04x ep %d->%d zcl %s" % (sender, prof, clus, sep, dep, msg.hex()))
        if clus == 0x0000 and len(msg) >= 3 and msg[0] & 0x03 == 0 and msg[2] == 0x00:  # Read Attributes
            tsn, out = msg[1], bytearray()
            for i in range(3, len(msg) - 1, 2):
                aid = msg[i] | msg[i + 1] << 8; v = basic_attr(aid)
                out += struct.pack("<H", aid) + (b"\x00" + v if v else b"\x86")
            zcl = bytes([0x18, tsn, 0x01]) + out
            aps = struct.pack("<HHBBHHB", 0x0104, 0x0000, dep, sep, 0x0140, 0, 0)
            st = a.ezsp(0x34, struct.pack("<BH", 0, sender) + aps + bytes([0, len(zcl)]) + zcl)[0]
            print("  -> readAttr response status 0x%02x" % st)
        return
    print("callback 0x%02x %s" % (fid, p.hex()))

def pump(a, secs, until=None):
    end = time.time() + secs
    while time.time() < end:
        for fid, p in a.poll(0.5):
            r = handle(a, fid, p)
            if until and r in until: return r

def main():
    a = Ash(sys.argv[1]); a.reset(); print("version", a.ezsp(0x00, bytes([4]))[0])
    cfg(a)
    mode = sys.argv[2]
    if mode == "scan":
        st = a.ezsp(0x1A, struct.pack("<BIB", 1, 1 << CHANNEL, 4))[0]   # active scan
        print("startScan status 0x%02x" % st); pump(a, 10, until={"scan-done"})
    elif mode == "join":
        st = 0x93 if os.environ.get("NOINIT") else a.ezsp(0x17)[0]; print("networkInit 0x%02x" % st)
        if st == 0x00:
            r = pump(a, 10, until={0x90}); print("already on a network" if r == 0x90 else "init no NETWORK_UP")
        else:
            sec = struct.pack("<H", 0x0100 | 0x0800) + ZA09 + bytes(16) + b"\x00" + bytes(8)
            print("setInitialSecurityState 0x%02x" % a.ezsp(0x68, sec)[0])
            prm = EXT_PAN + struct.pack("<HbBBHBI", PAN, TXP, CHANNEL, 0, 0, 0, 1 << CHANNEL)
            NT = int(sys.argv[4]) if len(sys.argv) > 4 else 2   # 2 ROUTER, 3 END_DEVICE
            t0 = time.time(); print("joinNetwork type %d 0x%02x" % (NT, a.ezsp(0x1F, bytes([NT]) + prm)[0]))
            r = pump(a, 30, until={0x90, 0x94, 0x91, 0x96})
            print("join result", hex(r) if r else "timeout", "after %.2fs" % (time.time() - t0))
        r = a.ezsp(0x28); print("params status 0x%02x nodeType %d chan %d pan 0x%04x" % (r[0], r[1], r[13], r[10] | r[11] << 8))
        print("nodeId 0x%04x" % struct.unpack("<H", a.ezsp(0x27)[:2]))
        secs = int(sys.argv[3]) if len(sys.argv) > 3 else 90
        print("serving interview for %ds" % secs); pump(a, secs)

if __name__ == "__main__":
    main()
