"""Commission the Wink EM357 NCP onto an existing network as a router using
EMBER_USE_CONFIGURED_NWK_STATE (no join scan). EmberZNet 5.6 refuses the
Z-Stack network in its join scan although the beacon, MAC ACKs, association
and key transport all work (tested by hand via mfglib).
Reads the network key as hex on stdin (never printed).
usage: <print network key hex> | em357_commission.py HOST:PORT [serve_secs]"""
import os, random, struct, sys, time, pathlib
sys.path.insert(0, str(pathlib.Path(__file__).parent))
from ezsp import Ash
import em357_join as J   # constants, cfg(), handle(), pump()

def read_key():
    f = sys.stdin.readline().split()
    k = bytes.fromhex(f[0]); assert len(k) == 16
    return k, int(f[1]) if len(f) > 1 else 0
a = Ash(sys.argv[1]); a.reset(); a.ezsp(0x00, bytes([4])); J.cfg(a)
st = a.ezsp(0x17)[0]; print("networkInit 0x%02x" % st)
if st == 0x00 and J.pump(a, 10, until={0x90}) == 0x90:
    print("already on a network")
else:
    nwk_key, key_seq = read_key()
    TC_EUI = bytes.fromhex("00124b00336c4cc6")[::-1]   # Z2M coordinator = trust center
    bits = 0x0100 | 0x0200 | 0x0040   # HAVE_PRECONFIGURED_KEY | HAVE_NETWORK_KEY | HAVE_TRUST_CENTER_EUI64
    sec = struct.pack("<H", bits) + J.ZA09 + nwk_key + bytes([key_seq]) + TC_EUI
    print("setInitialSecurityState 0x%02x" % a.ezsp(0x68, sec)[0])
    prm = J.EXT_PAN + struct.pack("<HbBBHBI", J.PAN, J.TXP, J.CHANNEL, 3, 0, 0, 1 << J.CHANNEL)   # joinMethod 3
    t0 = time.time(); print("joinNetwork(configured) 0x%02x" % a.ezsp(0x1F, bytes([2]) + prm)[0])
    r = J.pump(a, 20, until={0x90, 0x94, 0x91})
    print("result", hex(r) if r else "timeout", "after %.2fs" % (time.time() - t0))
nid = struct.unpack("<H", a.ezsp(0x27)[:2])[0]
r = a.ezsp(0x28); print("params status 0x%02x nodeType %d chan %d pan 0x%04x nodeId 0x%04x" % (r[0], r[1], r[13], r[10] | r[11] << 8, nid))
if r[0] == 0 and nid < 0xFFF8:
    eui = a.ezsp(0x26)[:8]
    ann = bytes([random.randrange(256)]) + struct.pack("<H", nid) + eui + b"\x8e"   # ZDO Device_annce
    aps = struct.pack("<HHBBHHB", 0x0000, 0x0013, 0, 0, 0x0000, 0, 0)
    st = a.ezsp(0x36, struct.pack("<H", 0xFFFD) + aps + bytes([0x1E, 0, len(ann)]) + ann)[0]   # sendBroadcast
    print("device announce 0x%02x" % st)
secs = int(sys.argv[2]) if len(sys.argv) > 2 else 90
print("serving interview for %ds" % secs); J.pump(a, secs)
