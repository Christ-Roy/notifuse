# 120. Contrat Notifuse ↔ moteur d'envoi (KumoMTA), version 1 : relecture côté Notifuse (25/12/2026)

**Origine** : infra (veridian-cluster `docs/MTA.md` § 2, 6, 7), demande de Robert du 25/12 : « on veut pouvoir scale »,
voir le moteur d'envoi « en même temps ». **Portée** : réponse au contrat et place à préparer dans le code, derrière un
réglage éteint. Rien n'est branché.
**Tranché par Robert (25/12, « le plus propre »)** : sur un refus d'un fournisseur, on ralentit et on attend, on ne change
JAMAIS d'identité. Aucun mode « changer » n'est écrit pour le nouveau moteur. La bascule actuelle entre identités reste
telle quelle, et disparaît avec le passage au moteur, un relais à la fois.

## 1. Les champs au moment de l'envoi (`SMTPService.SendEmail`, `internal/service/smtp_service.go:385`)

`SendEmailProviderRequest` porte : `WorkspaceID`, `IntegrationID` (le profil d'envoi), `MessageID`, `FromAddress`,
`FromName`, `To` (un destinataire), `Subject`, contenus, `Provider`, `EmailOptions` (Reply-To, In-Reply-To, References,
List-Unsubscribe, pièces jointes).

| En-tête du contrat | Existe à l'envoi ? | D'où il viendrait |
|---|---|---|
| `X-Veridian-Id` | oui | `MessageID` (déjà notre Message-ID, `veridian_send_message_id.go`) |
| `X-Veridian-Identite` | à moitié | le profil (`IntegrationID`) et le domaine du From. **L'IP n'existe pas chez nous** : le relais la choisit. Il faut une table profil → (domaine, IP) tenue d'un seul côté. |
| `X-Veridian-Type` | non | connu en amont : `message_history.veridian_message_type` (V61) et la source de la file (broadcast, automation, transactionnel). À passer jusqu'au transport. |
| `X-Veridian-Fournisseur` | non | connu dans la file : la classe du fournisseur destinataire (25 classes, fiche 19 et 106). À passer jusqu'au transport, avec une table de correspondance vers les familles du moteur. |
| `X-Veridian-Conduite` | non | toujours « attendre » (Robert, 25/12) : en-tête fixe, aucun réglage. |
| `X-Veridian-Expire` | non | aucune échéance dans la file. Proposition : la fin de la fenêtre d'envoi du jour (fiche 23), sinon 72 h. |

**Comment les passer sans toucher l'upstream** : `internal/domain/email_provider.go` est gelé (une ligne au plus). Les
champs voyagent dans le contexte (`internal/veridian/mtaentetes`, clé de contexte posée par la file dans
`veridian_send_pipeline.go`, lue dans `smtp_service.go` par une ligne de branchement, comme le fil des relances). Le
signataire DKIM (`internal/veridian/domauth/sign.go`) signe une liste fermée d'en-têtes : les `X-Veridian-*` n'y sont pas et
n'y entreront pas. Un essai le tiendra.

## 2. La route de retour : une route neuve

**Une route neuve**, `POST /api/veridian/mta.events`, et pas `ProcessWebhook` :
- `ProcessWebhook` (`inbound_webhook_event_service.go:64`) est upstream. Il est rangé par intégration (SES, Mailgun…) et
  chaque fournisseur y a son analyseur et sa propre authentification. Y greffer le moteur, c'est patcher l'upstream.
- La route neuve : signature HMAC (un secret à part, scellé, rotation possible), dédoublonnage sur `evenement_id`
  (contrainte unique, un rejeu renvoie 200), réponse 2xx seulement une fois l'événement écrit.
- Elle se branche sur les effets qui existent : remis → `delivered_at` ; refuse, rendu, expire → échec et liste de
  suppression comme un rebond (fiche 17) ; plainte → suppression immédiate ; rebond_tardif → même effet qu'un rebond dur.
- Elle doit aussi pouvoir recevoir les événements par lots : un appel par mail remis, c'est autant d'appels que d'envois.

## 3. Ce qui gêne dans le contrat

1. ~~« changer » contre l'identité figée d'un fil~~ : tranché par Robert, on attend toujours. L'identité reste figée pour
   tout un fil, relances comprises.
2. **4xx ou coupure, redépôt sur le secours avec le même identifiant** : le moteur doit dédoublonner sur `X-Veridian-Id`
   des deux côtés (principal et secours). Sinon une coupure après le 250 et avant la réponse fait partir deux mails.
3. **Deux voies pour les rebonds** : notre analyseur NDR par IMAP (fiche 17) continue de lire les rebonds qui arrivent dans
   les boîtes. Le moteur enverra aussi `refuse` et `rebond_tardif`. Il faut un seul effet par mail, et le dédoublonnage par
   `MessageID` côté Notifuse.
4. **L'IP dans l'identité** : tant que la table profil → (domaine, IP) n'existe que chez le moteur, Notifuse ne peut pas
   « choisir l'IP ». Il faut la poser d'un côté et la lire de l'autre.
5. **Le tour de rôle par fournisseur** : Notifuse a les plafonds et débits par classe (fiche 08, 38, 69). Le moteur tient
   le débit par IP et par fournisseur. Les deux limites s'empilent : la plus basse gagne. Le contrat doit dire qui affiche
   la vérité d'un débit à l'écran.

## 4. La place préparée dans le code (prochaine étape, réglage éteint)

- `VERIDIAN_MTA_ENTETES=off` par défaut : rien ne change dans un envoi réel.
- Allumé (staging seulement), on obtient :
  - les six en-têtes posés ;
  - l'identité figée pour tout un fil, lue sur le premier mail ;
  - le tour de rôle par classe de fournisseur entre les identités d'un profil multiple ;
  - l'équité entre clients, déjà donnée par un lot par espace (worker.go) et le vivier par séquence (fiche 119).
- Preuves : un essai qui lit les en-têtes reçus par le puits `smtp-sink`, et un essai DKIM qui reste valide après le
  retrait des en-têtes.
