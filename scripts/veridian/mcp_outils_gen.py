#!/usr/bin/env python3
"""Générateur des outils MCP « client » de Mail (16/12/2026, fiche 111) : un outil par route ouverte au client
(`notifuse`) qui n'en a pas encore, pour que `veridian notifuse <outil>` couvre tout ce que le client peut faire.

Les arguments ne sont jamais recopiés à la main : ils sont lus dans le code du handler de la route (type de requête
décodé du corps, ou paramètres lus dans la query, `FromURLParams` compris). Le résultat est du Go à relire et à
commiter (internal/veridian/mcp/tools_client.go) ; le garde du dépôt vérifie ensuite que la liste restante ne fait
que baisser (scripts/veridian/veridian-notifuse-restant.txt).

    python3 scripts/veridian/mcp_outils_gen.py <route> [<route>...]   -> Go sur la sortie standard
    python3 scripts/veridian/mcp_outils_gen.py --analyse <route>        -> ce que le générateur a lu
"""
import json
import os
import re
import sys

RACINE = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", ".."))
GO_DIRS = ("internal",)

_corpus = None


def corpus():
    global _corpus
    if _corpus is None:
        _corpus = {}
        for base in GO_DIRS:
            for d, _, fs in os.walk(os.path.join(RACINE, base)):
                for f in fs:
                    if f.endswith(".go") and not f.endswith("_test.go") and "/mocks" not in d:
                        p = os.path.join(d, f)
                        _corpus[p] = open(p, encoding="utf-8", errors="replace").read()
    return _corpus


def func_body(name, recv_hint=None):
    """Corps d'une fonction ou méthode `name` (le premier trouvé, préférence au fichier recv_hint)."""
    pat = re.compile(r"^func (?:\([^)]*\) )?" + re.escape(name) + r"\(", re.M)
    items = sorted(corpus().items(), key=lambda kv: 0 if recv_hint and kv[0] == recv_hint else 1)
    for p, src in items:
        m = pat.search(src)
        if m:
            fin = re.search(r"^}\n", src[m.start():], re.M)
            return p, src[m.start(): m.start() + (fin.end() if fin else 4000)]
    return None, ""


def struct_fields(type_name, inline=None):
    """Champs JSON d'un struct : [(nom_json, type_go)]. inline : corps d'un struct anonyme."""
    corps = inline
    if corps is None:
        pat = re.compile(r"^type " + re.escape(type_name) + r" struct \{\n(.*?)^\}", re.M | re.S)
        for src in corpus().values():
            m = pat.search(src)
            if m:
                corps = m.group(1)
                break
    if corps is None:
        return None
    champs = []
    for ligne in corps.splitlines():
        ligne = ligne.strip()
        if not ligne or ligne.startswith("//"):
            continue
        m = re.match(r'(\w+)\s+([^`]+?)\s*`[^`]*json:"([^",]*)', ligne)
        if m and m.group(3) not in ("", "-"):
            champs.append((m.group(3), m.group(2).strip()))
        elif re.match(r"^\*?(domain\.)?[A-Z]\w*$", ligne):  # struct embarqué
            sous = struct_fields(ligne.lstrip("*").split(".")[-1])
            champs += sous or []
    return champs


def go_type_json(t):
    t = t.lstrip("*")
    if t.startswith("[]"):
        return "strs" if t[2:].lstrip("*") in ("string",) else "objs"
    if t in ("string", "time.Time") or t.endswith("Type") or t.endswith("Status") or t.endswith("ID"):
        return "str"
    if re.match(r"u?int\d*$|float\d*$", t):
        return "num"
    if t == "bool":
        return "boolean"
    return "obj"


# Jamais exposés à l'IA : l'espace est forcé par le serveur MCP, l'identité vient du jeton du Hub. Un outil qui laisserait
# poser actor_hub_user_id ou hub_user_id permettrait de signer un geste au nom d'un autre (audit faussé).
IDENTITE = re.compile(r"^(workspace_id|tenant_id|hub_user_id|user_id|actor\w*|owner\w*|operator\w*|created_by|api_key)$")

