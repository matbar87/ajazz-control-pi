"""Składa obraz karty SD: tablica partycji MBR, FAT32 i ext4."""
import os, struct, sys

out, *parts = sys.argv[1:]
MB = 1 << 20
start, table = 4 * MB // 512, b""
with open(out, "wb") as f:
    for path, kind in zip(parts, (0x0C, 0x83)):
        size = os.path.getsize(path) // 512
        table += struct.pack("<B3sB3sII", 0, b"\xfe\xff\xff", kind, b"\xfe\xff\xff", start, size)
        f.seek(start * 512)
        with open(path, "rb") as p:
            while b := p.read(MB):
                f.seek(len(b), 1) if not any(b) else f.write(b)
        start += size
    f.truncate(start * 512)
    f.seek(0)
    f.write(b"\0" * 440 + b"AJPI" + b"\0\0" + table.ljust(64, b"\0") + b"\x55\xaa")
