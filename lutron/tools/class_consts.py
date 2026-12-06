"""Print hex constants (0x100-0xffff) per method for classes matching a regex."""
import re, sys
src = open(sys.argv[1]).read(); pat = re.compile(sys.argv[2])
for m in re.finditer(r"^// ==== (\S+) @ (\w+)\n(.*?)(?=^// ==== )", src, re.S | re.M):
    name, addr, body = m.groups()
    if pat.search(name.split("::")[0]):
        cs = sorted(set(c for c in re.findall(r"\b0x[0-9a-f]{3,4}\b", body)))
        if cs: print(f"{name:70s} {addr} {' '.join(cs)}")
