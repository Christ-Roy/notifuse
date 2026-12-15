#!/usr/bin/env python3
"""Contrôle de couverture CLI (Constitution CI, fiche 76) : chaque route /api/* du routeur
Go a une commande dans la CLI embarquée ; la CLI embarquée est intègre (MANIFEST) et
identique à la source de vérité quand elle est présente ; la CLI embarquée s'exécute
avec les SEULS fichiers qu'on distribue.

Appelé par scripts/veridian/cli-coverage-check.sh. Trois états, jamais deux :
  0 = VERT  · 1 = ROUGE (violation) · 2 = NON ABOUTI (mesure impossible, prévient sans bloquer)

Extraction du routeur (sans dépendance Go) :
  - littéral          mux.Handle("[METHOD ]/api/...")          -> route
  - helper            both("/api/...") / post("/api/...") ...   -> routes du fichier qui
                      enregistre via une variable de chemin (mux.Handle("GET "+path, ...))
  - concaténation     "/api/veridian/"+string(kind)+".move" + boucle `range Coll`
                      -> valeurs de Coll (littéraux ou constantes résolues dans le dépôt)
  - tout autre argument dynamique non résolu -> NON ABOUTI (pas de route passée sous silence)
"""
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile

GO_FLOOR = 150  # plancher : en dessous, l'extraction est suspecte (grep cassé), cf. coverage_test.sh

RE_LIT = re.compile(r'\.Handle(?:Func)?\(\s*"(?:(?:GET|POST|PUT|DELETE|PATCH|HEAD) )?(/api/[^"]*)"\s*,')
RE_ARG = re.compile(r'\.Handle(?:Func)?\(\s*([^,\n]+),')
RE_LIT_ARG = re.compile(r'"(?:(?:GET|POST|PUT|DELETE|PATCH|HEAD) )?(/api/[^"]*)"')
RE_HELPER = re.compile(r'(?<![\w.])(\w+)\(\s*"(/api/[^"]*)"')
RE_CONCAT = re.compile(r'"(?:(?:GET|POST|PUT|DELETE|PATCH|HEAD) )?(/api/[^"]*)"\s*\+\s*string\((\w+)\)\s*\+\s*"([^"]*)"')
RE_LOOP = re.compile(r'for\s+_\s*,\s*(\w+)\s*:=\s*range\s+([\w.]+)')


def go_sources(root):
    """Fichiers Go non-test sous internal/, cmd/, pkg/ (jamais vendor ni node_modules)."""
    for sub in ("internal", "cmd", "pkg"):
        base = os.path.join(root, sub)
        for dirpath, dirnames, filenames in os.walk(base):
            dirnames[:] = [d for d in dirnames if d not in ("vendor", "node_modules", "testdata")]
            for fn in filenames:
                if fn.endswith(".go") and not fn.endswith("_test.go"):
                    yield os.path.join(dirpath, fn)


def resolve_collection(name, corpus):
    """Valeurs d'un `var NAME = []T{A, B, "c"}` : identifiants résolus en constantes du dépôt."""
    m = re.search(r'var\s+' + re.escape(name) + r'\s*=\s*\[\]\w+\s*\{([^}]*)\}', corpus)
    if not m:
        return None
    values = []
    for tok in [t.strip() for t in m.group(1).split(",") if t.strip()]:
        if tok.startswith('"'):
            values.append(tok.strip('"'))
            continue
        c = re.search(r'\b' + re.escape(tok) + r'\s+\w+\s*=\s*"([^"]*)"', corpus) or \
            re.search(r'\b' + re.escape(tok) + r'\s*=\s*"([^"]*)"', corpus)
        if not c:
            return None
        values.append(c.group(1))
    return values


RE_LIT_METHOD = re.compile(r'\.Handle(?:Func)?\(\s*"(?:(GET|POST|PUT|DELETE|PATCH|HEAD) )?(/api/[^"]*)"\s*,')