TYPES_ACCESSEUR = {"str": "str", "int": "num", "float": "num", "bool": "boolean", "strs": "strs", "ints": "objs",
                   "list": "strs", "time": "str", "uint": "num"}


def params_lus(corps, fichier, profondeur=0):
    """Paramètres lus un à un dans un corps de handler : accesseurs typés (q.Str("x"), p.int("x")…), clés de dictionnaire,
    .Get("x") de query ; suit sur un niveau les aides du même paquet (h.byID(w, r), readBody(r) qui rend un struct)."""
    out = []
    for acc, nom in re.findall(r'\b\w+\.(Str|Int|Float|Bool|Strs|Ints|List|Time|Uint|str|int|float|bool|strs|ints|list|time|uint)\("(\w+)"', corps):
        out.append((nom, TYPES_ACCESSEUR[acc.lower()]))
    out += [(n, "str") for n in re.findall(r'\b(?:p|params|args|in)\["(\w+)"\]', corps)]
    out += [(n, "str") for n in re.findall(r'\.Get\("(\w+)"\)', corps)]
    if profondeur == 0:
        paquet = os.path.dirname(fichier) if fichier else None
        for aide in dict.fromkeys(re.findall(r'(?:h\.)?(\w+)\(w, r\)|\b(readBody|readReq\w*|bodyOf)\(r\)|\b(\w+)\(r\.URL\.Query\(\)\)', corps)):
            nom = aide[0] or aide[1] or aide[2]
            if not nom or nom in ("ServeHTTP",):
                continue
            for p, src in corpus().items():
                if paquet and os.path.dirname(p) != paquet:
                    continue
                m = re.search(r"^func (?:\([^)]*\) )?" + re.escape(nom) + r"\(([^)]*)\)\s*\(?([^{]*)\{", src, re.M)
                if not m:
                    continue
                fin = re.search(r"^}\n", src[m.start():], re.M)
                sous = src[m.start(): m.start() + (fin.end() if fin else 3000)]
                out += params_lus(sous, p, 1)
                for t in re.findall(r"\*?(\w+)\b", m.group(2)):
                    ch = struct_fields(t)
                    if ch:
                        out += [(n, go_type_json(ty)) for n, ty in ch]
                break
    vus, res = set(), []
    for n, t in out:
        if n not in vus and not IDENTITE.match(n):
            vus.add(n)
            res.append((n, t))
    return res


