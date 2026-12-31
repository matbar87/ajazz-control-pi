"""Wypakowuje oprogramowanie kart Wi-Fi z Zero W i Zero 2 W: wifi.py <repo> <wersja> <katalog>."""
import os, posixpath, re, subprocess, sys

repo, rev, out = sys.argv[1:]
DIR = "debian/added-firmware/brcm/"
WANT = re.compile(r"brcmfmac(43430|43430b0|43436|43436s)-sdio\.(raspberrypi,model-zero-(2-)?w\.)?(bin|clm_blob|txt)$")


def git(*a):
    return subprocess.run(["git", "-C", repo, *a], check=True, stdout=subprocess.PIPE).stdout


def read(path):
    mode, _, sha = git("ls-tree", rev, path).split()[:3]
    data = git("cat-file", "blob", sha.decode())
    if mode == b"120000":  # dowiązanie
        return read(posixpath.normpath(posixpath.join(posixpath.dirname(path), data.decode())))
    return data


for path in git("ls-tree", "--name-only", rev, DIR).decode().split():
    if WANT.search(path):
        with open(os.path.join(out, os.path.basename(path)), "wb") as f:
            f.write(read(path))