def extract_routes(root, details=None):
    """Retourne (routes:set, non_resolues:list[(fichier, expression)]).
    details (dict facultatif) : rempli {route: {"methods": set, "files": set}} ; méthode « * » quand le routeur
    n'en impose pas (le handler accepte ce qu'il veut, ou la route vient d'un helper)."""
    def noter(route, method, path):
        if details is not None:
            d = details.setdefault(route, {"methods": set(), "files": set()})
            d["methods"].add(method or "*")
            d["files"].add(os.path.relpath(path, root))
    files = list(go_sources(root))
    texts = {}
    for path in files:
        with open(path, encoding="utf-8", errors="replace") as f:
            texts[path] = f.read()
    corpus = "\n".join(texts.values())
    routes, unresolved = set(), []
    for path, text in texts.items():
        text = "\n".join(l for l in text.split("\n") if not l.lstrip().startswith("//"))
        if not re.search(r'\.Handle(?:Func)?\(', text):
            continue
        routes.update(RE_LIT.findall(text))
        for meth, route in RE_LIT_METHOD.findall(text):
            noter(route, meth, path)
        needs_helper = False
        for m in RE_ARG.finditer(text):
            arg = m.group(1).strip()
            if RE_LIT_ARG.fullmatch(arg):
                continue  # déjà pris par RE_LIT
            if re.fullmatch(r'"(?:(?:GET|POST|PUT|DELETE|PATCH|HEAD) )?/[^"]*"', arg):
                continue  # littéral hors /api (pages, webhooks, santé)
            if '/api/' in arg and "string(" in arg:
                c = RE_CONCAT.search(arg)
                if not c:
                    unresolved.append((os.path.relpath(path, root), arg))
                    continue
                prefix, var, suffix = c.group(1), c.group(2), c.group(3)
                coll = None
                loop_vars = {lm.group(1): lm.group(2) for lm in RE_LOOP.finditer(text)}
                origin = var
                for _ in range(5):  # suit les alias `kind := k` jusqu'à la variable de boucle
                    if origin in loop_vars:
                        break
                    a = re.search(r'\b' + re.escape(origin) + r'\s*:=\s*(\w+)\b', text)
                    if not a:
                        break
                    origin = a.group(1)
                if origin in loop_vars:
                    coll = loop_vars[origin].split(".")[-1]
                values = resolve_collection(coll, corpus) if coll else None
                if not values:
                    unresolved.append((os.path.relpath(path, root), arg))
                    continue
                routes.update(prefix + v + suffix for v in values)
                for v in values:
                    noter(prefix + v + suffix, None, path)
                continue
            if re.search(r'\+\s*\w+|^\w+$', arg):
                needs_helper = True  # chemin porté par une variable : routes = appels du fichier
                continue
            unresolved.append((os.path.relpath(path, root), arg))
        if needs_helper:
            for _, p in RE_HELPER.findall(text):
                routes.add(p)
                noter(p, None, path)
    return routes, unresolved


# Un outil = littéral `{Name: "x", ...}` ouvert en tête de ligne (tableaux []tool). `platform.Capability{\n Name: "mcp"`
# (wire.go) n'en est pas un : son accolade est sur la ligne d'avant.
RE_TOOL = re.compile(r'^[ \t]*\{Name:\s*"([a-z0-9_]+)"(.*?)(?=^[ \t]*\{Name:|^\}|\Z)', re.S | re.M)


def mcp_tools(root):
    """Outils MCP de Mail (internal/veridian/mcp/*.go hors tests) : nom, description (premier littéral), écriture, route.
    Une description vide ou absente est une violation : l'outil serait muet dans `veridian notifuse` et pour l'IA."""
    base = os.path.join(root, "internal", "veridian", "mcp")
    outils = []
    if not os.path.isdir(base):
        return outils
    for fn in sorted(os.listdir(base)):
        if not fn.endswith(".go") or fn.endswith("_test.go"):
            continue
        with open(os.path.join(base, fn), encoding="utf-8", errors="replace") as f:
            src = f.read()
        for m in RE_TOOL.finditer(src):
            corps = m.group(2)
            d = re.search(r'Description:\s*"((?:[^"\\]|\\.)*)"', corps)
            meth = re.search(r'Method:\s*http\.Method(\w+)', corps)
            path = re.search(r'Path:\s*"([^"]+)"', corps)
            outils.append({"nom": m.group(1), "description": (d.group(1) if d else "").replace('\\"', '"'),
                           "ecriture": bool(re.search(r'\bWrite:\s*true', corps)),
                           "route": f"{meth.group(1).upper() if meth else '?'} {path.group(1)}" if path else "",
                           "fichier": f"internal/veridian/mcp/{fn}"})
    return outils


