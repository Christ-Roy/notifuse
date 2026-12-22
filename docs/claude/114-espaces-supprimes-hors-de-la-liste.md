# 114. Espaces supprimés hors de la liste de la console

**Constat (22/12/2026, Robert : « pourquoi les comptes hub ne disparaissent pas complètement de mon interface »).**
Le sélecteur d'espaces de la prod listait dix espaces supprimés : comptes de test (`testouvertur*`,
`veridiandemo`, `veridiandemo2`), anciens espaces de Robert (`rbrunon`, `brunon5robert`) et comptes retirés au
Hub (`antjacquet`, `guilhemjacquet1`, `v40nyrxcibxau8l5hz2w`).

**Pourquoi.** Supprimer un compte au Hub met l'espace Mail en suppression douce (`veridian_plan.deleted_at`,
`status='deleted'`, CONTRAT-HUB §5.8). Les données restent, restaurables. La purge définitive est humaine,
jamais automatique (contrat §5.8, règle 1) : il n'y a pas, et il ne doit pas y avoir, de tâche de purge. Mais
`workspaces.list` et `user.me` (amont) rendaient tous les espaces du membre, sans regarder ce statut.

**Ce qui est fait.** Le module `internal/veridian/espacesretires` enrobe `GET /api/workspaces.list` et
`GET /api/user.me`. Le fichier amont n'est pas touché : le motif `GET /chemin` gagne sur `/chemin`, et le
gestionnaire amont est relevé au câblage. Toute réponse 200 lisible est filtrée sur `deleted_at IS NOT NULL`.
- Erreur amont : la réponse passe telle quelle.
- Base muette : la liste part entière, l'affichage ne tombe pas pour un filtre.
- Un espace **suspendu** reste listé : son propriétaire peut encore payer. Seul un espace **supprimé** sort de
  la liste.

**La découverte du Hub aussi (22/12, `/api/users/by-email`, `LookupByEmail`).** Le relevé du Hub
(`hub reconcile`) voyait encore `antjacquet` et `guilhemjacquet1`, retirés par lui le 29/11
(`tenant_extra_app`, workspaces:2) : la découverte rendait les espaces sans lire `deleted_at`. Elle les
saute maintenant. Le second espace de ces deux personnes, `guilhemjacquet` (rôle admin, un autre tenant),
reste rendu : c'est une appartenance réelle, au Hub de ne pas la compter comme un écart.

**Reste ouvert.** `IssueMagicLinkForHub` choisit le dernier espace touché sans lire `deleted_at` : une
personne qui garde un espace actif et un espace supprimé plus récent atterrit dans le second, en mode
dégradé.

**Ce qui ne change pas.** Les données de l'espace, sa restauration (`tenants:restore` ou le Hub) qui le fait
réapparaître, le mode dégradé du middleware soft-deleted sur un accès direct par URL, la purge (`tenants:purge`,
confirmation `PURGE`, après `purge_eligible_at`).

**Preuve.**
- Tests : `go test ./internal/veridian/espacesretires/`, vus rouges sous sabotage du filtre.
- Prod : le sélecteur ne montre plus que les espaces actifs ou suspendus.
