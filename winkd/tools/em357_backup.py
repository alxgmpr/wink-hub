"""Save the Wink's own Zigbee network (stored in the EM357 NCP tokens) to a
gitignored JSON before the NCP is repurposed. Prints no key material."""
import json, sys, time, pathlib
sys.path.insert(0, str(pathlib.Path(__file__).parent))
from ezsp import Ash
OUT = pathlib.Path.home() / "wink-hub/kernel/blobs/em357-wink-network.json"
a = Ash(sys.argv[1]); a.reset(); a.ezsp(0x00, bytes([4]))
st = a.ezsp(0x17)  # networkInit
print("networkInit status 0x%02x" % st[0])
for fid, p in a.poll(4):
    print("callback 0x%02x %s" % (fid, p.hex()))
r = a.ezsp(0x28)  # getNetworkParameters
print("status 0x%02x nodeType %d" % (r[0], r[1]))
prm = r[2:]
ext, pan, txp, ch = prm[0:8], prm[8] | prm[9] << 8, prm[10], prm[11]
print("extPan %s pan 0x%04x channel %d txpower %d" % (ext[::-1].hex(), pan, ch, txp if txp < 128 else txp - 256))
keys = {}
for name, kt in (("network", 3), ("tc_link", 1)):
    k = a.ezsp(0x6A, bytes([kt]))
    keys[name] = {"status": k[0], "raw": k[1:].hex()}
eui = a.ezsp(0x26)[::-1].hex()
OUT.write_text(json.dumps({"eui64": eui, "params_raw": r.hex(), "keys": keys,
    "saved": time.strftime("%Y-%m-%dT%H:%M:%S")}, indent=2))
print("saved", OUT, "(keys not printed)")