MCP_FLOOR = 60  # 77 outils le 15/12/2026 : en dessous, l'extraction est suspecte


def cli_dump(cli_dir, name):
    """Sortie JSON d'une commande interne de la CLI embarquée (`__registre`, `__route-methods`…), ou (None, erreur)."""
    try:
        r = subprocess.run([sys.executable, os.path.join(cli_dir, "notifuse_common.py"), name],
                           capture_output=True, text=True, timeout=120, cwd=cli_dir)
    except (OSError, subprocess.SubprocessError) as e:
        return None, f"{name} : exécution impossible ({type(e).__name__})"
    if r.returncode != 0:
        return None, f"{name} en échec (rc={r.returncode}) : {(r.stderr.strip().splitlines() or ['?'])[-1]}"
    try:
        return json.loads(r.stdout), None
    except ValueError:
        return None, f"{name} : sortie non JSON"


def couvre(route, marqueurs):
    """Marqueur finissant par / ou . = préfixe ; sinon nom de route exact (même règle que la CLI, fiche 79)."""
    return any(route.startswith(m) if m.endswith(("/", ".")) else route == m for m in marqueurs)


DOC_REL = os.path.join("docs", "API.md")
RESTANT_REL = "veridian-notifuse-restant.txt"  # à côté de ce script


def routes_client_sans_outil(registre, outils, markers=(), admin_mode=None):
    """Routes ouvertes au client par `notifuse` qu'aucun outil MCP n'atteint (donc absentes de `veridian notifuse`).
    Sont exclues les routes qu'une commande client n'emploie qu'en mode admin (ADMIN_MODE_ONLY_ROUTES) et les routes
    d'administration : elles ne sont pas ouvertes au client."""
    admin_mode = admin_mode or {}
    par_outil = {o["route"].split(" ", 1)[1] for o in outils if o["route"]}
    client = set()
    for c in registre:
        if c["mode"] != "client":
            continue
        for r in c["routes"]:
            if r in admin_mode.get(c["nom"], []) or couvre(r, markers):
                continue
            client.add(r)
    return {r for r in client if r not in par_outil}


def lire_restant(path):
    try:
        with open(path, encoding="utf-8") as f:
            return {l.split("#", 1)[0].strip() for l in f if l.split("#", 1)[0].strip()}
    except OSError:
        return None


