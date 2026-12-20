#!/usr/bin/env python3
"""Reconstitue la vidéo rendue par tourner.sh depuis le journal de lourd : lignes numérotées, émises deux fois,
une copie intacte par numéro, SHA-256 vérifié. Usage : recevoir.py <journal> <sortie.mp4> ; code 0 = déposée."""
import base64, hashlib, re, sys

t = open(sys.argv[1], encoding="utf-8", errors="replace").read()
m = re.search(r"SHA256 ([0-9a-f]{64})", t)
lignes = {}
for n, d in re.findall(r"^(\d{6}):([A-Za-z0-9+/=]+)$", t, re.M):
    if len(d) == 60 or n not in lignes or len(d) > len(lignes[n]):
        lignes.setdefault(n, d)
        if len(d) == 60:
            lignes[n] = d
if not m or not lignes:
    print("RIEN A RECONSTITUER"); sys.exit(2)
nums = sorted(int(n) for n in lignes)
manque = [i for i in range(1, nums[-1] + 1) if f"{i:06d}" not in lignes]
data = base64.b64decode("".join(lignes[f"{i:06d}"] for i in range(1, nums[-1] + 1) if f"{i:06d}" in lignes))
ok = hashlib.sha256(data).hexdigest() == m.group(1)
print(f"lignes {len(lignes)} manquantes {len(manque)} octets {len(data)} empreinte {'OK' if ok else 'DIFFERENTE'}")
if not ok:
    sys.exit(1)
open(sys.argv[2], "wb").write(data)
