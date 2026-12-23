# Lenteurs du provisionnement et de emailProfiles.overview (mesures de l'infra, 23/12)

Mesures relevées par l'agent infra le 23/12, en lecture seule (pg_stat_statements de pg-saas et
journaux du Hub). Rien n'a été modifié.

## Ce qui a été mesuré
1. `POST /api/tenants/provision` : de 2,7 à 9,9 s (p50 4,7 s). Le Hub coupe à 10 s (des 499 vus
   entre 9 944 et 9 966 ms), puis réessaie. La seconde tentative rend en 15 ms, parce que l'espace
   a quand même été créé. Un onboarding par le Hub dure donc de 12 à 19 s.
2. `emailProfiles.overview` : p50 583 ms, p95 2,5 s, max 10 s. Le SQL coûteux est `GetDueStock`
   (`internal/repository/veridian_email_profile_overview_postgres.go:117`) : parcours complet de
   `email_queue` (15 594 lignes) joint à `contacts` (32 558 lignes), environ 250 ms par appel
   (47 appels, max 480 ms). Il ne manque aucun index : le filtre porte sur toute la file.
3. La requête du worker `WITH due AS` est la plus coûteuse de pg-saas : 922 appels, 148 ms en
   moyenne, 138 s cumulées en 1 h sur greenbeamcraft.
4. `pg_advisory_xact_lock` (`veridian_plan_postgres.go:69`) : 89 appels, 368 ms en moyenne,
   max 9,9 s.

## Diagnostic (lecture du code, 23/12)
- **Le pool système ne compte que 5 connexions par exemplaire** : `max(5, DB_MAX_CONNECTIONS/10)`,
  plafonné à 20 (`pkg/database/connection_manager.go:100`). Avec 50, il en reste 5.
- **Chaque provisionnement garde une connexion système pendant toute sa durée** :
  `AcquireProvisionLock` réserve `systemDB.Conn`, ouvre une transaction et attend le verrou
  pendant 30 s au plus. La seconde tentative du Hub, lancée à 10 s, attend derrière la première
  et retient une deuxième connexion. Quelques provisionnements en même temps (la batterie du Hub)
  vident le pool système, et toute requête qui lit la base système attend. C'est l'explication
  la plus probable des p95 de 2,5 à 10 s, qui ne viennent pas du SQL seul.
- Le max de 9,9 s du verrou correspond à la seconde tentative du Hub, qui attend la première.

## Pistes, de la moins chère à la plus chère
1. **Hub** : porter le délai de `tenants/provision` à 30 s (p50 4,7 s, max 9,9 s). Cela supprime
   la double tentative et le verrou en attente. C'est l'affaire de la session du Hub.
2. **Mail** : un pool système de 10 au minimum (`systemPoolSize`), qui tient dans 50 × 3 sous
   le `CONNECTION LIMIT 150` du rôle. Il faut le prouver par un test de charge qui lance cinq
   provisionnements en parallèle et lit `/health`.
3. **Mail** : un cache de `GetDueStock` par espace, de 15 à 30 s. L'aperçu est lu par la console
   et peut avoir quelques secondes de retard.
4. **Mail** : un provisionnement asynchrone (accusé tout de suite, statut à interroger). Cela
   change le contrat avec le Hub : à ne faire que si les pistes 1 et 2 ne suffisent pas.

À ne lancer qu'après l'annonce de fin de la bascule des bases (gel des déploiements).
