#!/usr/bin/env python3
"""Jeton d'app du compte de service plateforme du Hub, pour les épreuves de Mail en CI (13/12/2026, fiche 108).

client_credentials (NOTIFUSE_E2E_CLIENT_ID / NOTIFUSE_E2E_CLIENT_SECRET) → jeton mcps_ → échange RFC 8693 audience=notifuse
→ JWT d'app de 15 min, posé en Bearer sur les routes d'administration de Mail (AdminOrHMAC). Remplace le secret HMAC en CI.

Le Hub de staging peut dormir (Sablier) : la première réponse est une redirection ou une page d'attente. On réessaie ce qui
n'est pas un refus du Hub (réseau, 3xx, 5xx, réponse sans jeton) ; un 4xx est définitif. Même règle que
tests/e2e-veridian/hub-signature.ts.

    python3 jeton_service.py --hub https://hub.staging.veridian.site   → le JWT sur la sortie standard, rien d'autre
Sortie : 0 jeton rendu, 1 refusé par le Hub, 2 non abouti (identifiants absents, Hub muet)."""
import argparse
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

UA = "veridian-e2e-mail/1.0"  # Cloudflare refuse les clients sans nom (403 1010)
# 15/12 : 4 essais (~19 s) ne couvraient pas un réveil Sablier mesuré à ~45 s (1re requête expirée, puis 307 ~25 s) ;
# le run 49495611310 a échoué au déploiement staging. 16 essais, pauses 3, 6, 9 puis 10 s : ~140 s de réveil au plus.
ESSAIS = 16


def pause(essai):
    return min(3 * essai, 10)


class Refus(Exception):
    """Le Hub a refusé (4xx) : définitif."""


class NonAbouti(Exception):
    """Le Hub n'a pas rendu de jeton après tous les essais."""


class _SansRedirection(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


def _demander(url, form, ouvrir, attendre):
    derniere = ""
    for essai in range(1, ESSAIS + 1):
        req = urllib.request.Request(url, data=urllib.parse.urlencode(form).encode(), method="POST",
                                     headers={"Content-Type": "application/x-www-form-urlencoded", "User-Agent": UA})
        try:
            with ouvrir(req, timeout=30) as r:
                texte = r.read().decode(errors="replace")
                try:
                    j = json.loads(texte)
                except ValueError:
                    j = {}
                if j.get("access_token"):
                    return j
                derniere = f"HTTP {r.status} sans access_token"
        except urllib.error.HTTPError as e:
            if 400 <= e.code < 500:
                raise Refus(f"{form['grant_type']} refusé par le Hub (HTTP {e.code}) {e.read()[:160].decode(errors='replace')}")
            derniere = f"HTTP {e.code}"
        except (urllib.error.URLError, OSError) as e:
            derniere = str(e)[:120]
        if essai < ESSAIS:
            attendre(pause(essai))
    raise NonAbouti(f"{form['grant_type']} non abouti après {ESSAIS} essais ({derniere})")


def jeton(hub, client_id, client_secret, audience="notifuse", ouvrir=None, attendre=time.sleep):
    """JWT d'app du compte de service. `ouvrir` : urlopen sans suivre les redirections (Sablier), injectable en test."""
    if ouvrir is None:
        ouvrir = urllib.request.build_opener(_SansRedirection).open
    url = hub.rstrip("/") + "/api/oauth/token"
    cc = _demander(url, {"grant_type": "client_credentials", "client_id": client_id, "client_secret": client_secret},
                   ouvrir, attendre)
    app = _demander(url, {"grant_type": "urn:ietf:params:oauth:grant-type:token-exchange", "subject_token": cc["access_token"],
                          "subject_token_type": "urn:ietf:params:oauth:token-type:access_token", "audience": audience},
                    ouvrir, attendre)
    return app["access_token"]


def identifiants():
    """(id, secret) du compte de service, ou None s'ils ne sont pas posés."""
    cid, sec = os.environ.get("NOTIFUSE_E2E_CLIENT_ID", ""), os.environ.get("NOTIFUSE_E2E_CLIENT_SECRET", "")
    return (cid, sec) if cid and sec else None


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    p.add_argument("--hub", required=True)
    p.add_argument("--audience", default="notifuse")
    a = p.parse_args(argv)
    ids = identifiants()
    if not ids:
        print("NON ABOUTI : NOTIFUSE_E2E_CLIENT_ID / NOTIFUSE_E2E_CLIENT_SECRET absents", file=sys.stderr)
        return 2
    try:
        print(jeton(a.hub, *ids, audience=a.audience))
        return 0
    except Refus as e:
        print(f"REFUS : {e}", file=sys.stderr)
        return 1
    except NonAbouti as e:
        print(f"NON ABOUTI : {e}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
