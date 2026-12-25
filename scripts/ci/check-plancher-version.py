#!/usr/bin/env python3
"""Plancher de version : aucune image plus ancienne que PLANCHER ne repart en service (prod et recette).

Pourquoi (infra, 25/12/2026) : l'ancien journal veridian_send_decisions n'est plus écrit depuis ad1ffe2ba (05:44:36Z) ;
il est copié sur le Drive puis retiré. Une image d'avant ad1ffe2ba écrirait de nouveau dans une table copiée, ou
dans une table supprimée. La version servie se choisit dans deploy/k8s/valeurs-*.yaml (image.tag, « v62.0-veridian.<sha> ») :
ce contrôle tourne au pre-push, en CI, et dans le retour arrière de la CI avant qu'il ne pousse.

Codes : 0 la version descend du plancher · 1 une version plus ancienne · 2 non abouti (tag illisible, commit inconnu,
git absent). --selftest : refuse le parent du plancher, accepte le plancher lui-même."""
import os, re, subprocess, sys

PLANCHER = "ad1ffe2ba"
RACINE = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
FICHIERS = ["deploy/k8s/valeurs-prod.yaml", "deploy/k8s/valeurs-staging.yaml"]
TAG = re.compile(r'^\s{2}tag:\s*"?v[0-9.]+-veridian\.([0-9a-f]{7,40})"?', re.M)


def descend(sha):
    """True si sha descend du plancher (ou l'est), False sinon, None si git ne sait pas répondre."""
    for c in (PLANCHER, sha):
        if subprocess.run(["git", "-C", RACINE, "cat-file", "-e", c + "^{commit}"], capture_output=True).returncode != 0:
            return None
    r = subprocess.run(["git", "-C", RACINE, "merge-base", "--is-ancestor", PLANCHER, sha], capture_output=True)
    return {0: True, 1: False}.get(r.returncode)


def selftest():
    parent = subprocess.run(["git", "-C", RACINE, "rev-parse", PLANCHER + "^"], capture_output=True, text=True).stdout.strip()
    ok = bool(parent) and descend(parent) is False and descend(PLANCHER) is True
    print("SELFTEST OK" if ok else "SELFTEST ÉCHEC (ou historique trop court : fetch-depth 0)")
    return 0 if ok else 2


def main():
    if sys.argv[1:] == ["--selftest"]:
        return selftest()
    rc = 0
    for f in FICHIERS:
        m = TAG.search(open(os.path.join(RACINE, f)).read())
        if not m:
            print(f"NON ABOUTI : aucun image.tag lisible dans {f}")
            return 2
        v = descend(m.group(1))
        if v is None:
            print(f"NON ABOUTI : {f} sert {m.group(1)}, commit inconnu de git (historique trop court ?)")
            return 2
        if not v:
            print(f"ROUGE : {f} sert {m.group(1)}, plus ancien que le plancher {PLANCHER} (ancien journal, fiche 119)")
            rc = 1
        else:
            print(f"VERT : {f} sert {m.group(1)}, au-dessus du plancher {PLANCHER}")
    return rc


if __name__ == "__main__":
    sys.exit(main())