def finir(route, methode, handler, p, f, corps):
    """Méthode, champs et source d'une route dont le handler est connu."""
    if not corps:
        return {"route": route, "erreur": f"corps de {handler} introuvable"}
    if not methode:
        if re.search(r"r\.Method != http\.MethodGet|MethodGet\b.*!=|!= \"GET\"", corps):
            methode = "GET"
        elif re.search(r"r\.Method != http\.MethodPost|!= \"POST\"", corps):
            methode = "POST"
        else:
            methode = "POST" if "Decode(" in corps else "GET"
    champs, source = [], ""
    mreq = re.search(r"var (\w+) (?:domain\.)?(\w+)\n", corps) or re.search(r"(\w+) := &?(?:domain\.)?(\w+)\{\}", corps)
    anon = re.search(r"var (\w+) struct \{\n(.*?)\n\s*\}", corps, re.S)
    if anon and not re.search(r"(?:Decode|decode\w*|readJSON\w*|bind\w*)\([^)]*&" + anon.group(1) + r"\b", corps):
        anon = None
    cles_map = re.findall(r'\b(?:p|params|args|in)\["(\w+)"\]', corps)
    if methode == "GET":
        q = re.findall(r'\.Get\("(\w+)"\)', corps)
        q += re.findall(r'\b(?:queryInt|queryBool|queryStr|intParam|strParam|boolParam|param)\(\s*\w+\s*,\s*"(\w+)"', corps)
        q += re.findall(r'FormValue\("(\w+)"\)', corps)
        q += cles_map
        if mreq and "FromURLParams" in corps:
            _, fb = func_body("FromURLParams")
            for nom in (mreq.group(2),):
                pat = re.compile(r"func \(\w+ \*" + re.escape(nom) + r"\) FromURLParams\(.*?^}", re.M | re.S)
                for src2 in corpus().values():
                    m2 = pat.search(src2)
                    if m2:
                        q += re.findall(r'\.Get\("(\w+)"\)', m2.group(0))
                        q += re.findall(r'(?:getStr|getInt|getBool|parse\w*)\([^,]*, "(\w+)"', m2.group(0))
                        break
            source = f"{mreq.group(2)}.FromURLParams"
        else:
            source = "query"
        vus = []
        for n in q:
            if n not in vus and not IDENTITE.match(n):
                vus.append(n)
        champs = [(n, "num" if n in ("limit", "offset", "page", "per_page") else "str") for n in vus]
        for n, t in params_lus(corps, f):
            if n not in [c[0] for c in champs]:
                champs.append((n, t))
    else:
        if anon:
            ch = struct_fields(None, anon.group(2)) or []
            source = "struct anonyme"
        elif mreq and struct_fields(mreq.group(2)):
            ch = struct_fields(mreq.group(2)) or []
            source = mreq.group(2)
        else:
            ch = []
            source = "?"
        champs = [(n, go_type_json(t)) for n, t in ch if not IDENTITE.match(n)]
        if not champs:
            champs = params_lus(corps, f)
            source = "paramètres lus un à un" if champs else "?"
    return {"route": route, "methode": methode, "handler": handler, "fichier": os.path.relpath(f or p, RACINE),
            "champs": champs, "source": source}


def analyse(route):
    """{route, methode, handler, fichier, champs:[(nom, type_json)], source} ou une erreur."""
    reg = re.compile(r'\.Handle(?:Func)?\(\s*"(?:(GET|POST|PUT|DELETE|PATCH) )?' + re.escape(route) + r'"\s*,(.*)$', re.M)
    helper = re.compile(r'\b(both|post|get)\(\s*"' + re.escape(route) + r'"\s*,\s*(.*)$', re.M)
    # Routes nées d'une boucle (« "/api/veridian/"+string(kind)+".move" ») : le handler est celui du motif concaténé.
    mc = re.match(r"/api/veridian/(\w+)\.(\w+)$", route)
    if mc:
        concat = re.compile(r'"(?:POST |GET )?/api/veridian/"\+string\(\w+\)\+"\.' + re.escape(mc.group(2)) + r'".*?\bh\.(\w+)\(', re.S)
        for p, src in corpus().items():
            if re.search(r'"' + re.escape(mc.group(1)) + r'"', src) is None and "range folders.Kinds" not in src:
                continue
            m = concat.search(src)
            if m:
                f, corps = func_body(m.group(1), p)
                return {"route": route, "methode": "POST", "handler": m.group(1), "fichier": os.path.relpath(f or p, RACINE),
                        "champs": params_lus(corps, f) or [(n, go_type_json(t)) for n, t in (struct_fields(None, (re.search(r"var \w+ struct \{\n(.*?)\n\s*\}", corps, re.S) or [None, ""])[1]) or [])
                                                            if not IDENTITE.match(n)],
                        "source": "route en boucle"}
    for p, src in corpus().items():
        m = reg.search(src)
        if m and not re.search(r"h\.\w+", m.group(2)):
            # mux.Handle("…", handler) : la variable renvoie à h.X dans le même fichier.
            v = re.match(r"\s*(\w+)\s*\)?\s*$", m.group(2))
            dv = v and re.search(r"\b" + re.escape(v.group(1)) + r"\s*:?=\s*.*?\bh\.(\w+)", src)
            if dv:
                m = re.match(r"(.*)", m.group(0))
                methode0 = reg.search(src).group(1)
                f, corps = func_body(dv.group(1), p)
                return finir(route, methode0, dv.group(1), p, f, corps)
        if not m:
            mh = helper.search(src)
            if not mh:
                continue
            # both("/api/x", h.f) : GET et POST, la lecture se fait en GET ; post(...) : POST seulement.
            methode, expr = ("GET" if mh.group(1) in ("both", "get") else "POST"), mh.group(2)
        else:
            methode, expr = m.group(1), m.group(2)
        noms = re.findall(r"h\.(\w+)\)*\s*\)*\s*$|h\.(\w+)", expr)
        handler = None
        for a, b in noms:
            handler = a or b or handler
        if not handler:
            v = re.search(r"(\w+)\)*\s*$", expr.strip().rstrip(")").strip())
            handler = None
        if not handler:
            return {"route": route, "erreur": f"handler non résolu ({expr.strip()[:80]})", "fichier": os.path.relpath(p, RACINE)}
        f, corps = func_body(handler, p)
        return finir(route, methode, handler, p, f, corps)
    return {"route": route, "erreur": "enregistrement introuvable dans le routeur"}


