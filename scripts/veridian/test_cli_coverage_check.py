#!/usr/bin/env python3
"""Le garde CLI/API/doc vu ROUGE sur chaque violation, puis vert sur le dépôt réel (brief du 15/12/2026, fiche 111).

Chaque test copie le dépôt utile (sources Go, CLI embarquée, garde, docs/API.md) dans un dossier jetable, sabote UNE chose
et exige le code 1 avec le motif attendu. Un garde jamais vu échouer ne compte pas.

    python3 -m unittest scripts/veridian/test_cli_coverage_check.py      (pre-push et CI)
"""
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

RACINE = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", ".."))
GARDE = "scripts/veridian/cli_coverage_check.py"
CLI = "internal/http/agentcli/notifuse_common.py"


def copie():
    d = tempfile.mkdtemp(prefix="cli-garde-")
    for sub in ("internal", "cmd", "pkg"):
        for dossier, _, fichiers in os.walk(os.path.join(RACINE, sub)):
            if "node_modules" in dossier or "/vendor" in dossier:
                continue
            for f in fichiers:
                if f.endswith(".go") and not f.endswith("_test.go"):
                    s = os.path.join(dossier, f)
                    t = os.path.join(d, os.path.relpath(s, RACINE))
                    os.makedirs(os.path.dirname(t), exist_ok=True)
                    shutil.copy(s, t)
    for x in ("internal/http/agentcli", "scripts/veridian"):
        shutil.copytree(os.path.join(RACINE, x), os.path.join(d, x), dirs_exist_ok=True)
    os.makedirs(os.path.join(d, "docs"), exist_ok=True)
    shutil.copy(os.path.join(RACINE, "docs/API.md"), os.path.join(d, "docs/API.md"))
    return d


def jouer(d):
    p = subprocess.run([sys.executable, os.path.join(d, GARDE), d], capture_output=True, text=True, timeout=600)
    return p.returncode, p.stdout + p.stderr


def remplacer(d, fichier, avant, apres):
    f = os.path.join(d, fichier)
    with open(f, encoding="utf-8") as h:
        s = h.read()
    assert avant in s, (fichier, avant)
    with open(f, "w", encoding="utf-8") as h:
        h.write(s.replace(avant, apres, 1))


def ajouter_go(d, nom, corps):
    with open(os.path.join(d, "internal/http", nom), "w", encoding="utf-8") as h:
        h.write("package http\n\nimport \"net/http\"\n\nfunc saboter(mux *http.ServeMux, h http.Handler) {\n" + corps + "\n}\n")


