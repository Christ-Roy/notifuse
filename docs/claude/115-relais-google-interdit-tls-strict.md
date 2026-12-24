# 115 · Relais SMTP de Google interdit aux espaces, TLS strict vers le public

**Pourquoi (24/12/2026, VER-307).** Le relais SMTP de Google Workspace
(`smtp-relay.gmail.com`) sert de secours à Brevo et reconnaît NOS adresses de
sortie (app-01, ovh-prod) sans identifiant. Un espace choisit son propre serveur
SMTP, identifiant facultatif, depuis des pods qui sortent par ces adresses. Sans
verrou, un client enverrait au nom de `veridian.site` par Google.

**Le verrou, trois couches** (aucune ne suffit seule) :

1. **Le nom** `smtp-relay.gmail.com` (et `.google.com`, `.googlemail.com`,
   sous-domaines, casse et point final compris) est refusé à l'enregistrement
   (`SMTPSettings.Validate`) et à la connexion (`veridianDialSMTP`).
2. **L'adresse** du relais (résolue, cache de 10 min) est refusée : IP littérale
   à l'enregistrement, adresse réellement jointe à la connexion (`Control` du
   dialer, pas de rebinding). Un nom quelconque pointé vers le relais tombe ici.
3. **TLS strict** vers toute adresse publique : STARTTLS obligatoire et
   certificat vérifié contre le nom saisi. Le certificat du relais ne porte que
   `smtp-relay.gmail.com` : tout autre nom ou IP qui y mène échoue à la poignée
   de main, avant `MAIL FROM`. Texte clair ou `skip_tls_verify` : seulement vers
   une adresse interne de la liste d'exceptions (nos relais, fiche 64).

`smtp.gmail.com` (autre adresse, authentifiée) reste permis : mot de passe
d'application (fiche 09).

**Code** : `internal/domain/veridian_smtp_relay_guard.go` (noms, adresses,
contrôle d'enregistrement), `internal/service/veridian_smtp_relay_guard.go`
(connexion). Une ligne dans chaque fichier amont (`Validate`, dialer de
`sendRawEmailWithSettings`).

**Mesuré avant de poser le TLS obligatoire (24/12)** : les 28 réglages SMTP des
espaces en prod sont en `use_tls`, aucun en `skip_tls_verify` ; aucun cassé.

**Ne pas** : ajouter une exception par espace vers le relais. Si Veridian doit un
jour envoyer par Google depuis Notifuse, c'est la configuration système (mailer
de l'instance, variables d'environnement), jamais une intégration d'espace.
