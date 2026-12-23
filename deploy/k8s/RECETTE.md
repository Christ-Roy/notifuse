# Recette de la bascule de Mail (Notifuse) vers k3s

Une bascule n'est prouvée que par ce parcours, joué sur ce que k3s sert, de bout en bout, et lu. Nomad reste la prod jusque-là.
Procédure commune : `~/veridian-cluster/docs/PROCEDURE.md`. Points ouverts du courrier : `COURRIER.md` ; base : `BASES.md`.

## Ce qui passe cette nuit, ce qui reste
Décision de l'infra, 23/12 : le **web, l'API et les ouvriers** passent sur k3s. Les **entrées de courrier** (MX 25 vers 2525,
soumission 587, 465 et 5465, IMAP 993 vers 1993) restent sur Nomad, servies par le même binaire.

## Avant la bascule (à vérifier, sinon refus)
1. **Connexions PostgreSQL (règle 14, fiche 81).** pg-saas a `max_connections=200`. Nomad pose `DB_MAX_CONNECTIONS=45` par exemplaire
   (2 exemplaires), k3s aussi (`replicas: 2`). Si les deux tournent ensemble, Mail seul tient 180 connexions et les autres apps
   tombent. Pendant la cohabitation, il faut donc **Nomad en `count = 1`** (les entrées de courrier n'ont pas besoin de deux exemplaires
   cette nuit) **ou** `DB_MAX_CONNECTIONS` abaissé des deux côtés, pour que le total reste ≤ 90.
   Mesure : `SELECT count(*) FROM pg_stat_activity WHERE usename='notifuse'` avant et après la montée.
2. **Un seul leader, quel que soit le cluster (fiche 101).** Le leader est désigné par un verrou consultatif
   `pg_try_advisory_lock(270270)` sur la base système, partagée des deux côtés : au plus un exemplaire, Nomad ou k3s, envoie, relève
   l'IMAP, livre les webhooks et renouvelle le certificat du relais. Rien à changer. Les journaux le disent :
   « leader : cet exemplaire mène » ne doit apparaître que sur UN exemplaire à la fois.
3. **Une migration de schéma ne tourne jamais des deux côtés.** L'app migre au démarrage (système, puis chaque base d'espace).
   L'image k3s doit être **le même tag** que celle servie par Nomad (`curl https://notifuse.app.veridian.site/api/version`) :
   même schéma, aucune migration jouée deux fois. Ne pas déployer sur Nomad pendant la bascule (consigne de l'infra).
4. **Hôtes de confiance pour l'IP réelle** : les entrées restées sur Nomad parlent à l'exemplaire Nomad, rien ne change pour elles.
   Si une entrée vise un jour k3s, son adresse s'ajoute à `VERIDIAN_*_TRUSTED_PROXIES` (fiche 101, `COURRIER.md`).
5. **Secrets** scellés selon `SECRETS.md`. L'hôte `notifuse-pg.bases.svc` est pointé par l'infra vers pg-saas, en TLS vérifié
   (`DB_SSLMODE=verify-full`, AC interne de pg-saas).

## Le parcours qui prouve la bascule
Sur l'adresse servie par k3s, avant d'y router (`curl --resolve notifuse.app.veridian.site:18443:<ip tailnet du nœud>`), puis après
le routage, en public :
1. **Santé et version** : `GET /healthz` en 200, `GET /health` en 200, `GET /api/version` rend le même `git_sha` que l'image déployée.
2. **Connexion par le Hub, dans un vrai navigateur** : « Se connecter » sur `notifuse.app.veridian.site`, retour du Hub (OIDC),
   arrivée sur `/console`, puis le sélecteur d'espaces liste les espaces de la personne (les espaces supprimés n'y figurent pas, fiche 114).
   Épreuve scriptée, côté staging : `python3 scripts/e2e/hub_session.py --hub https://hub.staging.veridian.site
   --mail https://notifuse.staging.veridian.site` doit rendre « PROUVÉ ». `E2E_SABOTER=1` la fait sortir en 2 (vue rouge).
3. **Le Hub parle à Mail (HMAC v2)** : `notifuse-admin --env prod users:by-email --param email=<compte de test>` en 200 ;
   `hub reconcile --appartenance --app notifuse` sort sans écart nouveau.
4. **Un vrai envoi, reçu dans une boîte** : un transactionnel de test libellé « TEST bascule k3s », entre deux boîtes de Robert
   (permis sans demander), depuis l'espace `robertbrunon`, lu dans la boîte d'arrivée. Ni envoi cold, ni adresse d'un client.
5. **Les ouvriers tournent et un seul mène** : les journaux k3s montrent « leader : cet exemplaire mène » sur un seul pod, ou bien
   le leader est resté sur Nomad. La file `email_queue` se vide (`notifuse-admin --env prod queue:explain <espace>`). Le planificateur
   répond `200` à ses propres appels signés (fiche 113) : aucun `tache_non_signee` dans les journaux.
6. **Liens de suivi** : un lien `/r/` scellé d'un message récent répond 303 vers sa destination ; `/visit?url=https://example.org`
   répond 403 (fiche 113).
7. **Activité vers le Hub** : le port 9464 (`/metrics` de l'activité, fiche 98) répond dans le cluster, jamais par une route publique.
8. **Retour arrière éprouvé une fois** : `scripts/router.sh nomad notifuse.app.veridian.site`, la console répond à nouveau depuis
   Nomad (`/api/version`), puis de nouveau `k3s`.

Ménage : les épreuves retirent leurs espaces et comptes jetables (`notifuse-admin --env staging admin:tenants` : aucun `tst…` restant).

## Ce qui reste sur Nomad après cette nuit
Les entrées de courrier (`COURRIER.md`). Tant qu'elles y sont, le job Nomad tourne avec le même binaire, et les points 1 à 3
ci-dessus restent vrais à chaque déploiement : même tag des deux côtés, total des connexions ≤ 90, et un seul déploiement à la fois.
