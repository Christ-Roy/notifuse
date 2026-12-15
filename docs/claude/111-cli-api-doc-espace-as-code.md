# 111 · CLI, API et doc alignées ; espace as code (15/12/2026)

Ordre de Robert relayé par Academy (15/12) : « si l'API est mise à jour, le CLI et la doc doivent l'être aussi, avec le même
système de blocage que les tests d'API ». Brief commun : `~/Bureau/veridian-platform/BRIEF-CLI-API-DOC.md`.

## Le garde (dans le dépôt)

`scripts/veridian/cli_coverage_check.py` (appelé par `cli-coverage-check.sh`, pre-push et CI). Sources de vérité lues, jamais
recopiées : le routeur Go (méthodes comprises), les outils MCP (`internal/veridian/mcp/*.go`), le registre de la CLI embarquée
(`internal/http/agentcli/notifuse_common.py`, copie de `~/.claude/skills/notifuse-cli/bin`, `sync-agent-cli.sh`).

Rouge (1) quand : une route n'a ni commande ni exemption motivée ; une commande vise une route disparue (avant le 15/12 : simple
avertissement, `admin:ghost-lists` a traîné un mois) ; une route sous plusieurs méthodes n'est pas déclarée méthode par méthode
dans `ROUTE_METHODS` (toute méthode neuve, même sur une route à méthode unique) ; une commande client (`WORKSPACE_COMMANDS`) cite
une route d'administration (fuite) ; un outil MCP ou une commande n'a pas de description ; `docs/API.md` diffère de ce que l'on
régénère. Non abouti (2) : extraction sous plancher (150 routes, 60 outils) ou dump de la CLI illisible.

- Régénérer la doc : `scripts/veridian/cli-coverage-check.sh --ecrire`, puis commiter `docs/API.md` avec le changement.
- Sabotages : `scripts/veridian/test_cli_coverage_check.py` (route neuve, méthode neuve ×2, fuite, doc en retard, route
  disparue, outil muet, extraction suspecte, client qui refuse l'admin avant réseau, `appliquer` qui refuse un fichier faux).
  Pre-push par lourd si le push touche le garde, la CLI embarquée, les outils MCP ou la doc ; CI à chaque run.
- Les tests de la base PostgreSQL ne tournent pas au pre-push (pas de base sur lourd) : la CI les rend obligatoires.

## Deux CLI, le chemin client

`notifuse-admin` (bastion, compte de service du Hub) et `notifuse` (client, clé API) partagent `notifuse_common.py` ; le client
refuse toute commande admin avant le réseau. Le CLI client unique visé est `veridian notifuse <outil>` (porte MCP du Hub) :
`docs/API.md` mesure ce qui n'y est pas encore (routes client sans outil MCP), c'est la file des outils à ajouter.

## Espace as code

`notifuse-admin appliquer <fichier.yaml|json> [--a-blanc]` : listes, modèles (mode code : `mjml` ou `texte`), profils d'envoi
(`secret_fichier` 0600, jamais le secret dans le fichier). Rejouable : chaque étape rend `fait`, `deja`, `a_faire` ou `echec`.
Un fichier faux est refusé avant tout appel (validation dans `main()`, avant même le jeton du Hub). L'espace existe déjà : il
naît au Hub. Exemple : `docs/exemples/espace-mail.exemple.yaml`. Le fichier d'un vrai client vit dans son dossier.