RESSOURCES = [
    ("/api/veridian/mail.", "MessageHistory"), ("/api/veridian/emailProfiles.", "Workspace"),
    ("/api/veridian/sendingDomains.", "Workspace"), ("/api/veridian/folders.", "Workspace"),
    ("/api/veridian/policy.", "Workspace"), ("/api/veridian/stock.", "Workspace"), ("/api/veridian/queue.", "Automations"),
    ("/api/veridian/reconcile.", "Contacts"), ("/api/veridian/reservoir.", "Contacts"), ("/api/veridian/contacts.", "Contacts"),
    ("/api/veridian/lists.", "Lists"), ("/api/veridian/segments.", "Contacts"), ("/api/veridian/templates.", "Templates"),
    ("/api/veridian/liens.", "MessageHistory"),
    ("/api/webhookSubscriptions.", "Workspace"), ("/api/broadcasts.", "Broadcasts"), ("/api/blog", "Blog"),
    ("/api/templateBlocks.", "Templates"), ("/api/workspaces.", "Workspace"), ("/api/transactional.", "Transactional"),
    ("/api/customEvents.", "Contacts"), ("/api/automations.", "Automations"), ("/api/contactLists.", "Lists"),
    ("/api/lists.", "Lists"), ("/api/tasks.", "Workspace"), ("/api/contacts.", "Contacts"),
]
LECTURE = re.compile(r"\.(list|get|getPublished|getByIDs|getContactsByList|deliveries|eventTypes|usage|state|events|raw|attachment|rapport|config|report|lists|members|listAPIKeys|refreshGlobalFeed|testRecipientFeed)$")
DESTRUCTIF = re.compile(r"(delete|send|reply|schedule|sendToIndividual|selectWinner|cancel|reset|regenerateSecret|import|subscribe|enroll|resetContact|publish|unpublish|clear|test|testTemplate)$", re.I)


def nom_outil(route):
    if route in NOMS_OUTILS:
        return NOMS_OUTILS[route]
    r = route.split("/api/", 1)[1].replace("veridian/", "")
    r = re.sub(r"([a-z])([A-Z])", r"\1_\2", r).lower()
    return re.sub(r"[^a-z0-9]+", "_", r).strip("_")


def ressource(route):
    for pre, res in RESSOURCES:
        if route.startswith(pre):
            return res
    return "Workspace"


def regle_ecriture():
    """Les verbes qui écrivent, lus dans leur unique source (TestCatalog_AnnotationsVraies) : readOnlyHint dit vrai."""
    src = open(os.path.join(RACINE, "internal/veridian/mcp/tools_code_test.go"), encoding="utf-8").read()
    m = re.search(r"writes := regexp\.MustCompile\(`([^`]+)`\)", src)
    if not m:
        raise SystemExit("règle d'écriture introuvable dans tools_code_test.go : NON ABOUTI")
    return re.compile(m.group(1).replace("(?i)", ""), re.I)


