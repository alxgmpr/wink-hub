"""Minimal Z-Wave Serial API client (500 series) through ser2net, dev tool.
usage: zw.py HOST:PORT info | backup FILE"""
import socket, struct, sys, time

class ZW:
    def __init__(self, addr):
        h, p = addr.rsplit(":", 1)
        self.s = socket.create_connection((h, int(p)), timeout=5); self.buf = b""; self.fid = 0x10
    def _frame(self, func, params=b""):
        body = bytes([len(params) + 3, 0x00, func]) + params
        cs = 0xFF
        for b in body: cs ^= b
        return b"\x01" + body + bytes([cs])
    def recv(self, timeout):
        end = time.time() + timeout
        while time.time() < end:
            while self.buf and self.buf[0] in (0x06, 0x15, 0x18): self.buf = self.buf[1:]   # ACK/NAK/CAN
            if len(self.buf) >= 2 and self.buf[0] == 0x01 and len(self.buf) >= self.buf[1] + 2:
                n = self.buf[1]; f, self.buf = self.buf[:n + 2], self.buf[n + 2:]
                self.s.sendall(b"\x06")
                return f[2], f[3], f[4:-1]   # type, func, params
            if self.buf and self.buf[0] != 0x01: self.buf = self.buf[1:]; continue
            self.s.settimeout(max(0.05, end - time.time()))
            try: d = self.s.recv(512)
            except socket.timeout: return None
            if not d: return None
            self.buf += d
        return None
    def req(self, func, params=b"", timeout=2):
        self.s.sendall(self._frame(func, params))
        end = time.time() + timeout
        while time.time() < end:
            r = self.recv(end - time.time())
            if r and r[0] == 0x01 and r[1] == func: return r[2]
        raise RuntimeError("no response to 0x%02x" % func)
    def next_fid(self):
        self.fid = self.fid + 1 if self.fid < 0xFE else 0x10; return self.fid

def nodes_from_bitmask(bm):
    return [i * 8 + b + 1 for i, v in enumerate(bm) for b in range(8) if v >> b & 1]

if __name__ == "__main__":
    z = ZW(sys.argv[1]); cmd = sys.argv[2]
    if cmd == "info":
        v = z.req(0x15); print("version", v[:-2].decode(errors="replace"), "library type", v[-1])
        cap = z.req(0x07); funcs = nodes_from_bitmask(cap[8:])
        print("appl ver %d.%d manuf 0x%04x type 0x%04x id 0x%04x" % (cap[0], cap[1], *struct.unpack(">HHH", cap[2:8])))
        print("supported funcs:", " ".join("%02x" % f for f in funcs))
        hid = z.req(0x20); print("homeId %08x nodeId %d" % (struct.unpack(">I", hid[:4])[0], hid[4]))
        ini = z.req(0x02); n = ini[2]; print("init: ver %d caps 0x%02x nodes %s" % (ini[0], ini[1], nodes_from_bitmask(ini[3:3 + n])))
        cc = z.req(0x05); print("controller capabilities 0x%02x (secondary=%d, other-network=%d, SIS present=%d, was real primary=%d, SUC=%d)" %
              (cc[0], cc[0] & 1, cc[0] >> 1 & 1, cc[0] >> 2 & 1, cc[0] >> 3 & 1, cc[0] >> 4 & 1))
    elif cmd == "backup":
        out = bytearray(); off = 0; size = int(sys.argv[4]) if len(sys.argv) > 4 else 16384
        while off < size:
            r = z.req(0x2A, struct.pack(">BHH", off >> 16, off & 0xFFFF, 64))   # NVM_EXT_READ_LONG_BUFFER
            out += r[:64]; off += 64
        open(sys.argv[3], "wb").write(out); print("saved %d bytes to %s" % (len(out), sys.argv[3]))
