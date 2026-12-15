"""Hors ligne : jeton_service.py contre des réponses simulées. Aucune connexion réelle.

    nice -n 19 python3 -m unittest scripts/e2e/test_jeton_service.py"""
import io
import json
import os
import sys
import unittest
from unittest import mock
import urllib.error
import urllib.parse

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import jeton_service as js  # noqa: E402


class Reponse(io.BytesIO):
    def __init__(self, corps, status=200):
        super().__init__(corps.encode())
        self.status = status

    def __enter__(self):
        return self

    def __exit__(self, *a):
        return False


def erreur(code, corps=""):
    return urllib.error.HTTPError("https://hub.test/api/oauth/token", code, "x", {}, io.BytesIO(corps.encode()))


class FauxHub:
    """Rend, dans l'ordre, les réponses prévues ; journalise les formulaires reçus."""

    def __init__(self, *reponses):
        self.reponses, self.recus = list(reponses), []

    def __call__(self, req, timeout=None):
        self.recus.append((req.full_url, req.get_header("User-agent"), dict(urllib.parse.parse_qsl(req.data.decode()))))
        r = self.reponses.pop(0)
        if isinstance(r, Exception):
            raise r
        return r


OK_CC = Reponse(json.dumps({"access_token": "mcps_x"}))


def ok_app():
    return Reponse(json.dumps({"access_token": "jwt-app", "expires_in": 900}))


class Cas(unittest.TestCase):
    def test_client_credentials_puis_echange_vers_notifuse(self):
        hub = FauxHub(OK_CC, ok_app())
        self.assertEqual(js.jeton("https://hub.test/", "id", "sec", ouvrir=hub, attendre=lambda s: None), "jwt-app")
        (u1, ua1, f1), (u2, ua2, f2) = hub.recus
        self.assertEqual(u1, "https://hub.test/api/oauth/token")
        self.assertEqual(ua1, js.UA)
        self.assertEqual((f1["grant_type"], f1["client_id"], f1["client_secret"]), ("client_credentials", "id", "sec"))
        self.assertEqual(f2["grant_type"], "urn:ietf:params:oauth:grant-type:token-exchange")
        self.assertEqual((f2["subject_token"], f2["audience"]), ("mcps_x", "notifuse"))

    def test_hub_endormi_redirige_puis_repond(self):
        pauses = []
        hub = FauxHub(erreur(307), Reponse(json.dumps({"access_token": "mcps_x"})), ok_app())
        self.assertEqual(js.jeton("https://hub.test", "id", "sec", ouvrir=hub, attendre=pauses.append), "jwt-app")
        self.assertEqual(pauses, [3])

    def test_reveil_sablier_mesure_15_12_aboutit(self):
        # Mesuré le 15/12 : 1re requête expirée (15 s), puis 307 pendant ~25 s, puis la vraie réponse. Le run 49495611310
        # abandonnait après 4 essais (~19 s) : il faut tenir au moins 60 s de réveil.
        reveil = [urllib.error.URLError("timed out")] + [erreur(307) for _ in range(8)]
        pauses = []
        hub = FauxHub(*reveil, Reponse(json.dumps({"access_token": "mcps_x"})), ok_app())
        self.assertEqual(js.jeton("https://hub.test", "id", "sec", ouvrir=hub, attendre=pauses.append), "jwt-app")
        self.assertGreaterEqual(sum(pauses), 60)

    def test_budget_d_attente_borne(self):
        # Le budget couvre un réveil (>= 90 s cumulées) sans jamais pendre la CI (< 4 min) ni une pause > 10 s.
        pauses = [js.pause(e) for e in range(1, js.ESSAIS)]
        self.assertGreaterEqual(sum(pauses), 90)
        self.assertLess(sum(pauses), 240)
        self.assertLessEqual(max(pauses), 10)

    def test_refus_4xx_definitif_sans_reessai(self):
        hub = FauxHub(erreur(401, '{"error":"invalid_client"}'))
        with self.assertRaises(js.Refus):
            js.jeton("https://hub.test", "id", "mauvais", ouvrir=hub, attendre=lambda s: None)
        self.assertEqual(len(hub.recus), 1)

    def test_hub_muet_non_abouti_apres_les_essais(self):
        hub = FauxHub(*[Reponse("<html>attente</html>") for _ in range(js.ESSAIS)])
        with self.assertRaises(js.NonAbouti):
            js.jeton("https://hub.test", "id", "sec", ouvrir=hub, attendre=lambda s: None)
        self.assertEqual(len(hub.recus), js.ESSAIS)

    def test_cli_sans_identifiants_sort_2(self):
        with mock.patch.dict(os.environ):  # la CI pose les vrais identifiants au niveau du job : on les retrouve après
            for k in ("NOTIFUSE_E2E_CLIENT_ID", "NOTIFUSE_E2E_CLIENT_SECRET"):
                os.environ.pop(k, None)
            self.assertEqual(js.main(["--hub", "https://hub.test"]), 2)


if __name__ == "__main__":
    unittest.main()