def go_tool(a, description):
    route = a["route"]
    verbe = route.rsplit(".", 1)[-1] if "." in route else route.rsplit("/", 1)[-1]
    ecriture = bool(regle_ecriture().search(route))
    destructif = ecriture and bool(DESTRUCTIF.search(verbe))
    props = ", ".join(f'"{n}": {t}("{n}")' if t != "objs" else f'"{n}": objs("{n}", 1000)' for n, t in a["champs"])
    flags = (", Write: true" if ecriture else "") + (", Destructive: true" if destructif else "")
    meth = {"GET": "http.MethodGet", "POST": "http.MethodPost", "PUT": "http.MethodPut", "DELETE": "http.MethodDelete"}[a["methode"]]
    return (f'\t{{Name: "{nom_outil(route)}", Description: {json.dumps(description, ensure_ascii=False)}, '
            f'Resource: domain.PermissionResource{ressource(route)}{flags},\n'
            f'\t\tMethod: {meth}, Path: "{route}", Props: map[string]any{{{props}}}}},')


def aides_client():
    """route -> aide de la commande CLIENT qui la couvre (registre de la CLI embarquée) : la description de l'outil."""
    import subprocess
    cli = os.path.join(RACINE, "internal", "http", "agentcli")
    r = subprocess.run([sys.executable, os.path.join(cli, "notifuse_common.py"), "__registre"], capture_output=True, text=True, cwd=cli)
    out = {}
    for c in json.loads(r.stdout):
        if c["mode"] == "client":
            for rt in c["routes"]:
                out.setdefault(rt, c["aide"])
    return out


VERBES = {"list": "Liste", "get": "Lit", "create": "Crée", "update": "Met à jour", "delete": "Supprime",
          "publish": "Publie", "unpublish": "Dépublie", "getPublished": "Lit la version publiée de", "toggle": "Active ou désactive",
          "regenerateSecret": "Régénère le secret de signature de", "test": "Envoie un événement de test à", "deliveries": "Livraisons de",
          "eventTypes": "Types d'événements disponibles pour", "import": "Importe", "upsert": "Crée ou met à jour", "getByIDs": "Lit par ids",
          "getContactsByList": "Contacts d'une liste dans", "resetContact": "Remet à zéro le parcours d'un contact dans",
          "members": "Membres de", "listAPIKeys": "Clés API de", "createIntegration": "Crée une intégration dans",
          "updateIntegration": "Met à jour une intégration de", "testTemplate": "Envoie un essai du modèle de",
          "subscribe": "Inscrit des contacts à"}
NOMS = {"blogCategories": "les catégories du blog", "blogPosts": "les articles du blog", "blogThemes": "les thèmes du blog",
        "templateBlocks": "les blocs de modèle réutilisables", "webhookSubscriptions": "abonnements webhook",
        "customEvents": "événements personnalisés de contact", "contactLists": "abonnements contact-liste", "tasks": "les tâches de fond",
        "workspaces": "l'espace", "transactional": "notifications transactionnelles", "automations": "séquences",
        "lists": "listes", "contacts": "contacts", "broadcasts": "campagnes"}
NOMS_OUTILS = {"/api/contacts.import": "contacts_import_brut"}  # contacts_import = l'import dédoublonné (contacts.intake)


ENVOI = re.compile(r"(?<!webhookSubscriptions)\.(send|reply|sendToIndividual|schedule|testTemplate)$")

