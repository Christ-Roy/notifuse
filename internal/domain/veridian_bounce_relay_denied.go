package domain

import (
	"regexp"
	"strings"
)

// « Relay access denied » (VER-220 du 23/11/2026, origine exigée le 25/12/2026).
//
// Un refus définitif « Relay access denied » du serveur du DESTINATAIRE est une adresse morte : ce
// serveur n'héberge pas le domaine (MX périmé, domaine parti ailleurs), aucun envoi n'y arrivera.
// Mais le même texte peut venir de NOTRE relais (relais mal réglé, chaîne de relais qui ne se
// reconnaît plus) : là l'adresse n'y est pour rien, et la classer morte bannirait des contacts
// vivants par une panne de notre côté (exigence de l'infra, 25/12/2026).
//
// Le classement ne voit pas le rapport brut : l'appelant qui le lit (la boîte unifiée,
// internal/veridian/bounces) annote donc le diagnostic avec l'origine du refus, lue dans
// Remote-MTA et comparée à nos relais. Trois cas :
//   - refus du serveur du destinataire (annoté « externe ») : rebond dur ;
//   - refus par un de nos relais (annoté « nôtre ») : échec temporaire, et l'appelant alerte ;
//   - origine inconnue (aucune annotation) : la règle ne s'applique pas, le code DSN décide
//     (5.7.x : refus de politique, le contact reste dans ses listes), comme avant VER-220.
// Seul un code 5.7.x compte ; un 4.x.x (« try later ») reste temporaire.

// VeridianRelayOrigin : qui a émis un refus « Relay access denied ».
type VeridianRelayOrigin string

const (
	VeridianRelayOriginUnknown  VeridianRelayOrigin = ""
	VeridianRelayOriginExternal VeridianRelayOrigin = "externe"
	VeridianRelayOriginOurs     VeridianRelayOrigin = "notre-relais"
)

// veridianRelayOriginRe lit l'annotation posée par VeridianAnnotateRelayOrigin.
var veridianRelayOriginRe = regexp.MustCompile(`\[veridian-remote-mta=(externe|notre-relais):[^\]]*\]`)

// VeridianAnnotateRelayOrigin ajoute au diagnostic l'origine d'un refus et l'hôte qui l'a émis
// (« … Relay access denied [veridian-remote-mta=externe:mx1.mail.ovh.net] »). Sans origine connue,
// ou si le diagnostic porte déjà une annotation, il est rendu tel quel.
func VeridianAnnotateRelayOrigin(diagnostic string, origin VeridianRelayOrigin, host string) string {
	if origin == VeridianRelayOriginUnknown || veridianRelayOriginRe.MatchString(diagnostic) {
		return diagnostic
	}
	if f := strings.Fields(host); len(f) > 0 {
		host = strings.TrimSuffix(strings.Trim(f[0], "[]"), ".")
	} else {
		host = "?"
	}
	return strings.TrimSpace(diagnostic) + " [veridian-remote-mta=" + string(origin) + ":" + host + "]"
}

// VeridianRelayOriginOf rend l'origine annotée dans un diagnostic (inconnue sans annotation).
func VeridianRelayOriginOf(diagnostic string) VeridianRelayOrigin {
	m := veridianRelayOriginRe.FindStringSubmatch(diagnostic)
	if m == nil {
		return VeridianRelayOriginUnknown
	}
	return VeridianRelayOrigin(m[1])
}

// VeridianIsRelayAccessDenied : le diagnostic est un refus définitif (5.7.x) « Relay access denied ».
func VeridianIsRelayAccessDenied(subtype, diagnostic string) bool {
	if !strings.Contains(strings.ToLower(diagnostic), "relay access denied") {
		return false
	}
	return dsn57xRe.MatchString(subtype) || dsn57xRe.MatchString(diagnostic)
}

// veridianClassifyRelayAccessDenied : la classe d'un refus « Relay access denied » selon son origine,
// ou nil quand la règle ne s'applique pas (autre diagnostic, ou origine inconnue).
func veridianClassifyRelayAccessDenied(subtype, diagnostic string) *BounceClassification {
	if !VeridianIsRelayAccessDenied(subtype, diagnostic) {
		return nil
	}
	var c BounceClassification
	switch VeridianRelayOriginOf(diagnostic) {
	case VeridianRelayOriginExternal:
		c = BounceClassificationHard
	case VeridianRelayOriginOurs:
		c = BounceClassificationSoftCount
	default:
		return nil
	}
	return &c
}