def generer_doc(details, registre, outils, exemptions, restant=None, hors_client=None):
    """docs/API.md : deux CLI, commandes, routes, outils MCP. Généré, jamais écrit à la main."""
    par_route = {}
    for c in registre:
        for r in c["routes"]:
            par_route.setdefault(r, []).append(("notifuse " if c["mode"] == "client" else "notifuse-admin ") + c["nom"])
    par_outil = {}
    for o in outils:
        if o["route"]:
            par_outil.setdefault(o["route"].split(" ", 1)[1], []).append(o["nom"])
    nb_client = sum(c["mode"] == "client" for c in registre)
    L = ["# Mail (Notifuse) : référence d'API et des deux CLI", "",
         "> Généré par `scripts/veridian/cli-coverage-check.sh --ecrire` depuis le code : routeur Go, outils MCP",
         "> (`internal/veridian/mcp`), registre de la CLI embarquée (`internal/http/agentcli`). Ne pas éditer à la main :",
         "> le push et la CI sont refusés si ce fichier diffère de ce que l'on régénère.", "",
         "## Deux CLI, un seul code (`notifuse_common.py`)", "",
         "| | `notifuse-admin` (Veridian) | `notifuse` (client) |", "|---|---|---|",
         "| Qui | l'opérateur, sur le bastion | un client, son script, son IA |",
         "| Authentification | compte de service du Hub (prod), secret de la Variable Nomad (staging), JWT propriétaire | sa connexion Veridian (`veridian login`) ou la clé API de son espace |",
         "| Portée | toute la plateforme | son espace |",
         "| Refus | — | toute commande d'administration, AVANT tout appel réseau |", "",
         "**Chemin client recommandé : `veridian notifuse <outil>`** (CLI unique du Hub, porte MCP, `veridian login`) : "
         "il ouvre au client les outils MCP listés plus bas. `notifuse` (téléchargé depuis `/agent/notifuse`) reste pour les "
         "scripts à clé API.", "",
         "Organisation as code : `notifuse-admin appliquer <fichier.yaml|json> [--a-blanc]` (fiche 111).", "",
         f"Chiffres : {len(details)} routes `/api/*`, {len(registre)} commandes ({nb_client} client, "
         f"{len(registre) - nb_client} admin), {len(exemptions)} exemptions motivées, {len(outils)} outils MCP.", ""]
    for titre, mode in (("Commandes `notifuse-admin` (admin seulement)", "admin"), ("Commandes `notifuse` (client, aussi dans notifuse-admin)", "client")):
        L += [f"## {titre}", "", "| Commande | Ce qu'elle fait | Routes |", "|---|---|---|"]
        for c in (c for c in registre if c["mode"] == mode):
            r = "<br>".join(f"`{x}`" for x in c["routes"]) or "—"
            L.append(f"| `{c['nom']}` | {c['aide'].replace('|', '/')} | {r} |")
        L.append("")
    L += ["## Routes HTTP", "", "| Méthodes | Route | Fichier | Couverte par | Outil MCP |", "|---|---|---|---|---|"]
    for route in sorted(details):
        d = details[route]
        couv = ", ".join(f"`{x}`" for x in sorted(par_route.get(route, []))) or f"exemption : {exemptions.get(route, '?')}"
        meths = " ".join(sorted(d["methods"]))
        L.append(f"| {meths} | `{route}` | `{', '.join(sorted(d['files']))}` | {couv} | "
                 f"{', '.join(f'`{o}`' for o in sorted(par_outil.get(route, []))) or '—'} |")
    manque = sorted(restant or [])
    client_routes = sorted({r for c in registre if c["mode"] == "client" for r in c["routes"]} - set(hors_client or ()))
    L += ["", "## Ce que `veridian notifuse` n'ouvre pas encore", "",
          f"{len(client_routes)} routes sont ouvertes au client par `notifuse` (clé API) ; {len(client_routes) - len(manque)} "
          f"le sont aussi par un outil MCP, donc par `veridian notifuse`. Restent sans outil ({len(manque)}, liste de référence "
          f"`scripts/veridian/{RESTANT_REL}`, qui ne peut que rétrécir) :", "",
          ", ".join(f"`{r}`" for r in manque) or "aucune : `veridian notifuse` couvre tout ce que le client peut faire.", ""]
    L += ["## Outils MCP (`veridian notifuse <outil>`)", "",
          "Servis par `/api/mcp` derrière la porte du Hub, filtrés selon les droits de la personne dans l'espace.", "",
          "| Outil | Écrit | Route | Description |", "|---|---|---|---|"]
    for o in sorted(outils, key=lambda o: o["nom"]):
        L.append(f"| `{o['nom']}` | {'oui' if o['ecriture'] else 'non'} | `{o['route']}` | {o['description'].replace('|', '/')} |")
    return "\n".join(L) + "\n"


def cli_routes(cli_dir, override=None):
    """Routes déclarées par la CLI embarquée (`__routes`), ou override JSON (selftest)."""
    if override:
        with open(override, encoding="utf-8") as f:
            return set(json.load(f)), None
    try:
        r = subprocess.run([sys.executable, os.path.join(cli_dir, "notifuse_common.py"), "__routes"],
                           capture_output=True, text=True, timeout=120, cwd=cli_dir)
    except (OSError, subprocess.SubprocessError) as e:
        return None, f"exécution impossible ({type(e).__name__})"
    if r.returncode != 0:
        tail = (r.stderr.strip().splitlines() or ["?"])[-1]
        return None, f"__routes en échec (rc={r.returncode}) : {tail}"
    try:
        return set(json.loads(r.stdout)), None
    except ValueError:
        return None, "__routes : sortie non JSON"


