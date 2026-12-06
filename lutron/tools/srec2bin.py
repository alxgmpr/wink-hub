"""Verify S-record checksums and write a flat binary (gaps filled with 0xFF)."""
import sys
recs, bad, mem = 0, 0, {}
for ln, line in enumerate(open(sys.argv[1], encoding="ascii", errors="replace"), 1):
    line = line.strip()
    if not line.startswith("S"):
        continue
    t, b = line[1], bytes.fromhex(line[2:])
    if (sum(b) & 0xFF) != 0xFF:
        bad += 1; continue
    recs += 1
    alen = {"1": 2, "2": 3, "3": 4}.get(t)
    if alen:
        addr = int.from_bytes(b[1:1 + alen], "big")
        for i, x in enumerate(b[1 + alen:-1]):
            mem[addr + i] = x
    elif t in "789":
        print("entry", hex(int.from_bytes(b[1:-1], "big")))
lo, hi = min(mem), max(mem) + 1
out = bytearray(b"\xff" * (hi - lo))
for a, x in mem.items():
    out[a - lo] = x
open(sys.argv[2], "wb").write(out)
print(f"{recs} records ok, {bad} bad checksum; {len(mem)} bytes, {lo:#x}-{hi:#x}")
