"""List hex constants in constructors of *_COMMAND / *_PROCESSOR / *_HANDLER classes."""
import re, sys
src = open(sys.argv[1]).read()
for m in re.finditer(r"^// ==== (\S+) @ (\w+)\n(.*?)(?=^// ==== )", src, re.S | re.M):
    name, addr, body = m.groups()
    p = name.split("::")
    if len(p) == 2 and p[0] == p[1] and re.search(r"(COMMAND|PROCESSOR|HANDLER)$", p[0]):
        cs = sorted(set(re.findall(r"\b0x[0-9a-f]{3,4}\b", body)))
        if cs:
            print(f"{p[0]:60s} {addr} {' '.join(cs)}")
