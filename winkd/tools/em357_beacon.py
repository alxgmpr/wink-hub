"""Capture raw 802.15.4 beacons with the EM357's mfglib (dev diagnostic).
usage: em357_beacon.py HOST:PORT [channel]"""
import struct, sys, time, pathlib
sys.path.insert(0, str(pathlib.Path(__file__).parent))
from ezsp import Ash
ch = int(sys.argv[2]) if len(sys.argv) > 2 else 11
a = Ash(sys.argv[1]); a.reset(); a.ezsp(0x00, bytes([4]))
print("mfglibStart 0x%02x" % a.ezsp(0x83, b"\x01")[0])
print("setChannel 0x%02x" % a.ezsp(0x8A, bytes([ch]))[0])
for seq in range(3):
    req = bytes([0x03, 0x08, 0x40 + seq, 0xFF, 0xFF, 0xFF, 0xFF, 0x07]) + b"\x00\x00"
    print("send beacon request 0x%02x" % a.ezsp(0x89, bytes([len(req)]) + req)[0])
    for fid, p in a.poll(1.0):
        if fid != 0x8E: continue
        lqi, rssi, ln = p[0], struct.unpack("b", p[1:2])[0], p[2]; f = p[3:3 + ln]
        fcf = f[0] | f[1] << 8
        if fcf & 7 != 0: continue  # beacons only
        pan, src = f[3] | f[4] << 8, f[5] | f[6] << 8
        sf = f[7] | f[8] << 8; pl = f[11:]
        print("BEACON pan 0x%04x src 0x%04x rssi %d sf 0x%04x assocPermit %d panCoord %d" % (pan, src, rssi, sf, sf >> 15 & 1, sf >> 14 & 1))
        print("  payload %s" % pl.hex())
        if len(pl) >= 15:
            print("  protocolId %d stackProfile %d protoVer %d routerCap %d depth %d endDevCap %d ext %s txOffset %s updId %d" %
                  (pl[0], pl[1] & 0xF, pl[1] >> 4, pl[2] >> 2 & 1, pl[2] >> 3 & 0xF, pl[2] >> 7 & 1, pl[3:11][::-1].hex(), pl[11:14].hex(), pl[14]))
print("mfglibEnd 0x%02x" % a.ezsp(0x84)[0])
