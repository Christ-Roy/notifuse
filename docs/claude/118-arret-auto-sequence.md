# 118. Une séquence commerciale s'arrête seule au-delà de 5 % de non-remises (24/12/2026)

Demande de l'infra, relayée par Prospection, même chantier que la fiche 117. **En service en prod sur robertbrunon seul depuis le 25/12**
(décision de l'infra) ; ailleurs `VERIDIAN_AUTOPAUSE` absent = éteint.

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

## Pourquoi

`blogsanimauxj0` (robertbrunon), 24/12 : 84 envois, 15 rejets définitifs (10 « Relay access denied », 5 boîtes
inexistantes). Rien ne l'a arrêtée, et Notifuse n'avait compté que 7 rejets : les 8 autres étaient rangés en refus de
politique (cause ci-dessous). Avec cet arrêt, la séquence se coupait vers le 20e envoi.

## Règle (`internal/veridian/autopause`, appelée par `queue/veridian_autopause_gate.go`, étape `Pre`)

- Au dépilage d'une entrée de séquence (pas une campagne, pas le profil transactionnel réservé), on compte dans
  `message_history` les envois de la séquence (`sent_at`) et leurs non-remises définitives : `HardBounce`, `bounced_at`
  sans libellé mou ni politique, et `PolicyBounce` dont le diagnostic contient « relay access » (lignes d'avant le
  correctif).
- **Au moins 20 envois et rejets > 5 %** (strictement) : pause par le chemin natif, dans une transaction (verrou de la
  séquence, déclencheur retiré, statut `paused`, file `PauseBySourceTx`), coupure écrite dans
  `veridian_automation_autopause` (V98, base d'espace). Rien n'est supprimé, aucun contact ne sort.
- **Réarmement** : le compte repart de la dernière coupure. Relancée par un humain (`automations:activate`), la séquence
  a 20 envois devant elle avant d'être réévaluée.
- **Fusible** : une lecture en échec laisse passer (journal « évaluation impossible »). Une séquence saine est relue au
  plus une fois par minute et par exemplaire.
- Réglages : `VERIDIAN_AUTOPAUSE=on|off`, `VERIDIAN_AUTOPAUSE_WORKSPACES` (ids, préfixes `x*` ou `*` ; allumé sans espace,
  l'arrêt reste éteint et le journalise), `VERIDIAN_AUTOPAUSE_MIN_SENT` (20), `VERIDIAN_AUTOPAUSE_MAX_RATE_PCT` (5).
- **Prod (décision de l'infra, 25/12/2026)** : allumé sur **robertbrunon seul**, 5 %, plancher de 25 envois. Un espace de
  client ne s'y ajoute qu'avec Robert ; pour eux, une alerte sans blocage reste à proposer. Staging : `apessai*` (l'essai).
  Preuve d'allumage : la ligne « Arrêt automatique des séquences commerciales en service » porte `workspaces`,
  `min_sent` et `max_rate_pct`.

## Où ça se voit

- `queue:explain` : la file de la séquence en `automation_paused` ; `logs:decisions --reason automation_paused` : le
  détail (« N non-remises définitives sur M envois »).
- Journaux : ligne `AUTOMATION_AUTO_PAUSED` (champs `workspace_id`, `automation_id`, `detail`), relevée par l'alerte
  critique `vrd-mail-sequence-coupee` (`veridian-cluster/plateforme/alertes/groupes/veridian-notifuse-activite.yaml`),
  qui dit quoi faire. Expression éprouvée contre Loki le 24/12 (témoin sur une ligne réelle, règle à 0).

## « Relay access denied » rangé en politique : le diagnostic était coupé

Le classement savait déjà que « Relay access denied » (5.7.x) est une adresse morte (VER-220,
`domain/veridian_bounce_relay_denied.go`). Mais `pkg/veridian_ndr` lisait `Diagnostic-Code` ligne par ligne : Postfix
replie la ligne vers 78 caractères (RFC 3464 suit le pliage de RFC 5322), et avec une adresse longue le texte arrivait en
« … : Relay access », « … : Relay » ou « … : ».

**Correctif retiré puis revenu le 25/12 (infra)** : joindre les lignes ferait passer ces refus en rebond dur, donc bloquerait
le contact, alors que le classement ne sait pas QUEL serveur a refusé. Le même texte peut venir d'un de nos relais (IP
non autorisée, profil SMTP mal réglé) : un incident chez nous bannirait alors de bons contacts. Préalable exigé :
`Remote-MTA` porté jusqu'à `domain.BounceInput`, rebond dur seulement si c'est le serveur du destinataire, et un essai
rouge où le même texte émis par notre relais reste temporaire et sonne. Ce passage existe depuis le 25/12 (fiche 17, « Relay access
denied ») et le correctif du texte replié est revenu le même jour. L'arrêt automatique compte déjà le texte coupé par « relay access » :
au pire il met une séquence en pause (sens sûr), il ne bloque aucun contact.

## Épreuve

- Tests : `autopause_test.go` (seuil, configuration, coupure par le chemin natif, cache, séquence déjà en pause, lecture en
  échec), `autopause_pg_test.go` (vraie base d'espace : compte réel, coupure écrite, réarmement), gate et branchement dans
  `Pre` (`veridian_autopause_gate_test.go`, `veridian_send_pipeline_test.go`).
- Staging : `scripts/e2e/autopause.py` (espace jetable, puits local, rejets écrits comme le fait la chaîne des rebonds).

## Historique en prod (mesuré le 25/12, rien n'est réécrit)

104 refus « Relay access » au texte coupé restent rangés en politique, contacts encore actifs dans leurs listes :
animalsd 33, greenbeamcraft 27, robertbrunon 26, guilhemjacquet 15 (sur 16 refus de politique), ilumphotos 3. Aucun
« Relay access denied » complet n'est en politique (VER-220 tient). Le compte de l'arrêt automatique les reprend déjà ;
le blocage des contacts et le débit par classe (hostinger) ne les voient pas. Reclassement proposé, en attente du feu vert
(données de clients ; le retour arrière demande aussi de remettre les contacts dans leurs listes, donc les id des lignes
et des contacts sont relevés avant), par espace :

    UPDATE message_history SET bounce_type = 'HardBounce', bounced_at = COALESCE(bounced_at, updated_at)
     WHERE bounce_type = 'PolicyBounce'
       AND (status_info ILIKE '%relay access%' OR status_info ~ '5\.7\.1 <[^>]+>: (Relay)?\s*$');

`bounced_at` posé, le déclencheur de `message_history` passe le contact en `bounced` dans ses listes (chemin natif).
