"""Send MAC data-request frames (ACK requested) to the PAN coordinator via
mfglib and look for the MAC ACK (dev diagnostic). usage: em357_acktest.py HOST:PORT"""
import struct, sys, pathlib
sys.path.insert(0, str(pathlib.Path(__file__).parent))
from ezsp import Ash
EUI = bytes.fromhex("000d6f000c406579")[::-1]
a = Ash(sys.argv[1]); a.reset(); a.ezsp(0x00, bytes([4]))
a.ezsp(0x83, b"\x01"); a.ezsp(0x8A, bytes([11]))
for pwr in (3, 8):
    print("setPower %d -> 0x%02x" % (pwr, a.ezsp(0x8B, struct.pack("<Hb", 0, pwr))[0]))  # mfglibSetPower(txPowerMode, power)
    for seq in range(0x60, 0x64):
        f = struct.pack("<HB", 0xC863, seq) + struct.pack("<HH", 0xEEEC, 0x0000) + EUI + b"\x04" + b"\x00\x00"
        st = a.ezsp(0x89, bytes([len(f)]) + f)[0]
        got = []
        for fid, p in a.poll(0.3):
            if fid == 0x8E:
                g = p[3:3 + p[2]]
                if (g[0] & 7) == 2: got.append("ACK seq 0x%02x rssi %d" % (g[2], struct.unpack("b", p[1:2])[0]))
        print("  tx seq 0x%02x status 0x%02x -> %s" % (seq, st, got or "no ACK"))
a.ezsp(0x84)
