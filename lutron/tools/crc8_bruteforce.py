import sys
frames=[l.split()[2] for l in open(sys.argv[1])]
def unstuff(h):
    b=bytes.fromhex(h)[1:-1]; o=bytearray(); i=0
    while i<len(b):
        if b[i]==0x7d: o.append(b[i+1]^0x20); i+=2
        else: o.append(b[i]); i+=1
    return bytes(o)
fs=[unstuff(f) for f in frames]
def rev(x,n=8): return int(f'{x:0{n}b}'[::-1],2)
def crc8(d,poly,init,refin,refout,xo):
    c=init
    for x in d:
        if refin: x=rev(x)
        c^=x
        for _ in range(8): c=((c<<1)^poly)&0xff if c&0x80 else (c<<1)&0xff
    if refout: c=rev(c)
    return c^xo
hits=[]
for poly in range(256):
  for init in (0,0xff):
    for refin in (0,1):
      for refout in (0,1):
        for xo in (0,0xff):
          if all(crc8(f[:-1],poly,init,refin,refout,xo)==f[-1] for f in fs): hits.append((hex(poly),hex(init),refin,refout,hex(xo)))
print("CRC-8 hits:",hits)
print("sum8:",all((sum(f[:-1])&0xff)==f[-1] for f in fs),"xor:",all(__import__('functools').reduce(lambda a,b:a^b,f[:-1])==f[-1] for f in fs))
print(len(fs),"frames")
