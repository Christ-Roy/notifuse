#!/usr/bin/env python3
"""Tout domaine de suivi déclaré dans iac/*/workspace.yaml (veridian_tracking_domain) a son routeur Traefik dans
deploy/k8s/valeurs-prod.yaml (champ `hotes` d'une route). Pourquoi : le 08/11/2026 la reprise du jobspec a perdu le routeur de track.agences-veridian.fr ;
pixel et clics des prospects en 404 pendant un mois, vu le 11/12 par une autre session.
Codes : 0 vert, 1 domaine sans routeur, 2 non abouti (aucun domaine lu : rien n'est prouvé). --selftest : le détecteur
échoue sur des valeurs sans route et passe avec. Depuis la fin de Nomad (23/12/2026), la route vit dans les valeurs k8s."""
import glob, os, re, sys

RACINE = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
DOMAINE = re.compile(r"^\s*veridian_tracking_domain:\s*['\"]?([A-Za-z0-9.-]+)", re.M)


def domaines(textes):
    return sorted({d for t in textes for d in DOMAINE.findall(t)})


def manquants(doms, valeurs):
    hotes = set()
    for liste in re.findall(r"hotes:\s*\[([^\]]*)\]", valeurs):
        hotes.update(h.strip().strip("'\"") for h in liste.split(",") if h.strip())
    return [d for d in doms if d not in hotes]


def selftest():
    iac = ["  veridian_tracking_domain: track.exemple.fr   # commentaire"]
    sans = "      - { nom: prod, hotes: [app.exemple.fr], priorite: 1000 }"
    avec = sans + "\n      - { nom: track, hotes: [track.exemple.fr], priorite: 1000 }"
    ok = manquants(domaines(iac), sans) == ["track.exemple.fr"] and manquants(domaines(iac), avec) == []
    print("SELFTEST OK" if ok else "SELFTEST ÉCHEC")
    return 0 if ok else 1


def main():
    if sys.argv[1:] == ["--selftest"]:
        return selftest()
    textes = [open(p).read() for p in glob.glob(os.path.join(RACINE, "iac", "*", "workspace.yaml"))]
    doms = domaines(textes)
    if not doms:
        print("NON ABOUTI : aucun veridian_tracking_domain lu dans iac/*/workspace.yaml")
        return 2
    valeurs = open(os.path.join(RACINE, "deploy", "k8s", "valeurs-prod.yaml")).read()
    m = manquants(doms, valeurs)
    if m:
        print("ROUGE : domaine(s) de suivi sans route dans deploy/k8s/valeurs-prod.yaml : " + ", ".join(m))
        return 1
    print(f"VERT : {len(doms)} domaine(s) de suivi routé(s) : " + ", ".join(doms))
    return 0


if __name__ == "__main__":
    sys.exit(main())
