"""Coproc->host opcode table: each *_PROCESSOR ctor registers `local_18 = <opcode>`
(inline or a literal-pool word DAT_xxxx). Usage: rx_opcodes.py lutron-core lutron-core.c"""
import re, struct, sys
from elftools.elf.elffile import ELFFile
elf_path, c_path = sys.argv[1:3]
raw = open(elf_path, "rb").read(); elf = ELFFile(open(elf_path, "rb"))
def word(va):
    for s in elf.iter_sections():
        a, sz = s["sh_addr"], s["sh_size"]
        if a and a <= va < a + sz and s["sh_type"] != "SHT_NOBITS":
            o = s["sh_offset"] + va - a; return struct.unpack("<I", raw[o:o + 4])[0]
src = open(c_path).read(); rows = []
for m in re.finditer(r"^// ==== (\S+) @ (\w+)\n(.*?)(?=^// ==== )", src, re.S | re.M):
    name, addr, body = m.groups(); p = name.split("::")
    if len(p) != 2 or p[0] != p[1] or not p[0].endswith(("PROCESSOR", "HANDLER")): continue
    v = re.search(r"local_18 = (0x[0-9a-f]+|DAT_([0-9a-f]{8})|\d+);", body)
    if not v: continue
    op = word(int(v.group(2), 16)) if v.group(2) else int(v.group(1), 0)
    rows.append((op, p[0]))
for op, n in sorted(rows): print(f"{op:#06x} {n}")