def read_exemptions(path):
    """Routes volontairement sans commande : {route: raison}. Fichier absent = aucune."""
    out = {}
    if not path or not os.path.isfile(path):
        return out
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.rstrip("\n")
            if not line.strip() or line.lstrip().startswith("#"):
                continue
            route, _, raison = line.partition("\t")
            out[route.strip()] = raison.strip()
    return out


def read_manifest(agentcli):
    """Lit MANIFEST.sha256 : {nom: sha256}."""
    out = {}
    with open(os.path.join(agentcli, "MANIFEST.sha256"), encoding="utf-8") as f:
        for line in f:
            parts = line.split()
            if len(parts) == 2:
                out[parts[1]] = parts[0]
    return out


def sha256(path):
    with open(path, "rb") as f:
        return hashlib.sha256(f.read()).hexdigest()


def check_manifest_integrity(agentcli, manifest):
    """Chaque fichier listé existe et a le hash du MANIFEST. Retourne la liste des écarts."""
    ecarts = []
    for name, h in manifest.items():
        p = os.path.join(agentcli, name)
        if not os.path.isfile(p):
            ecarts.append(f"{name} : absent du dossier embarqué")
        elif sha256(p) != h:
            ecarts.append(f"{name} : hash différent du MANIFEST (édition à la main ?)")
    return ecarts


def check_source_divergence(agentcli, manifest, source_dir):
    """Compare la copie embarquée à la source de vérité (skill). None si la source est absente."""
    if not source_dir or not os.path.isdir(source_dir):
        return None
    ecarts = []
    for name in manifest:
        src = os.path.join(source_dir, name)
        if not os.path.isfile(src):
            ecarts.append(f"{name} : absent de la source {source_dir}")
        elif sha256(src) != manifest[name]:
            ecarts.append(f"{name} : la source de vérité a changé, resynchroniser (scripts/veridian/sync-agent-cli.sh)")
    return ecarts