var dsn57xRe = regexp.MustCompile(`\b5\.7\.\d{1,3}\b`)

// VeridianOwnMTADomains : domaines de nos relais d'infrastructure, toujours « nôtres » (en plus du
// relais qui a écrit le rapport et des hôtes SMTP de l'espace).
var VeridianOwnMTADomains = []string{"veridian.site", "agences-veridian.fr", "agence-veridian.fr"}

// veridianPublicMailDomains : fournisseurs publics, que nous n'exploitons pas. Un profil peut
// envoyer par eux (smtp.mail.ovh.net, smtp.hostinger.com, smtp.gmail.com…) : leur domaine n'est
// jamais « notre relais », sinon tout refus d'un MX OVH ou Hostinger passerait pour une panne
// de notre côté (relevé des hôtes SMTP de la prod, 25/12/2026).
var veridianPublicMailDomains = map[string]bool{
	"ovh.net": true, "ovh.com": true, "ovh.ca": true, "hostinger.com": true, "hostinger.fr": true,
	"gmail.com": true, "google.com": true, "googlemail.com": true, "outlook.com": true, "office365.com": true,
	"hotmail.com": true, "microsoft.com": true, "infomaniak.com": true, "infomaniak.ch": true, "ik.me": true,
	"brevo.com": true, "sendinblue.com": true, "gandi.net": true, "ionos.fr": true, "ionos.com": true,
	"ionos.de": true, "1and1.com": true, "mailchannels.net": true, "yahoo.com": true, "orange.fr": true,
	"free.fr": true, "sfr.fr": true, "o2switch.net": true, "zoho.com": true, "zoho.eu": true,
	"protonmail.ch": true, "proton.me": true, "icloud.com": true, "apple.com": true, "mimecast.com": true,
	"amazonses.com": true, "sendgrid.net": true, "mailgun.org": true, "registrar-servers.com": true,
}

// VeridianRelayOriginFrom : qui a émis un refus, d'après le rapport de non-remise.
//   - remoteMTA (Remote-MTA, le serveur qui a répondu) vide : origine inconnue ;
//   - serveur d'un fournisseur public (veridianPublicMailDomains) : le serveur du destinataire ;
//   - même domaine que reportingMTA (Reporting-MTA, le relais qui a écrit le rapport), qu'un hôte
//     de ownHosts (relais SMTP de l'espace) ou qu'un domaine de VeridianOwnMTADomains : notre relais ;
//   - sinon : le serveur du destinataire.
func VeridianRelayOriginFrom(remoteMTA, reportingMTA string, ownHosts []string) VeridianRelayOrigin {
	remote := veridianMTADomain(remoteMTA)
	if remote == "" {
		return VeridianRelayOriginUnknown
	}
	if veridianPublicMailDomains[remote] {
		return VeridianRelayOriginExternal
	}
	own := append([]string{reportingMTA}, ownHosts...)
	own = append(own, VeridianOwnMTADomains...)
	for _, h := range own {
		if d := veridianMTADomain(h); d != "" && d == remote {
			return VeridianRelayOriginOurs
		}
	}
	return VeridianRelayOriginExternal
}

// veridianMTADomain : le domaine d'un hôte de rapport (« mx4.mail.ovh.net. (178.32.…) » → ovh.net),
// ses deux derniers libellés ; vide pour une adresse IP ou un hôte illisible.
func veridianMTADomain(host string) string {
	f := strings.Fields(strings.ToLower(host))
	if len(f) == 0 {
		return ""
	}
	h := strings.TrimSuffix(strings.Trim(f[0], "[]();,"), ".")
	if h == "" || strings.Trim(h, "0123456789.:") == "" {
		return ""
	}
	labels := strings.Split(h, ".")
	if len(labels) < 2 {
		return ""
	}
	return labels[len(labels)-2] + "." + labels[len(labels)-1]
}
