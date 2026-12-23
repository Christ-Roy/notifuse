# Bases de données de Notifuse : privilèges, connexions, bascule

Relevé statique du code Go (hors tests, scripts et fixtures) et des fichiers `.sql`, le 23/12/2026, sur la branche `veridian`.
Ce n'est pas une épreuve sur pg-saas : ce qui n'est pas prouvé est écrit comme tel.

## 1. Le rôle `notifuse` : CREATEDB suffit-il ?

**Oui pour le code, par lecture.** Le rôle n'a besoin ni de superutilisateur, ni de CREATEROLE, ni d'extension. Il faut :

- `LOGIN` et `CREATEDB`, pour créer `notifuse_system` et les bases `notifuse_ws_*` ;
- la propriété des bases qu'il crée (automatique : celui qui exécute `CREATE DATABASE` en devient le propriétaire), ce qui
  couvre le `REVOKE`, le `GRANT CONNECT` et le `DROP DATABASE ... WITH (FORCE)` ;
- `CONNECT` sur la base `postgres` (l'application s'y connecte pour créer une base, voir `internal/database/utils.go:200`, `EnsureSystemDatabaseExists`).
  Vérifier que le rôle `PUBLIC` n'en est pas privé sur pg-saas.

**Non prouvé (à éprouver sur pg-saas avant bascule) :**

- `DROP DATABASE ... WITH (FORCE)` ferme les sessions des AUTRES rôles. Si `pgsaas_mon` (surveillance) a une session ouverte sur une
  base `notifuse_ws_*`, PostgreSQL exige que le rôle `notifuse` ait `pg_signal_backend` (ou soit superutilisateur). Aujourd'hui
  `pg_terminate_backend` y est « best-effort » (erreur ignorée), puis le FORCE échoue. À tester avec une session `pgsaas_mon` ouverte.

## 2. Toutes les instructions de privilège exécutées par l'application

| Fichier:ligne | Instruction | Qui la fait |
|---|---|---|
| `internal/database/utils.go:158` | `CREATE DATABASE <ws>` | création d'un espace (CREATEDB) |
| `internal/database/utils.go:222` | `CREATE DATABASE notifuse_system` | démarrage, si absente (CREATEDB) |
| `internal/database/veridian_hooks.go:30` | `REVOKE ALL ON DATABASE <ws> FROM PUBLIC` | base neuve fermée à PUBLIC (fiche 81). Propriétaire : autorisé |
| `internal/database/veridian_hooks.go:33` | `GRANT CONNECT ON DATABASE <ws> TO <owner>` | le propriétaire garde l'accès |
| `internal/database/veridian_hooks.go:41` | `GRANT CONNECT ON DATABASE <ws> TO pgsaas_mon` | seulement si le rôle `pgsaas_mon` existe (lu en `:37`) |
| `internal/repository/veridian_workspace_drop.go:258` | `REVOKE CONNECT ON DATABASE <ws> FROM PUBLIC` | suppression, best-effort |
| `internal/repository/veridian_workspace_drop.go:268` | `pg_terminate_backend` sur `pg_stat_activity` de la base | suppression, best-effort |
| `internal/repository/veridian_workspace_drop.go:279` | `DROP DATABASE IF EXISTS <ws> WITH (FORCE)` | suppression. Le `DROP` sans FORCE n'existe plus |

Ce qui n'existe PAS dans le code (hors tests), vérifié par recherche sur `*.go` et `*.sql` :

- aucun `REVOKE` ni `GRANT` sur des tables, des schémas ou des rôles ; aucun `REVOKE ... ON ALL TABLES` (celui du 21/12 est
  retiré, le commentaire de `internal/repository/workspace_postgres.go:348` le rappelle) ;
- aucun `ALTER ROLE`, `ALTER USER`, `ALTER DATABASE`, `ALTER SCHEMA`, `ALTER DEFAULT PRIVILEGES` ;
- aucun `CREATE ROLE`, `CREATE USER`, `CREATE EXTENSION`, `OWNER TO`, `SET ROLE`.

Les migrations (`internal/migrations/`, `internal/migrations/veridian/`) n'écrivent que dans les tables de l'application, dont le
rôle est propriétaire. Le relevé ne les a pas lues ligne à ligne (`ALTER TABLE` et index ne demandent aucun privilège de plus).