class GardeCliApiDoc(unittest.TestCase):
    def setUp(self):
        self.d = copie()

    def tearDown(self):
        shutil.rmtree(self.d, ignore_errors=True)

    def test_vert_sur_le_depot(self):
        rc, out = jouer(self.d)
        self.assertEqual(rc, 0, out)

    def test_route_neuve_sans_commande(self):
        ajouter_go(self.d, "veridian_sabotage.go", '\tmux.Handle("POST /api/veridian/sabotage.neuve", h)')
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("/api/veridian/sabotage.neuve", out)

    def test_methode_neuve_sur_route_multi_methodes(self):
        ajouter_go(self.d, "veridian_sabotage.go", '\tmux.Handle("DELETE /api/automations.enroll", h)')
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("méthode(s) neuve(s) DELETE sur /api/automations.enroll", out)

    def test_methode_neuve_sur_route_a_methode_unique(self):
        ajouter_go(self.d, "veridian_sabotage.go", '\tmux.Handle("PUT /api/veridian/queue.cancel", h)')
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("/api/veridian/queue.cancel", out)
        self.assertIn("méthode(s) neuve(s)", out)

    def test_fuite_admin_vers_client(self):
        remplacer(self.d, CLI, '"automations:list": ["/api/automations.list"]',
                  '"automations:list": ["/api/automations.list", "/api/tenants/provision"]')
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("FUITE", out)
        self.assertIn("automations:list -> /api/tenants/provision", out)

    def test_doc_en_retard(self):
        remplacer(self.d, CLI, 'help="enrôle des contacts dans une automation live"', 'help="enrôle (aide changée)"')
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("docs/API.md en retard", out)

    def test_route_disparue(self):
        remplacer(self.d, "internal/http/veridian_queue_entries_handler.go",
                  'mux.Handle("POST /api/veridian/queue.cancel", requireAuth(http.HandlerFunc(h.handleCancel)))', "")
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("route disparue", out)
        self.assertIn("/api/veridian/queue.cancel", out)

    def test_outil_mcp_muet(self):
        remplacer(self.d, "internal/veridian/mcp/tools.go", 'Description: "Liste les listes de diffusion."', 'Description: ""')
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("outil(s) MCP sans description : lists_list", out)

    def test_route_client_sans_outil_mcp(self):
        # L'outil de lists.subscribe retiré : `veridian notifuse` ne l'ouvre plus, le cliquet doit rougir.
        f = os.path.join(self.d, "internal/veridian/mcp/tools_client.go")
        with open(f, encoding="utf-8") as h:
            lignes = h.read().split("\n")
        i = next(k for k, l in enumerate(lignes) if 'Name: "lists_subscribe"' in l)
        del lignes[i:i + 2]
        with open(f, "w", encoding="utf-8") as h:
            h.write("\n".join(lignes))
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("route(s) client SANS outil MCP", out)
        self.assertIn("/api/lists.subscribe", out)

    def test_liste_restante_qui_ne_retrecit_pas(self):
        with open(os.path.join(self.d, "scripts/veridian/veridian-notifuse-restant.txt"), "a", encoding="utf-8") as h:
            h.write("/api/contacts.list\n")
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("ne fait que rétrécir", out)

    def test_outil_mcp_vers_route_disparue(self):
        remplacer(self.d, "internal/veridian/mcp/tools_client.go", 'Path: "/api/lists.subscribe"', 'Path: "/api/lists.disparue"')
        rc, out = jouer(self.d)
        self.assertEqual(rc, 1, out)
        self.assertIn("outil(s) MCP vers une route absente du routeur : lists_subscribe", out)

    def test_extraction_suspecte_non_abouti(self):
        shutil.rmtree(os.path.join(self.d, "internal/http"), ignore_errors=True)
        os.makedirs(os.path.join(self.d, "internal/http/agentcli"))
        shutil.copytree(os.path.join(RACINE, "internal/http/agentcli"), os.path.join(self.d, "internal/http/agentcli"), dirs_exist_ok=True)
        rc, out = jouer(self.d)
        self.assertEqual(rc, 2, out)
        self.assertIn("NON ABOUTI", out)

    def test_appliquer_refuse_un_fichier_faux_avant_reseau(self):
        f = os.path.join(self.d, "espace.json")
        with open(f, "w", encoding="utf-8") as h:
            h.write('{"espace": "ws", "listes": [{"id": "l"}], "inconnue": 1}')
        env = {**os.environ, "PATH": "/usr/bin:/bin", "HOME": self.d, "VERIDIAN_JETON": ""}
        p = subprocess.run([sys.executable, os.path.join(self.d, CLI), "appliquer", f], capture_output=True, text=True,
                           env=env, timeout=60)
        self.assertEqual(p.returncode, 1, p.stderr)
        self.assertIn("clés inconnues : inconnue", p.stderr)
        self.assertIn("« nom » obligatoire", p.stderr)
        self.assertIn("rien n'a été appliqué", p.stderr)

    def test_client_refuse_admin_avant_reseau(self):
        env = {**os.environ, "NOTIFUSE_STRICT": "1", "HOME": self.d, "VERIDIAN_JETON": ""}
        p = subprocess.run([sys.executable, os.path.join(self.d, "internal/http/agentcli/notifuse"), "provision", "--email", "x@exemple.test", "x"],
                           capture_output=True, text=True, env=env, timeout=60)
        self.assertNotEqual(p.returncode, 0)
        self.assertIn("refusée par `notifuse`", p.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=1)
