"""Factory-reset the Wink SD3502 and put it in classic learn mode so an
existing primary (Z-Wave JS) can include it as a secondary controller.
usage: zw_learn.py HOST:PORT [--no-reset] [secs]"""
import sys, time, pathlib
sys.path.insert(0, str(pathlib.Path(__file__).parent))
from zw import ZW
z = ZW(sys.argv[1]); args = sys.argv[2:]
secs = int(next((a for a in args if a.isdigit()), "60"))
def callback(func, fid, timeout):
    end = time.time() + timeout
    while time.time() < end:
        r = z.recv(end - time.time())
        if r and r[0] == 0x00 and r[1] == func and r[2][:1] == bytes([fid]): return r[2]
        if r: print("  frame type %d func 0x%02x %s" % (r[0], r[1], r[2].hex()))
if "--no-reset" not in args:
    fid = z.next_fid(); z.s.sendall(z._frame(0x42, bytes([fid])))
    print("SetDefault callback", callback(0x42, fid, 10)); time.sleep(1.5)
hid = z.req(0x20); print("homeId %08x nodeId %d" % (int.from_bytes(hid[:4], "big"), hid[4]))
# NIF: listening, generic static controller (0x02), specific PC controller (0x01), no CCs
z.s.sendall(z._frame(0x03, bytes([0x01, 0x02, 0x01, 0x00]))); time.sleep(0.3)
fid = z.next_fid(); z.s.sendall(z._frame(0x50, bytes([0x01, fid])))   # ZW_SET_LEARN_MODE_CLASSIC
print("learn mode on for %ds" % secs)
end = time.time() + secs; result = None
while time.time() < end:
    r = z.recv(end - time.time())
    if not r: continue
    if r[0] == 0x00 and r[1] == 0x50 and r[2][:1] == bytes([fid]):
        st = r[2][1]; print("  learn status %d %s" % (st, {1: "started", 6: "DONE", 7: "FAILED", 0x80: "deleted"}.get(st, "?")), r[2].hex())
        if st in (6, 7, 0x80): result = st; break
    else:
        print("  frame type %d func 0x%02x %s" % (r[0], r[1], r[2].hex()))
z.s.sendall(z._frame(0x50, bytes([0x00, 0x00])))   # learn mode off
time.sleep(0.5)
hid = z.req(0x20); print("now homeId %08x nodeId %d" % (int.from_bytes(hid[:4], "big"), hid[4]))
cc = z.req(0x05); print("controller capabilities 0x%02x (secondary=%d)" % (cc[0], cc[0] & 1))
