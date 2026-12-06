"""For each *_COMMAND / *_PROCESSOR constructor in lutron-core.c, find the
`local_18 = *DAT_xxxx;` static descriptor, dereference it in the ELF and print
the 8 bytes (two LE words). Usage: cmd_descriptors.py lutron-core lutron-core.c"""
import re, struct, sys
from elftools.elf.elffile import ELFFile
elf_path, c_path = sys.argv[1:3]
raw = open(elf_path, "rb").read(); elf = ELFFile(open(elf_path, "rb"))
def rd(va, n):
    for s in elf.iter_sections():
        a, sz = s["sh_addr"], s["sh_size"]
        if a and a <= va < a + sz and s["sh_type"] != "SHT_NOBITS":
            o = s["sh_offset"] + va - a; return raw[o:o + n]
    return None
src = open(c_path).read()
rows = []
for m in re.finditer(r"^// ==== (\S+) @ (\w+)\n(.*?)(?=^// ==== )", src, re.S | re.M):
    name, addr, body = m.groups(); p = name.split("::")
    if len(p) != 2 or p[0] != p[1]: continue
    d = re.search(r"= \*DAT_([0-9a-f]{8});", body)
    rt = re.search(r"COMMAND_RECEIVER_TYPES\)(\d)", body)
    if not d: continue
    ptr = rd(int(d.group(1), 16), 4)
    if not ptr: continue
    desc = rd(struct.unpack("<I", ptr)[0], 8)
    if not desc: continue
    w0, w1 = struct.unpack("<II", desc)
    rows.append((w0, w1, rt.group(1) if rt else "-", p[0]))
for w0, w1, rt, n in sorted(rows):
    print(f"{w0:#010x} {w1:#010x} rt={rt} {n}")
