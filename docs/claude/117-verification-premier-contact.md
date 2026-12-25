# 117. Un premier contact commercial ne part que sur une adresse vérifiée (24/12/2026)

Demande de l'infra, relayée par Prospection. **En service en staging seulement** (espaces jetables `vgessai*`) ; la prod
attend le feu vert de l'infra.

## Pourquoi

Le 24/12, l'automatisation `blogsanimauxj0` (robertbrunon) a été montée directement dans Notifuse (JWT propriétaire,
13:55 UTC). 84 premiers contacts sont partis sans aucune vérification ; 15 n'ont pas été remis (17,9 %). Le verrou d'import
d'acquisition (VER-309, `batch/import_audience_csv.py`, `split_by_verification`) tient, mais seulement pour ce qui passe par
l'import. Le seul endroit par où tout passe est le worker.

## Règle (`queue/veridian_verification_gate.go`, étape `Pre` du pipeline, après la porte du premier mail)

1. **Concerné** : une séquence ou une campagne (`automation`, `broadcast`), dont le profil assigné n'est pas le
   transactionnel réservé, vers un contact qui n'a **jamais reçu d'e-mail réussi de cet espace** (`message_history` :
   `sent_at` posé, sans `failed_at`, sans rebond dur ni refus de politique ; un rebond mou compte comme reçu).
   Une relance J+4/J+10 (J0 livré) n'est donc pas concernée. Le transactionnel et la boîte unifiée (`mail`) non plus.
2. **Admis** : seul un verdict `existe`, confirmé, de moins de 30 jours. Prod : la vue d'envoi ODH
   `odh.address_verifications_envoi_30j` (migration ODH 0214) ne rend que le dernier verdict confirmé de moins de 30 jours
   par adresse (minuscules), sans colonne `confirmed` : une ligne `existe` admet, aucune ligne ou tout autre verdict
   retient, et une vue VIDE retient tout. Même règle que VER-309 (`verification_gate.json`). La recette (staging) lit la VUE D'ESSAI
   `odh.address_verifications_envoi_30j_essais`, même règle, alimentée par l'essai dans `odh.address_verifications_essais`
   avec le compte `adresses_essais_rw` (INSERT, ALTER DELETE, SELECT sur cette seule table ; secret
   `~/credentials/odh-adresses-essais-rw.env`, jamais dans le Secret de prod). Jamais la vraie table ni le compte odh du pod.
   Garde : `verifgate/veridian_cibles_test.go` échoue si la recette vise la vraie table ou si la prod vise un objet d'essai.
   Avec la vue d'envoi, un verdict de plus de 30 jours ou non confirmé n'y figure pas : `verification_missing`.
3. **Sinon l'entrée RESTE en file**, jamais supprimée, le contact ne sort pas de la séquence. Raisons stables (visibles dans
   `queue.explain`, `queue.entries`, `logs:decisions`) :
   - `verification_missing` : aucun verdict ; `verification_stale` : verdict trop vieux ;
   - `verification_refused` : verdict autre que `existe`, ou non confirmé, ou daté dans le futur ;
   - `verification_unavailable` : source injoignable ou illisible, historique du contact illisible (essai dans 5 min).
   Les trois premières se relisent toutes les heures : l'envoi repart seul quand ODH a vérifié l'adresse.
   `queue:recompute --automation X` force la relecture.

## Source et réglages (`internal/veridian/verifgate/`)

- `VERIDIAN_VERIFICATION_GATE=on|off` (défaut off) ; `VERIDIAN_VERIFICATION_WORKSPACES` : ids séparés par des virgules,
  `préfixe*`, ou `*` (tous). Un espace hors liste n'est pas concerné.