def check_shipped_set(agentcli, manifest):
    """La CLI doit tourner avec EXACTEMENT les fichiers qu'on distribue (tar = MANIFEST)."""
    tmp = tempfile.mkdtemp(prefix="cli-shipped-")
    try:
        for name in manifest:
            shutil.copy(os.path.join(agentcli, name), os.path.join(tmp, name))
        r = subprocess.run([sys.executable, os.path.join(tmp, "notifuse_common.py"), "__routes"],
                           capture_output=True, text=True, timeout=120, cwd=tmp)
        if r.returncode != 0:
            tail = (r.stderr.strip().splitlines() or ["?"])[-1]
            return f"CLI distribuée non exécutable avec les seuls fichiers du MANIFEST : {tail}"
        return None
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def check_api_reference(root, agentcli, details, exemptions, ecrire):
    """Brief CLI/API/doc (Robert, 15/12/2026) : méthodes, fuite admin vers client, outils MCP muets, doc à jour.
    Retourne (rouge, ok, code) ; code 2 = mesure impossible (dump de la CLI illisible, extraction MCP suspecte)."""
    rouge, ok = [], []
    dumps = {}
    for name in ("__registre", "__route-methods", "__workspace-commands", "__command-routes",
                 "__admin-only-route-markers", "__admin-mode-only-routes"):
        val, err = cli_dump(agentcli, name)
        if val is None:
            print(f"NON ABOUTI : {err}")
            return rouge, ok, 2
        dumps[name] = val

    # 1. Méthodes : une route sous plusieurs méthodes doit être déclarée (ROUTE_METHODS de la CLI), méthode par méthode.
    declared = {k: set(v) for k, v in dumps["__route-methods"].items()}
    for route, d in sorted(details.items()):
        explicites = d["methods"] - {"*"}
        if len(explicites) > 1 or route in declared:
            connues = declared.get(route, set())
            neuves = sorted(explicites - connues)
            if neuves:
                rouge.append(f"méthode(s) neuve(s) {', '.join(neuves)} sur {route} : la CLI ne les connaît pas "
                             f"(ajouter la commande et déclarer la route dans ROUTE_METHODS de notifuse_common.py)")
    for route in sorted(declared):
        if route not in details:
            rouge.append(f"ROUTE_METHODS cite une route absente du routeur : {route}")
        elif declared[route] - details[route]["methods"]:
            rouge.append(f"ROUTE_METHODS cite des méthodes que le routeur n'ouvre plus sur {route} : "
                         + ", ".join(sorted(declared[route] - details[route]["methods"])))
    if not rouge:
        ok.append(f"méthodes : {sum(len(d['methods'] - {'*'}) > 1 for d in details.values())} route(s) multi-méthodes, "
                  "toutes déclarées par la CLI")

    # 2. Fuite : une commande client (`notifuse`) ne cite jamais une route d'administration.
    markers = dumps["__admin-only-route-markers"]
    admin_mode = dumps["__admin-mode-only-routes"]
    fuites = []
    for c in dumps["__workspace-commands"]:
        for route in dumps["__command-routes"].get(c, []):
            if route not in admin_mode.get(c, []) and couvre(route, markers):
                fuites.append(f"{c} -> {route}")
    if fuites:
        rouge.append("FUITE admin vers client (commande de `notifuse` qui cite une route d'administration) : "
                     + "; ".join(sorted(fuites)))
    else:
        ok.append(f"fuite : {len(dumps['__workspace-commands'])} commandes client, aucune ne cite une route d'administration")

    # 3. Outils MCP : chacun a une description (sinon muet pour `veridian notifuse` et pour l'IA).
    outils = mcp_tools(root)
    if len(outils) < MCP_FLOOR:
        print(f"NON ABOUTI : extraction des outils MCP suspecte ({len(outils)}, plancher {MCP_FLOOR})")
        return rouge, ok, 2
    muets = sorted(o["nom"] for o in outils if not o["description"].strip())
    if muets:
        rouge.append("outil(s) MCP sans description : " + ", ".join(muets))
    else:
        ok.append(f"outils MCP : {len(outils)}, tous décrits")
    # 3 bis. Un outil MCP vise une route qui existe (sinon il échoue chez le client).
    fantomes = sorted(o["nom"] for o in outils if o["route"] and o["route"].split(" ", 1)[1] not in details)
    if fantomes:
        rouge.append("outil(s) MCP vers une route absente du routeur : " + ", ".join(fantomes))

    # 3 ter. Cliquet `veridian notifuse` (Robert 15/12 : CLI client complet, centralisé au Hub). Ensemble de référence
    # versionné : une route client neuve sans outil MCP est rouge ; une route de la liste qui a trouvé son outil (ou qui a
    # disparu) doit en sortir. La liste ne peut que rétrécir (doctrine : un cliquet sur un ENSEMBLE, jamais sur un compte).
    restant_attendu = routes_client_sans_outil(dumps["__registre"], outils, markers, admin_mode)
    ref_path = os.path.join(os.path.dirname(os.path.abspath(__file__)), RESTANT_REL)
    ref = lire_restant(ref_path)
    if ref is None:
        rouge.append(f"{RESTANT_REL} absent : le créer avec les routes client sans outil MCP (une par ligne)")
    else:
        neuves = sorted(restant_attendu - ref)
        perimees = sorted(ref - restant_attendu)
        if neuves:
            rouge.append("route(s) client SANS outil MCP (absentes de `veridian notifuse`) : " + ", ".join(neuves)
                         + " — écrire l'outil (scripts/veridian/mcp_outils_gen.py --go <route>)")
        if perimees:
            rouge.append(f"{RESTANT_REL} cite des routes qui ont leur outil ou n'existent plus (la liste ne fait que rétrécir, "
                         "les retirer) : " + ", ".join(perimees))
        if not neuves and not perimees:
            ok.append(f"veridian notifuse : {len(restant_attendu)} route(s) client sans outil MCP, liste de référence à jour")
    sans_aide = sorted(c["nom"] for c in dumps["__registre"] if not c["aide"])
    if sans_aide:
        rouge.append("commande(s) sans aide : " + ", ".join(sans_aide))

    # 4. Doc générée : docs/API.md doit être exactement ce que l'on régénère (la doc suit l'API).
    hors_client = {r for c in dumps["__registre"] if c["mode"] == "client" for r in c["routes"]
                   if r in admin_mode.get(c["nom"], []) or couvre(r, markers)}
    attendu = generer_doc(details, dumps["__registre"], outils, exemptions, restant_attendu, hors_client)
    doc = os.path.join(root, DOC_REL)
    if ecrire:
        os.makedirs(os.path.dirname(doc), exist_ok=True)
        with open(doc, "w", encoding="utf-8") as f:
            f.write(attendu)
        ok.append(f"{DOC_REL} régénéré")
    else:
        try:
            with open(doc, encoding="utf-8") as f:
                actuel = f.read()
        except OSError:
            actuel = ""
        if actuel != attendu:
            rouge.append(f"{DOC_REL} en retard sur l'API ou la CLI : scripts/veridian/cli-coverage-check.sh --ecrire, puis commiter")
        else:
            ok.append(f"{DOC_REL} à jour ({len(details)} routes, {len(dumps['__registre'])} commandes, {len(outils)} outils MCP)")
    return rouge, ok, 0


