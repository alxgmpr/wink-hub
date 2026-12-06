"""Minimal ASH + EZSP (legacy frame format, v4-v7) client for the Wink Hub EM357.
Dev tool: talks to the NCP through ser2net (tcp 6638) or a local tunnel.
usage: ezsp.py HOST:PORT version | netinfo"""
import socket, sys, time

FLAG, ESC, CANCEL, SUB = 0x7E, 0x7D, 0x1A, 0x18
RESERVED = {FLAG, ESC, 0x11, 0x13, SUB, CANCEL}

def crc16(data):
    crc = 0xFFFF
    for b in data:
        crc ^= b << 8
        for _ in range(8):
            crc = ((crc << 1) ^ 0x1021) if crc & 0x8000 else (crc << 1)
            crc &= 0xFFFF
    return crc

def randomize(data):
    out, r = bytearray(), 0x42
    for b in data:
        out.append(b ^ r)
        r = (r >> 1) ^ 0xB8 if r & 1 else r >> 1
    return bytes(out)

def stuff(data):
    out = bytearray()
    for b in data:
        if b in RESERVED: out += bytes([ESC, b ^ 0x20])
        else: out.append(b)
    return bytes(out)

def frame(body):
    c = crc16(body)
    return stuff(body + bytes([c >> 8, c & 0xFF])) + bytes([FLAG])

class Ash:
    def __init__(self, addr):
        h, p = addr.rsplit(":", 1)
        self.s = socket.create_connection((h, int(p)), timeout=5)
        self.buf = bytearray(); self.tx = 0; self.rx = 0; self.ezseq = 0
        self.callbacks = []  # (frame_id, params) of async callbacks

    def _frames(self, timeout):
        end = time.time() + timeout
        while time.time() < end:
            i = self.buf.find(bytes([FLAG]))
            if i >= 0:
                raw, self.buf = self.buf[:i], self.buf[i + 1:]
                j = raw.rfind(bytes([CANCEL]))
                if j >= 0: raw = raw[j + 1:]
                out, esc = bytearray(), False
                for b in raw:
                    if b in (0x11, 0x13): continue
                    if b == ESC: esc = True; continue
                    out.append(b ^ 0x20 if esc else b); esc = False
                if len(out) >= 3 and crc16(out[:-2]) == (out[-2] << 8 | out[-1]):
                    yield bytes(out[:-2])
                continue
            self.s.settimeout(max(0.05, end - time.time()))
            try:
                d = self.s.recv(512)
            except socket.timeout:
                return
            if not d: return
            self.buf += d

    def reset(self):
        self.s.sendall(bytes([CANCEL]) + frame(bytes([0xC0])))
        for f in self._frames(5):
            if f[0] == 0xC1:
                self.tx = self.rx = 0
                return f[1], f[2]  # ash version, reset code
        raise RuntimeError("no RSTACK")

    def ezsp(self, frame_id, params=b"", timeout=3):
        """Send one EZSP command (legacy frame), return response params."""
        seq = self.ezseq; self.ezseq = (self.ezseq + 1) & 0xFF
        payload = bytes([seq, 0x00, frame_id]) + params
        ctl = (self.tx << 4) | self.rx
        self.tx = (self.tx + 1) & 7
        self.s.sendall(frame(bytes([ctl]) + randomize(payload)))
        for f in self._frames(timeout):
            c = f[0]
            if c & 0x80 == 0:  # DATA
                self.rx = ((c >> 4) + 1) & 7
                self.s.sendall(frame(bytes([0x80 | self.rx])))  # ACK
                p = randomize(f[1:])
                if p[1] & 0x18:  # callback
                    self.callbacks.append((p[2], p[3:]))
                    continue
                if p[0] == seq and p[2] == frame_id:
                    return p[3:]
            elif c & 0xE0 == 0xC0 and c == 0xC2:
                raise RuntimeError(f"ASH ERROR frame {f.hex()}")
        raise RuntimeError(f"no response to EZSP 0x{frame_id:02x}")

    def poll(self, timeout):
        """Collect async callbacks for up to timeout seconds."""
        for f in self._frames(timeout):
            c = f[0]
            if c & 0x80 == 0:
                self.rx = ((c >> 4) + 1) & 7
                self.s.sendall(frame(bytes([0x80 | self.rx])))
                p = randomize(f[1:])
                self.callbacks.append((p[2], p[3:]))
        cb, self.callbacks = self.callbacks, []
        return cb

if __name__ == "__main__":
    a = Ash(sys.argv[1])
    print("RSTACK ash v%d reset code 0x%02x" % a.reset())
    r = a.ezsp(0x00, bytes([4]))
    print("version: protocol %d stackType %d stack 0x%04x" % (r[0], r[1], r[2] | r[3] << 8))
    if r[0] != 4:
        r = a.ezsp(0x00, bytes([r[0]]))
        print("renegotiated: protocol %d" % r[0])
    if len(sys.argv) > 2 and sys.argv[2] == "netinfo":
        st = a.ezsp(0x18)  # networkState
        print("networkState", st.hex())
        try:
            r = a.ezsp(0x28)  # getNetworkParameters
            print("getNetworkParameters", r.hex())
        except RuntimeError as e:
            print(e)
        r = a.ezsp(0x26)  # getEui64
        print("eui64", r[::-1].hex(":"))