## 3. Chaînes de connexion : aucune écrite en dur hors configuration

- Les constructeurs de DSN lisent host, port, user, password et sslmode de la configuration : `internal/database/utils.go:29`, `:41`,
  `:55` ; `pkg/database/connection_manager.go:284` ; `internal/migrations/manager.go:38` ; `config/config.go:267` et `:276` (DSN mot-clé).
- Aucune occurrence de `172.26.`, `15432`, `pg-saas` ou `postgres://` dans le code de production, hors commentaires et exemples
  (`internal/veridian/imapgate/listener.go:70`, `scripts/backfill/`).

**Défauts en dur à corriger (signalés, non modifiés) :**

- `config/config.go:414` à `:420` : `DB_HOST` = `localhost`, `DB_PORT` = `5432`, `DB_USER` = `postgres`, **`DB_PASSWORD` = `postgres`**
  (`config/config.go:417`). Si la variable manque, l'application tente `postgres` / `postgres`. Un échec fermé vaudrait mieux.
- `config/config.go:420` : `DB_SSLMODE` = `require`, donc sans vérification du certificat. La prod pose `verify-full`, le staging `disable`.
- `internal/app/app.go:287` et `:289` : le mot de passe est « masqué » en gardant son **premier et son dernier caractère**, et ce
  masque est journalisé à chaque démarrage. Fuite partielle d'un secret dans les journaux. À corriger : ne rien journaliser du mot de passe.
- `pkg/netguard/netguard.go:166` à `:168` : trois adresses Tailscale de relais codées en dur (`100.88.202.29`, `100.92.215.42`,
  `100.85.160.17`, port 993), autorisées pour les intégrations de messagerie. Ce ne sont pas des bases, mais c'est de la topologie dans le code.

## 4. Divergence à trancher : nombre de connexions

- `CLAUDE.md` du dépôt, règle 14 : `DB_MAX_CONNECTIONS=80` pour `max_connections=200` de pg-saas.
- HCL de prod (VER-270) : `DB_MAX_CONNECTIONS=45` par exemplaire, deux exemplaires, soit 90 au total. `valeurs-prod.yaml` reprend 45.

Les deux ne peuvent pas être vrais. La règle 14 est probablement périmée. À confirmer par l'infra avant bascule.

## 5. Bascule : la cible `notifuse-pg.bases.svc` n'est pas prouvée

- Aujourd'hui (Nomad) : `DB_HOST=172.26.64.1`, `DB_PORT=15432`, `DB_SSLMODE=verify-full`, `PGSSLROOTCERT=/secrets/pg-saas-ac.crt`.
  Le certificat serveur de pg-saas porte l'IP `172.26.64.1` comme SAN, sous l'AC interne de Patroni (fiche 58 de nomad-veridian,
  ligne 53).
- Cible (`valeurs-prod.yaml`) : `notifuse-pg.bases.svc:5432`, `verify-full`, `PGSSLROOTCERT=/ac/ca.crt`.

**Deux points bloquants, non prouvés :**

1. `verify-full` vérifie le nom d'hôte. Le nom `notifuse-pg.bases.svc` doit figurer dans le SAN du certificat que sert la grappe.
   Le certificat actuel ne porte que l'IP.
2. `PGSSLROOTCERT` doit être l'AC de la grappe qui sert réellement la base. Le Secret `pg-saas-ca`, tel que décrit dans
   `SECRETS.md`, contient l'AC de Patroni. Après bascule vers CloudNativePG, la validation échouerait.

Tant que ces deux points ne sont pas prouvés par une connexion `verify-full` réussie vers `notifuse-pg.bases.svc` depuis le namespace
`notifuse`, la bascule de la base n'est pas possible.

## 6. Staging

- `DB_HOST=127.0.0.1` chez Nomad : une base `postgres:17` du même groupe. Ici, le composant `db` (Service `notifuse-staging-db`).
- Volume local au nœud `ovh-dev`. La taille de 10 Gio du chart est une supposition : la mesure n'a pas pu être faite
  (l'alias `ovh-dev` ne se résout pas depuis le bastion).
- `max_connections=300` passé en `args`, comme dans le HCL.