# Relues à la main (16/12/2026) quand l'aide de la CLI est en anglais, générique, tronquée ou répétée d'un outil à l'autre.
DESCRIPTIONS = {
    "/api/automations.resetContact": "Remet à zéro le parcours d'un contact dans une séquence (il peut la refaire depuis le début).",
    "/api/broadcasts.cancel": "Annule une campagne planifiée ou en cours.",
    "/api/broadcasts.pause": "Met une campagne en cours en pause.",
    "/api/broadcasts.resume": "Reprend une campagne en pause.",
    "/api/broadcasts.selectWinner": "Choisit la variante gagnante d'un test A/B et l'envoie au reste de l'audience.",
    "/api/broadcasts.refreshGlobalFeed": "Rafraîchit le flux de données global d'une campagne (contenu dynamique).",
    "/api/broadcasts.testRecipientFeed": "Essaie le flux de données d'une campagne pour un destinataire, sans envoyer.",
    "/api/broadcasts.sendToIndividual": "Envoie une campagne à une seule adresse (essai avant l'envoi).",
    "/api/contacts.import": "Importe des contacts tels quels (sans dédoublonnage ; préférer contacts_import).",
    "/api/customEvents.upsert": "Crée ou met à jour un événement personnalisé d'un contact.",
    "/api/transactional.testTemplate": "Envoie un essai d'une notification transactionnelle à une adresse.",
    "/api/veridian/emailProfiles.setUsage": "Usage exclusif d'un profil : commercial (rotation), transactional (réservé) ou unassigned (hors service).",
    "/api/veridian/emailProfiles.usage": "Usage de chaque profil d'envoi de l'espace (commercial, transactionnel, hors service).",
    "/api/veridian/emailProfiles.verify": "Vérifie un profil d'envoi : connexion SMTP et IMAP, authentification, domaine.",
    "/api/veridian/policy.priority.list": "Priorités d'envoi des campagnes et séquences (2 à 9, défaut 5 ; 1 est réservé au transactionnel).",
    "/api/veridian/policy.priority.set": "Fixe la priorité d'envoi d'une campagne ou d'une séquence (2 à 9).",
    "/api/veridian/policy.priority.clear": "Rend sa priorité par défaut (5) à une campagne ou une séquence.",
    "/api/veridian/stock.config": "Définition du stock : listes d'inscrits et de réserve, filtres, couverture visée.",
    "/api/veridian/stock.config.set": "Enregistre la définition du stock (les valeurs non données sont conservées).",
    "/api/veridian/queue.cancel": "Annule des entrées de la file d'envoi (motif obligatoire, journalisé ; le contact reste dans sa séquence).",
    "/api/veridian/reconcile.run": "Recoupe statuts, compteurs, classes et stock avec la réalité ; chaque écart est expliqué avec sa réparation.",
    "/api/veridian/policy.get": "Règles d'envoi par classe de fournisseur destinataire : plafond, cadence, chauffe, seuil de ralentissement.",
    "/api/webhookSubscriptions.create": "Crée un abonnement webhook (URL, événements suivis).",
    "/api/webhookSubscriptions.delete": "Supprime un abonnement webhook.",
    "/api/webhookSubscriptions.toggle": "Active ou désactive un abonnement webhook.",
    "/api/webhookSubscriptions.regenerateSecret": "Régénère le secret de signature d'un abonnement webhook.",
    "/api/webhookSubscriptions.test": "Envoie un événement de test à l'URL d'un abonnement webhook (aucun mail).",
    "/api/webhookSubscriptions.list": "Liste les abonnements webhook de l'espace.",
    "/api/webhookSubscriptions.update": "Met à jour un abonnement webhook.",
    "/api/webhookSubscriptions.eventTypes": "Types d'événements qu'un webhook peut suivre.",
    "/api/workspaces.get": "Lit l'espace : réglages et intégrations d'envoi.",
    "/api/workspaces.listAPIKeys": "Clés API de l'espace (jamais leur valeur).",
    "/api/workspaces.members": "Membres humains de l'espace : adresse, rôle, droits.",
    "/api/workspaces.createIntegration": "Crée une intégration d'envoi SMTP dans l'espace (propriétaire ou admin).",
}


