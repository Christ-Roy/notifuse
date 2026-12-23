# Notifuse : les six ports, qui s'y connecte, IP réelle, TLS

Le chart crée un Service ClusterIP par port (`composants.notifuse.ports`). Il ne crée AUCUNE exposition publique : pas
d'IngressRouteTCP, pas de port hôte. Les entrées publiques (25, et le 443 par nom pour IMAP et SMTP des boîtes) restent à l'infra,
comme le demande `CONTRAT-APP.md`. Référence Nomad : `~/nomad-veridian/docs/claude/29-entrees-courrier-notifuse.md`, fiches 71, 84, 93
de ce dépôt, et les jobs `jobs/saas-prod/notifuse-mx-entree.nomad.hcl` et `notifuse-smtp-entree.nomad.hcl`.

## Les six ports

| Port (nom) | Service Nomad | Qui s'y connecte | IP réelle du client utile ? | Qui porte le TLS |
|---|---|---|---|---|
| **8081** (`http`) | `notifuse-web` (Traefik) | Navigateurs (console), API et Hub (HMAC), suivi des envois (`track.agences-veridian.fr`), lab interne (tailnet) | **Oui, mais le code lit mal** (voir « Points de sécurité »). | Traefik (certificats par nom), la route est `websecure` |
| **587** (`smtp`) | `notifuse-smtp` | Applications Veridian ou clientes qui parlent SMTP au relais (fiche 71). Phase 1 : **tailnet seul**, AUTH obligatoire | **Non.** Le code du relais ne lit pas `RemoteAddr` (`internal/veridian/smtprelay`). HAProxy `notifuse-smtp-entree` ne met pas d'en-tête PROXY (0 occurrence). | **L'application** : STARTTLS, certificat `relais-smtp.veridian.site` géré par `relaycert` (DNS-01 Cloudflare, chiffré en base). HAProxy fait du TCP brut. |
| **1993** (`imap`) | `notifuse-imap` | Clients IMAP des boîtes louées (Apple Mail, Thunderbird…) via `imap.veridian.site:443` (SNI) | **Oui.** Limites par adresse et par /64 (fiche 29 : 50 connexions, 120 par minute). | **Traefik** (certificat `*.veridian.site`, option `boites@file`). L'application tourne en clair derrière, `VERIDIAN_IMAP_BEHIND_TLS_PROXY=true`. |
| **5465** (`boxsmtp`) | `notifuse-boxsmtp` | Clients SMTP soumission des boîtes louées via `smtp.veridian.site:443` (SNI). Absent du staging | **Oui**, mêmes limites (20 connexions et 60 par minute par /64). | **Traefik**, comme IMAP. |
| **2525** (`mx`) | `notifuse-mx` | **MTA externes** (Internet) qui livrent aux boîtes (`messagerie-nord-776.fr`, profils) et aux réponses Gmail (`reponses.veridian.site`). Public via le **25** de 51.210.7.44 (HAProxy `notifuse-mx-entree`, `send-proxy-v2`) | **Oui**, listes noires, limites, adresse dans le journal. | **L'application** : STARTTLS (le HAProxy laisse passer, fiche 29). Certificat à deux noms (`mx.veridian.site` et `relais-smtp.veridian.site`), émis par `relaycert`. |
| **9464** (`activite`) | `notifuse-activite` | Prometheus de la flotte (scrape `/metrics`), tailnet seul. Aucun client | Non | Aucun (HTTP en clair, réseau interne) |

## Ce qu'impose le PROXY v2 (le point qui casse la bascule si on le rate)

HAProxy de l'infra envoie l'adresse réelle du client en PROXY v2 à trois récepteurs : **IMAP, boxsmtp et MX**. Ces récepteurs
ne la lisent que si la source est dans leur liste de confiance :

- `VERIDIAN_MX_TRUSTED_PROXIES`, `VERIDIAN_IMAP_TRUSTED_PROXIES`, `VERIDIAN_BOX_SMTP_TRUSTED_PROXIES` = `172.26.64.1/32,100.88.202.29/32`
  aujourd'hui (passerelle du pont Docker d'ovh-prod, et tailnet d'ovh-prod). **Dans k3s, l'IP source de HAProxy sera celle du nœud
  ou du pod de l'entrée : ces listes doivent être recalées avant la bascule, ou le courrier entrant est refusé (ou, pire, accepté
  depuis n'importe quelle source).**
- Liste vide = **n'importe quel pair du réseau peut annoncer une adresse de client** (les récepteurs le journalisent en avertissement).
  Ne jamais la laisser vide en k3s.
- Le relais 587 n'a pas de PROXY : il n'a pas besoin de liste.

## Ce que le chart ne sait pas faire pour le courrier

1. **Pas de port public** : il faut une entrée côté infra pour 25 (HAProxy, IP publique), 443 par nom (Traefik `IngressRouteTCP` avec SNI,
   `proxyProtocol` vers HAProxy), et rien d'autre.
2. **Pas de restriction par port** : `networkPolicy` autorise, pour TOUS les ports du pod, les namespaces listés dans `accesDepuis`.
   Le trafic admis vers 9464 ou 1993 est donc le même que vers 8081. La seule barrière sur les ports de courrier est la liste de
   confiance PROXY de l'application.
3. **Pas de TCP dans les routes** : `routes` ne produit que des `IngressRoute` HTTP sur `websecure`.
4. **Un seul point d'entrée HTTP** : le routeur `notifuse-lab` existe aussi sur le `web` (port 80) chez Nomad. Le chart ne pose que `websecure`.
5. **Sondes** : une seule sonde de vie (voir `valeurs.yaml`). `/healthz` perd son redémarrage à 90 s.

