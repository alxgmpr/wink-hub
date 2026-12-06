"""Hand-rolled MAC association via mfglib to read the coordinator's
association response status (dev diagnostic). usage: em357_assoc.py HOST:PORT"""
import struct, sys, time, pathlib
sys.path.insert(0, str(pathlib.Path(__file__).parent))
from ezsp import Ash
EUI = bytes.fromhex("000d6f000c406579")[::-1]
a = Ash(sys.argv[1]); a.reset(); a.ezsp(0x00, bytes([4]))
a.ezsp(0x83, b"\x01"); a.ezsp(0x8A, bytes([11]))
def tx(f): return a.ezsp(0x89, bytes([len(f) + 2]) + f + b"\x00\x00")[0]
def frames(t):
    out = []
    for fid, p in a.poll(t):
        if fid == 0x8E: out.append(p[3:3 + p[2]])
    return out
req = struct.pack("<HB", 0xC823, 0x70) + struct.pack("<HHH", 0xEEEC, 0x0000, 0xFFFF) + EUI + b"\x01\x8e"
print("assoc req tx 0x%02x" % tx(req))
for g in frames(0.45): print("  rx", g.hex())
dr = struct.pack("<HB", 0xC863, 0x71) + struct.pack("<HH", 0xEEEC, 0x0000) + EUI + b"\x04"
print("data req tx 0x%02x" % tx(dr))
for g in frames(1.0):
    t = g[0] & 7
    if t == 2: print("  ACK seq 0x%02x framePending %d" % (g[2], g[0] >> 4 & 1)); continue
    if t == 3 and len(g) > 20 and g[19] == 0x02 or (t == 3 and b"\x02" in g[-6:-5]):
        pass
    print("  rx", g.hex())
    if t == 3:
        # dst ext + src ext, PAN compressed: fcf2 seq1 pan2 dst8 src8 cmd
        cmd = g[21] if len(g) > 21 else None
        if cmd == 0x02:
            short, st = g[22] | g[23] << 8, g[24]
            print("  ASSOCIATION RESPONSE short 0x%04x status 0x%02x (%s)" % (short, st, {0: "success", 1: "PAN at capacity", 2: "PAN access denied"}.get(st, "?")))
ack = struct.pack("<HB", 0x0002, 0)  # (we never ack: the coordinator will retry/expire)
a.ezsp(0x84)