def sans_cli(aide):
    """L'aide de la CLI parle de ses options (--yes, --data…) : sans objet pour un outil, et trompeur (« sans --yes :
    simulation » alors que l'outil appelle la route pour de vrai). On retire parenthèses et propositions qui en parlent."""
    aide = re.sub(r"\s*\([^()]*--[^()]*\)", "", aide)
    morceaux = re.split(r"\s*[;,]\s*(?=[^;,]*--)", aide)
    aide = re.split(r"[;,.]?\s*[^;,.]*--", morceaux[0])[0] if "--" in morceaux[0] else morceaux[0]
    return aide.strip(" ;,.:")


def description_de(route, aide):
    if DESCRIPTIONS.get(route):
        d = DESCRIPTIONS[route]
        return ("ENVOIE un vrai mail. " + d) if ENVOI.search(route) else d
    if aide and "générique" not in aide and not aide.startswith("usage "):
        d = sans_cli(aide)
    else:
        d = ""
    if not d:
        res, verbe = route.split("/api/", 1)[1].replace("veridian/", "").split(".", 1)
        d = f"{VERBES.get(verbe, verbe)} {NOMS.get(res, res)}".strip()
    d = d[0].upper() + d[1:]
    if ENVOI.search(route):
        d = "ENVOIE un vrai mail. " + d
    return d if d.endswith((".", ")")) else d + "."


# Les règles qui gardent des routes HORS du MCP, lues dans leurs uniques sources (des tests Go), jamais recopiées :
#  - VER-253 (TestCatalog_CeQuiResteDehors) : envoi de mail, campagne programmée, clés, membres, réglages, webhooks… ;
#  - plafonds (TestCatalog_AucunOutilNeToucheAuxPlafonds) : une IA ne relève jamais un plafond ni ne touche aux profils.
REGLES_DEHORS = (("tools_code_test.go", "out", "VER-253"), ("tools_reservoir_test.go", "forbidden", "plafonds"))


def regles_dehors():
    out = []
    for fichier, var, nom in REGLES_DEHORS:
        src = open(os.path.join(RACINE, "internal/veridian/mcp", fichier), encoding="utf-8").read()
        m = re.search(var + r" := regexp\.MustCompile\(`([^`]+)`\)", src)
        if not m:
            raise SystemExit(f"règle {nom} introuvable dans {fichier} : NON ABOUTI")
        out.append((nom, re.compile(m.group(1).replace("(?i)", ""), re.I)))
    return out


def dehors(routes):
    """{route: nom de la règle qui la garde hors du MCP}."""
    regles = regles_dehors()
    res = {}
    for x in routes:
        for nom, r in regles:
            if r.search(x):
                res[x] = nom
                break
    return res


def generer_go(routes):
    aides = aides_client()
    exclues = set(dehors(routes))
    routes = [r for r in routes if r not in exclues]
    lignes = ["// Code généré par scripts/veridian/mcp_outils_gen.py (16/12/2026, fiche 111) depuis les handlers des routes, puis relu.",
              "// Un outil par route ouverte au client (`notifuse`) : `veridian notifuse <outil>` couvre ce que le client peut faire.",
              "// L'espace est forcé par le serveur MCP, l'identité vient du jeton : aucun champ d'identité n'est exposé.",
              "", "package mcp", "", "import (", '\t"net/http"', "", '\t"github.com/Notifuse/notifuse/internal/domain"', ")", "",
              "var clientTools = []tool{"]
    for r in routes:
        a = analyse(r)
        if "erreur" in a:
            raise SystemExit(f"{r} : {a['erreur']}")
        lignes.append(go_tool(a, description_de(r, aides.get(r, "").strip())))
    lignes += ["}", "", "func init() { catalog = append(catalog, clientTools...) }", ""]
    return "\n".join(lignes)


def main(argv):
    if len(argv) > 2 and argv[1] == "--go":
        print(generer_go(argv[2:]), end="")
        return 0
    if len(argv) > 2 and argv[1] == "--analyse":
        for r in argv[2:]:
            print(json.dumps(analyse(r), ensure_ascii=False))
        return 0
    for r in argv[1:]:
        print(json.dumps(analyse(r), ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