## Écarts relevés (ce qui n'est PAS traduit fidèlement)

- **Déploiement** : Nomad fait un canari, `auto_promote` et `auto_revert`. Le chart fait un `RollingUpdate` sans retour automatique.
  `progressDeadlineSeconds` est fixé à 600 s (Nomad : 5 min en prod, 15 min en staging). Pour le courrier, un déploiement
  raté reste donc à reprendre à la main.
- **`preStop` du staging** : Nomad n'a pas de `shutdown_delay` en staging, mais le chart ne sait pas poser 0 (`0` devient la valeur par défaut, 20 s).
- **Volumes** : la base staging (`db`) a un volume local ; le chart refuse un volume avec `replicas > 1`, ce qui est juste ici.
- **Utilisateur du conteneur Notifuse en staging** : le HCL n'en pose pas, donc Nomad le faisait tourner en root (l'image n'a pas de `USER`).
  Le chart impose un uid non nul, la traduction passe en 65534, comme la prod. C'est un durcissement, à tester.
- **Traefik `loadbalancer.healthcheck`** (2 s, `/healthz`) : le chart ne sait pas le poser. Sans lui, Traefik attend les retraits du catalogue
  (la prod a `shutdown_delay` de 30 s pour compenser).
- **Sablier (staging)** : le réveil à la demande n'existe pas dans le chart. Le staging tourne donc en permanence une fois basculé.
- **Chaque annexe partage le `utilisateur` du pod** : le chart ne sait pas donner un autre uid à un conteneur. Le smtp-sink
  (`notifuse-staging`) tourne donc en 65534 et s'installe dans `/tmp`. Chez Nomad, il tournait en root.

## Points de sécurité relevés en lisant le code (non corrigés, à décider)

- **Limite par IP lisant `X-Forwarded-For` en premier** : `internal/http/middleware/veridian_rate_limit.go:263` à `:270`, et
  `internal/http/public_handler.go:587` (`getClientIP`). Traefik AJOUTE son en-tête à celui du client, il ne le remplace pas
  (sauf réglage contraire). Un client qui envoie son propre `X-Forwarded-For` change donc d'adresse à volonté : la limite par IP
  est contournable. À vérifier côté Traefik (`trustedIPs` ou écrasement de l'en-tête) et à corriger dans le code (lire
  l'en-tête seulement depuis une source de confiance).
- **Liste de confiance PROXY vide** (voir plus haut) : avertissement seulement.
- **`pkg/netguard/netguard.go:166`** : relais Tailscale codés en dur (pas de courrier, mais à savoir pour la bascule).

## Ce qu'il faut à l'infra pour ouvrir la bascule du courrier

1. Une entrée HAProxy (ou équivalent) pour 25, 443 (IMAP et SMTP par SNI), avec PROXY v2 vers `mx`, `imap` et `boxsmtp`.
2. Les listes `*_TRUSTED_PROXIES` recalées sur les IP réelles de l'entrée k3s (vérifiées par un test d'envoi).
3. Le 587 tailnet : une entrée qui pointe sur le Service `notifuse-smtp` de k3s (TCP brut, sans PROXY).
4. Le certificat de Traefik pour `imap.veridian.site`, `smtp.veridian.site` et `track.agences-veridian.fr`, et le `TLSStore`.
5. Une preuve de bout en bout sur le courrier réel : une boîte de test, un MTA externe, l'IP réelle vue par l'application.

## Branchement de l'entrée Nomad sur k3s (infra, 23/12)
- NodePort en `externalTrafficPolicy: Local`, joignable sur le tailnet seulement (fermé au public, prouvé par l'infra). Ports
  réservés : **30025** mx, **30143** imap, **30465** boxsmtp, **30587** smtp. Le chart les recevra par `portsNoeud`.
- L'entrée `notifuse-mx-entree` (Nomad, ovh-prod) reçoit des lignes `server` fixes vers app-01 et ovh-prod, avec `send-proxy-v2`
  et le même tcp-check 220/221.
- Source vue par le pod, mesurée par l'infra : `100.88.202.29` si l'entrée vise un pod d'app-01, `10.42.3.1` si elle vise un pod
  d'ovh-prod. `10.42.3.1/32` est donc ajouté aux trois listes `*_TRUSTED_PROXIES`, et rien de plus large : jamais `10.42.0.0/16`, sinon
  n'importe quel pod pourrait forger un en-tête PROXY.
- Preuve après bascule : un mail de test vers une boîte louée, reçu ; et dans les journaux de Mail, l'IP réelle de l'expéditeur,
  pas celle du nœud.

## Incident du 23/12 : entrée annulée par l'auto_revert de Nomad
Les entrées ont été déployées (01:28:44Z) avant que le NodePort de k3s existe : Argo servait encore une révision sans
`portsNoeud`, jusqu'à 01:31:40Z. Leur contrôle `/sante` exige au moins un serveur ; le déploiement a dépassé son échéance de
progression, et Nomad est revenu à l'ancienne version (serveurs Nomad seuls, alors que Notifuse Nomad était arrêté). Courrier
coupé d'environ 01:39 à 01:55Z. Une vérification faite juste après le déploiement ne voit pas ce retour.
**Règle** : déployer une entrée qui vise k3s seulement après que le service k3s répond, puis vérifier le statut du déploiement
(`nomad job deployments <job>` : `successful`) et rejouer la bannière plus de 10 min après.
