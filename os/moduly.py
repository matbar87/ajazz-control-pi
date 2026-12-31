"""Wypisuje moduły jądra razem z zależnościami, w kolejności ładowania."""
import re, sys

deps = {}
for line in open(sys.argv[1]):
    path, rest = line.rstrip("\n").split(":", 1)
    deps[path] = rest.split()
name = {re.sub(r"\.ko.*", "", p.rsplit("/", 1)[1]): p for p in deps}
done = []


def add(p):
    if p in done:
        return
    for d in reversed(deps[p]):
        add(d)
    if p not in done:
        done.append(p)


for m in sys.argv[2:]:
    add(name[m])
print("\n".join(done))