def run(root, source_dir=None, override=None, exemptions_path=None, ecrire=False):
    agentcli = os.path.join(root, "internal", "http", "agentcli")
    if not os.path.isfile(os.path.join(agentcli, "MANIFEST.sha256")):
        print("NON ABOUTI : MANIFEST.sha256 introuvable (CLI embarquée absente)")
        return 2
    manifest = read_manifest(agentcli)
    rouge, abouti = [], []

    ecarts = check_manifest_integrity(agentcli, manifest)
    if ecarts:
        rouge.append("intégrité : " + "; ".join(ecarts))
    else:
        abouti.append(f"intégrité : {len(manifest)} fichiers conformes au MANIFEST")

    src = check_source_divergence(agentcli, manifest, source_dir)
    if src is None:
        abouti.append("source de vérité absente sur cette machine : divergence non mesurée (MANIFEST seul)")
    elif src:
        rouge.append("divergence source : " + "; ".join(src))
    else:
        abouti.append(f"source de vérité ({source_dir}) identique à la copie embarquée")

    shipped = check_shipped_set(agentcli, manifest)
    if shipped:
        rouge.append(shipped)
    else:
        abouti.append("CLI exécutable avec les seuls fichiers du MANIFEST")

    details = {}
    go_routes, unresolved = extract_routes(root, details)
    if unresolved:
        print("NON ABOUTI : routes à argument dynamique non résolu (ajouter la résolution ou une littérale) :")
        for f, e in unresolved:
            print(f"  - {f} : {e[:120]}")
        return 2
    if len(go_routes) < GO_FLOOR:
        print(f"NON ABOUTI : extraction Go suspecte ({len(go_routes)} routes, plancher {GO_FLOOR})")
        return 2

    cli, err = cli_routes(agentcli, override)
    if cli is None:
        # La CLI distribuée ne s'exécute pas : c'est un défaut de l'artefact livré, pas une mesure impossible.
        rouge.append(f"CLI embarquée non exécutable (__routes) : {err}")
        for line in abouti:
            print("OK  " + line)
        for line in rouge:
            print("ROUGE " + line)
        return 1

    exemptions = read_exemptions(exemptions_path)
    perimees = sorted(r for r in exemptions if r not in go_routes)
    if perimees:
        rouge.append("exemption(s) périmée(s) (route absente du routeur, retirer de la liste) : " + ", ".join(perimees))
    manquantes = sorted(go_routes - cli - set(exemptions))
    orphelines = sorted(cli - go_routes)
    exemptees = sorted(r for r in exemptions if r in go_routes and r not in cli)
    if manquantes:
        rouge.append(f"{len(manquantes)} route(s) /api/* du routeur SANS commande CLI : " + ", ".join(manquantes))
    else:
        abouti.append(f"couverture : {len(go_routes)} routes Go, toutes ont une commande CLI "
                      f"(ou une exemption motivée)")
    if exemptees:
        abouti.append(f"exemptées (sans commande, motivées dans scripts/veridian/cli-route-exemptions.txt) : "
                      + ", ".join(exemptees))
    if orphelines:
        # 15/12/2026 (brief CLI/API/doc) : plus un avertissement. Une commande qui vise une route disparue échoue chez
        # le client ; `admin:ghost-lists` a traîné ainsi un mois après le retrait de sa route (965588eec).
        rouge.append(f"{len(orphelines)} commande(s) CLI visent une route absente du routeur (route disparue) : "
                     + ", ".join(orphelines))

    if override is None:
        rouge_api, abouti_api, code = check_api_reference(root, agentcli, details, exemptions, ecrire)
        if code == 2:
            for line in abouti + abouti_api:
                print("OK  " + line)
            return 2
        rouge += rouge_api
        abouti += abouti_api

    for line in abouti:
        print("OK  " + line)
    if rouge:
        for line in rouge:
            print("ROUGE " + line)
        return 1
    print("VERT : CLI embarquée à jour, toute route /api/* du routeur a sa commande.")
    return 0


