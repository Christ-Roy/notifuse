# 116 · Pause d'un hébergeur destinataire, par ses MX (24/12/2026)

**Pourquoi.** Signalé par l'infra le 24/12 : l'hébergeur espagnol de `mx.serviciodecorreo.es` et
`mx.buzondecorreo.com` (82.223.190.100 et .101) ne répondait plus à l'IP du relais d'ilumphotos
(57.129.37.209, rise), alors qu'il répondait à nos autres machines. 13 mails attendaient jusqu'à 3 jours dans la
file du relais, et 109 envois de séquence (105 contacts, 103 domaines sur 806) étaient encore en file chez lui.
Aucun levier ne mettait en pause « sans supprimer » : l'exclusion de classe (fiche 27) fait échouer l'envoi, et
le plafond ou la cadence d'une classe ne descendent pas à zéro (0 = non réglé). Ces domaines n'ont d'ailleurs pas
de classe propre.

**Ce que fait la pause.** Un suffixe de MX en pause, par espace (table `veridian_mx_pause`, V97) :
- les envois COMMERCIAUX (séquence, campagne) vers un destinataire dont un MX finit par ce suffixe (étiquette
  entière) ATTENDENT (`defer_reason = mx_paused`, nouvel examen toutes les heures) ;
- rien n'est supprimé, aucun contact ne sort de sa séquence, l'envoi repart seul quand la pause est levée ;
- le transactionnel et le mail écrit à la main ne sont jamais retenus ;
- évaluée dans la porte du relais (`relay_blocklist`), en tête, avant Spamhaus et seulement fenêtre ouverte :
  l'ordre canonique de la cascade ne change pas ;
- lecture de la table en échec : rien ne part (5 min) ; MX introuvables : pas de pause (le rebond traite) ;
- aucune pause dans l'espace = aucune résolution DNS. Caches : pauses 1 min (levée vue tout de suite par la route),
  MX 6 h.

**Commandes.** `notifuse-admin --env prod mx:pause-set <ws> --suffix serviciodecorreo.es --reason "…"`,
`mx:pause-list <ws>`, `mx:pause-delete <ws> --suffix …`. Routes `/api/veridian/mxPause.{list,set,delete}`
(lecture : `workspace:read`, écriture : `workspace:write`).

**Code.** `internal/veridian/mxpause` (table, vérificateur, service, routes),
`internal/service/queue/veridian_mx_pause_gate.go` (porte), une ligne dans `veridian_relay_blocklist_gate.go`.

**Ne pas.** Changer le relais ou l'adresse d'envoi pour contourner un filtrage : c'est une décision de Robert.
Une pause se lève quand l'hébergeur répond de nouveau à l'IP du relais (mesure de l'infra).

**Levée proposée chaque matin (24/12).** Cause mesurée par l'infra depuis nos cinq machines : 57.129.37.209 (rise) est
la seule sur UCEPROTECT niveau 2 (bloc OVH 57.129.0.0/17), et la seule à qui l'hébergeur ne répond pas sur le port 25.
On ne paie pas de retrait (loi 1 ; la liste vise le bloc d'OVH). Le CronJob `notifuse-garde-pause-mx` (valeurs-prod,
script dans `fichiersPublics`, sur `veridian-rise-01` car son adresse de sortie est celle du relais, 07:35) dit :
`tient` (rien à faire), `levable` (ligne `PAUSE_MX_LEVABLE` avec la commande exacte, règle Grafana
`vrd-mail-pause-mx-levable` dans veridian-cluster), ou non abouti si un témoin (127.0.0.2 de la liste, bannière 220 de
Gmail) ne répond pas (le Job échoue, `vrd-k8s-job-echoue`). Levée jamais automatique. Rejouer à la main :
`yq '.fichiersPublics["garde-pause-mx.sh"]' deploy/k8s/valeurs-prod.yaml | ssh rise 'docker run --rm -i --user 65534 alpine:3.21 sh -s'`.
