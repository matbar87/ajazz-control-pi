"""Włącza SPI w opisie sprzętu (dtb), żeby nie trzeba było zmieniać config.txt na kartach z wcześniejszą wersją systemu."""
import struct, sys

path = sys.argv[1]
b = bytearray(open(path, "rb").read())
_, _, at, strings = struct.unpack(">4I", b[:16])
node, done, cut = [], 0, 0
while True:
    tag, = struct.unpack_from(">I", b, at)
    at += 4
    if tag == 1:  # początek węzła
        end = b.index(0, at)
        node.append(b[at:end].decode())
        at = (end + 4) & ~3
    elif tag == 2:
        node.pop()
    elif tag == 3:  # właściwość
        size, name = struct.unpack_from(">II", b, at)
        label = b[strings + name:b.index(0, strings + name)].decode()
        value = at + 8
        after = (value + size + 3) & ~3
        if node[-1] == "spi@7e204000" and label == "status":
            assert b[value:value + size] == b"disabled\0", b[value:value + size]
            struct.pack_into(">I", b, at, 5)
            b[value:after] = b"okay\0\0\0\0"
            cut, after = after - value - 8, value + 8
            done += 1
        at = after
    elif tag == 9:
        break
assert done == 1, done
b[at:at] = bytes(cut)  # opis jest krótszy, ale reszta pliku zostaje na swoim miejscu
struct.pack_into(">I", b, 36, struct.unpack_from(">I", b, 36)[0] - cut)
open(path, "wb").write(b)