def selftest():
    """Éprouve l'extraction sur un routeur fabriqué : littéral, helper, concaténation, fictif."""
    tmp = tempfile.mkdtemp(prefix="cli-cover-selftest-")
    try:
        def w(rel, body):
            p = os.path.join(tmp, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "w", encoding="utf-8") as f:
                f.write(body)
        w("internal/http/a.go", 'package http\nfunc R(mux *M){ mux.Handle("GET /api/x.lit", h); mux.Handle("/t/", h) }\n')
        w("internal/veridian/pol/h.go", 'package pol\nfunc R(mux *M){\n both := func(p string, f F){ mux.Handle("GET "+p, f); mux.Handle("POST "+p, f) }\n both("/api/x.help", g)\n}\n')
        w("internal/veridian/folders/model.go", 'package folders\nconst (\n KindSegments Kind = "segments"\n KindLists Kind = "lists"\n)\nvar Kinds = []Kind{KindSegments, KindLists}\n')
        w("internal/veridian/folders/api/h.go", 'package api\nfunc R(mux *M){\n for _, k := range folders.Kinds {\n  kind := k\n  mux.Handle("POST /api/veridian/"+string(kind)+".move", a(kind))\n }\n}\n')
        routes, unresolved = extract_routes(tmp)
        expected = {"/api/x.lit", "/api/x.help", "/api/veridian/segments.move", "/api/veridian/lists.move"}
        if routes != expected or unresolved:
            print(f"selftest ROUGE extraction : obtenu={sorted(routes)} non_résolu={unresolved}")
            return 2
        # fictif : une route sans commande DOIT sortir dans le manque
        w("internal/http/fake.go", 'package http\nfunc R(mux *M){ mux.Handle("POST /api/zz.fictif", h) }\n')
        routes2, _ = extract_routes(tmp)
        cli = expected  # la CLI couvre tout sauf le fictif
        if sorted(routes2 - cli) != ["/api/zz.fictif"]:
            print("selftest ROUGE : la route fictive n'est pas détectée")
            return 2
        print("selftest OK : extraction littérale, helper, concaténation résolue, route fictive détectée")
        return 0
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def main(argv):
    if len(argv) < 2:
        print("usage: cli_coverage_check.py <racine-du-depot> [--source DIR] [--cli-routes-json FICHIER] [--ecrire] | --selftest")
        return 2
    if argv[1] == "--selftest":
        return selftest()
    root = os.path.abspath(argv[1])
    source_dir = None
    override = None
    if "--source" in argv:
        source_dir = argv[argv.index("--source") + 1]
    if "--cli-routes-json" in argv:
        override = argv[argv.index("--cli-routes-json") + 1]
    exemptions = os.path.join(os.path.dirname(os.path.abspath(__file__)), "cli-route-exemptions.txt")
    return run(root, source_dir, override, exemptions, ecrire="--ecrire" in argv)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
