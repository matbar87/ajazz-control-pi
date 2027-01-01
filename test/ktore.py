#!/usr/bin/env python3
"""Wybiera testy modułów dla „go test ./internal/modules -run”.

ktore.py czesc 1 3     pierwsza z trzech części, żeby całość szła na kilku maszynach naraz
ktore.py moduly a b    testy modułów a i b oraz te, które nie dotyczą żadnego modułu
ktore.py zmienione X   nazwy modułów zmienionych od zapisu X albo nieobecnych w sklepie; lista plików sklepu na wejściu
"""
import glob, json, os, re, subprocess, sys

os.chdir(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))
IDS = sorted(os.path.basename(os.path.dirname(f)) for f in glob.glob("modules/*/module.json"))


def tests():
    """Nazwa testu → moduły, o których mówi jego treść i funkcje pomocnicze, które woła."""
    funcs = {}
    for f in sorted(glob.glob("internal/modules/*_test.go")):
        for part in re.split(r"^(?=func )", open(f, encoding="utf8").read(), flags=re.M):
            if m := re.match(r"func (\w+)", part): funcs[m[1]] = part
    def ids(name, seen):
        seen.add(name)
        found = {i for i in IDS if re.search(r'"%s[":.]' % i, funcs[name])}
        for other in funcs:
            if other not in seen and not other.startswith("Test") and re.search(r"\b%s\(" % other, funcs[name]): found |= ids(other, seen)
        return found
    return {n: ids(n, set()) for n in funcs if n.startswith("Test")}


def regex(names): return "^(" + "|".join(names) + ")$"


what, args = sys.argv[1], sys.argv[2:]
if what == "czesc":
    i, n = map(int, args)
    print(regex(list(tests())[i - 1::n]))
elif what == "moduly":
    if bad := set(args) - set(IDS): sys.exit("Nie ma modułów: " + ", ".join(bad))
    print(regex([n for n, ids in tests().items() if not ids or ids & set(args)]))
elif what == "zmienione":
    shop = set(sys.stdin.read().split())
    new = {i for i in IDS if f"{i}-{json.load(open(f'modules/{i}/module.json', encoding='utf8'))['version']}.json" not in shop}
    diff = subprocess.run(["git", "diff", "--name-only", args[0], "HEAD", "--", "modules"], capture_output=True, text=True)
    new |= set(IDS) if diff.returncode else {p.split("/")[1] for p in diff.stdout.split()} & set(IDS) # bez punktu odniesienia sprawdza wszystkie
    print(" ".join(sorted(new)))
else: sys.exit(__doc__)
