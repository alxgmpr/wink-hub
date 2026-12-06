"""Extract and descramble the Lutron coprocessor S-record image embedded in
Wink's lutron-coproc-firmware-update-app (fw 03.01.02).

Cipher (from FUN_00009250): for each printable byte c (0x20..0x7e),
plain = (c - 0x20 - k) mod 95 + 0x20, with k = seed mod 95 incremented
(mod 95) after every printable byte. Non-printable bytes pass through.
Usage: uv run --with pyelftools python -I extract_coproc_fw.py UPDATER OUT.s19
"""
import sys, struct
from elftools.elf.elffile import ELFFile

POOL = {"size": 0x98FC, "blob": 0x9904, "seed": 0x9918}

def read_va(elf, raw, va, n):
    for s in elf.iter_sections():
        a, sz = s["sh_addr"], s["sh_size"]
        if a and a <= va < a + sz and s["sh_type"] != "SHT_NOBITS":
            off = s["sh_offset"] + va - a
            return raw[off:off + n]
    raise ValueError(hex(va))

def main(src, dst):
    raw = open(src, "rb").read()
    elf = ELFFile(open(src, "rb"))
    word = lambda va: struct.unpack("<I", read_va(elf, raw, va, 4))[0]
    size, blob, seed = (word(POOL[k]) for k in ("size", "blob", "seed"))
    print(f"blob @ {blob:#x}, {size} bytes, seed {seed:#x} (k0={seed % 95})")
    data = bytearray(read_va(elf, raw, blob, size))
    k = seed % 95
    for i, c in enumerate(data):
        if 0x20 <= c <= 0x7E:
            data[i] = (c - 0x20 - k) % 95 + 0x20
            k = (k + 1) % 95
    open(dst, "wb").write(data)
    print(data[:200].decode("ascii", "replace"))

if __name__ == "__main__":
    main(*sys.argv[1:3])