- `VERIDIAN_VERIFICATION_CH_URL` (ClickHouse ODH, `http://100.96.29.49:28123`, réseau hôte de rise), `_CH_USER`
  (`adresses_ro`, commun avec la porte de Prospection, SELECT sur la seule vue d'envoi ; il remplace `notifuse_verif`,
  qui lisait la table brute et contournait la règle des 30 jours), `_CH_PASSWORD` (Secret scellé, jamais une valeur du chart), `_CH_TABLE` (défaut la vue d'envoi), `_MAX_AGE_DAYS` (30).
  Utilisateur ET clé en en-têtes (`X-ClickHouse-User`, `X-ClickHouse-Key`) : l'utilisateur en paramètre d'URL rend
  516 « empty user name » (mesuré par Prospection le 25/12).
- **Prod (décision de l'infra, 25/12/2026)** : robertbrunon seul. À allumer quand ODH a créé `adresses_ro` et la vue,
  preuve en prod avec une adresse sans verdict. Réseau : sorties de la prod ouvertes (NetworkPolicy Ingress seule),
  `100.96.29.49:28123` répond depuis les deux pods (ovh-prod et rise, 25/12). Fermer les sorties est un autre chantier
  (branche `proposition/sorties-prod`, recette d'abord).
- **Fermeture par défaut** : porte demandée mais configuration illisible = elle s'applique PARTOUT et chaque lecture échoue
  (`verification_unavailable`). Aucune lecture n'est traitée comme « admis ».
- Requête HTTP en lecture seule, adresse en paramètre typé (`{email:String}`), délai 5 s. Verdict gardé 5 min par
  exemplaire, une erreur jamais. Vue brute : `confirmed` est un UInt8 (0/1), toute autre valeur est illisible.
- Compte `adresses_ro` (créé par ODH le 25/12) : `SELECT` sur la seule vue d'envoi, tout le reste refusé, écriture
  comprise (prouvé par ODH) ; adresses autorisées : app-01, ovh-prod, node02, pods de rise. Mot de passe :
  `~/credentials/odh-adresses-ro.env` (`ODH_CLICKHOUSE_PASSWORD`), scellé sous la clé `ODH_ADRESSES_RO_PASSWORD` par
  `veridian-cluster/scripts/sceller-env.py` (variable passée par l'environnement, jamais affichée). L'ancien
  `notifuse_verif` (table brute) est supprimé par l'infra une fois le staging basculé.

## Épreuve

- Tests : `verifgate/verifgate_test.go` (règle, configuration, cache, source HTTP, injection), `veridian_verification_gate_test.go`
  (report sans sortie, hors périmètre, campagne, branchement dans `Pre` vu rouge en débranchant l'appel).
- Staging : `scripts/e2e/verification-gate.py` (espace jetable, séquence live, puits local, verdicts d'essai écrits dans la vraie
  table ODH avec `source_unit = notifuse-essai-<espace>` puis effacés). Sortie 0/1/2.

## Réseau (mesuré le 25/12)

- ClickHouse d'ODH est en réseau de l'hôte sur rise, à l'écoute de la seule IP tailnet. Le pare-feu de rise (nft, chaîne
  « conteneurs ») refuse tout conteneur vers l'hôte, sauf trafic admis par une NetworkPolicy. Depuis un pod sur rise :
  « connection refused » ; depuis un pod d'app-01 : la vue répond. La porte fermait donc tout (`verification_unavailable`),
  comme voulu.
- Staging : ligne de sortie ClickHouse (100.96.29.49, 28123) ajoutée à sa liste de sorties, et DNS (53) vers l'extérieur,
  sans quoi la porte du relais (VER-225) ne joint pas les serveurs de Spamhaus et rien ne part (`relay_unverified`).
- **Prod : sa NetworkPolicy n'a aucune règle de sortie.** Un exemplaire de prod sur rise (il y en a un) ne joindrait pas
  ClickHouse ; s'il est le meneur (seul à envoyer, fiche 101), tout premier contact des espaces visés reste en file.
  Avant d'allumer la prod, l'infra choisit : une règle de sortie pour Notifuse (le chart le permet, `sorties`, mais
  toute règle de sortie ferme le reste par défaut) ou une exception du pare-feu de rise pour ce port.

## ÉTEINTE en production (25/12/2026, vers 14 h 30, ordre de Robert)

- Ordre de Robert à Netlinking, vers 14 h 20, relayé mot pour mot :
  « faut envoyer aux limites de mes débit de mail je veux qu'on envoie bordel de merde et qu'on creuse les offres deja la
  j'en aia ssez de parler démerde toi on envoie quoi qu'il en coute » ; sur l'arrêt automatique : « putain mais j'ai jamais
  demandé cette regle il l'as ajouté recemment notre amis agent notifuse ».
- Les portes 117 et 118 sont éteintes sur robertbrunon (`VERIDIAN_VERIFICATION_GATE: "off"`, `VERIDIAN_AUTOPAUSE: "off"`,
  `deploy/k8s/valeurs-prod.yaml`). Les réglages restent en place : rallumer, c'est remettre "on".
- La règle venait de l'infra, pas de Robert (l'infra le confirme le 25/12). Les autres protections restent :
  ralentissement par réputation, plafonds par fournisseur, désinscription, blocage des rebonds.
- Porte de sortie : Robert la redemande, ou une coupure de domaine d'envoi le justifie, mesure à l'appui.

## En production (25/12/2026, feu vert de l'infra)

- Allumée sur `robertbrunon` SEUL : `VERIDIAN_VERIFICATION_GATE=on`, `VERIDIAN_VERIFICATION_WORKSPACES=robertbrunon`
  (`deploy/k8s/valeurs-prod.yaml`), vue d'envoi lue par `adresses_ro`.
- **Allumée sans espace, elle reste éteinte** et le journalise, comme l'arrêt automatique (118), même si le reste de la
  configuration est illisible (`TestBuild_OnWithoutSpaceStaysOff`). Configuration illisible AVEC une liste lue : seuls
  les espaces listés sont retenus, jamais un espace client (`TestBuild_BrokenConfigKeepsItsScope`). Mode illisible
  (liste non lue) : fermée partout.
- **Les transactionnels n'y passent jamais.** L'API transactionnelle (formulaires, factures, connexions, alertes) part par
  `EmailService.SendEmailForTemplate`, sans la file d'envoi ; la porte n'est appelée que par le pipeline de la file, et
  n'y lit que `automation` et `broadcast`. Garde : `queue/veridian_verification_gate_portee_test.go` (sources, et lecture
  du code : le transactionnel ne touche pas la file, la porte n'a qu'un appelant). Vu tomber sur 4 mutants.
- Un verdict « indice favorable » (ODH, sortie classée chez Spamhaus) n'est PAS admis : seul `existe` passe.

## Avant la prod (décision de l'infra)

- Périmètre : `robertbrunon` seul, ou `*`. Avec `*`, le premier mail d'une séquence de bienvenue d'un client (inscrit
  volontaire, jamais vérifié par ODH) resterait en file : la liste explicite est le défaut sûr.
- Tant que la table ODH est vide, tout premier contact des espaces visés reste en file : voulu.
- Le 30 est une copie de `max_age_days` : la source unique serait une vue ODH qui porte la règle.
