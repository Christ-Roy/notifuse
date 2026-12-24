package domain

// Veridian fork, fiche 115 : verrou du relais SMTP de Google Workspace (VER-307).
//
// Le relais smtp-relay.gmail.com reconnaît NOS adresses de sortie (app-01,
// ovh-prod) sans identifiant. Un espace client choisit son propre serveur SMTP,
// sans identifiant obligatoire, depuis des pods qui sortent par ces adresses :
// sans verrou, un client enverrait au nom de veridian.site par Google.
//
// Trois couches, aucune seule ne suffit :
//  1. le NOM du relais est refusé (enregistrement et connexion) ;
//  2. l'ADRESSE du relais est refusée (IP littérale à l'enregistrement, IP
//     résolue à la connexion) : un nom quelconque qui pointe vers le relais ;
//  3. TLS strict avec vérification du nom vers toute adresse publique : le
//     certificat du relais ne couvre que smtp-relay.gmail.com, donc tout autre
//     nom qui y mène échoue à la poignée de main, avant MAIL FROM.

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// veridianGoogleRelayHosts : noms du relais SMTP de Google Workspace.
var veridianGoogleRelayHosts = []string{
	"smtp-relay.gmail.com",
	"smtp-relay.google.com",
	"smtp-relay.googlemail.com",
}

// VeridianNormalizeSMTPHost met un hôte saisi sous sa forme comparable :
// minuscules, sans espaces, sans crochets IPv6, sans point final.
func VeridianNormalizeSMTPHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	return strings.TrimRight(h, ".")
}

// VeridianIsGoogleRelayHost indique si host désigne le relais SMTP de Google
// (le nom lui-même ou un sous-domaine).
func VeridianIsGoogleRelayHost(host string) bool {
	h := VeridianNormalizeSMTPHost(host)
	for _, r := range veridianGoogleRelayHosts {
		if h == r || strings.HasSuffix(h, "."+r) {
			return true
		}
	}
	return false
}

// VeridianRelayIPResolver résout un nom du relais. Variable pour les tests
// seulement ; la production garde le résolveur système.
var VeridianRelayIPResolver = func(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

const veridianRelayIPsTTL = 10 * time.Minute

var veridianRelayIPCache struct {
	mu  sync.Mutex
	ips []net.IP
	at  time.Time
}

// VeridianResetRelayIPCache vide le cache (tests).
func VeridianResetRelayIPCache() {
	veridianRelayIPCache.mu.Lock()
	veridianRelayIPCache.ips, veridianRelayIPCache.at = nil, time.Time{}
	veridianRelayIPCache.mu.Unlock()
}

// VeridianGoogleRelayIPs donne les adresses actuelles du relais (cache de
// 10 min). Une résolution en échec garde les adresses déjà connues : la couche
// 3 (TLS strict) tient le verrou même sans elles.
func VeridianGoogleRelayIPs() []net.IP {
	c := &veridianRelayIPCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < veridianRelayIPsTTL {
		return c.ips
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var fresh []net.IP
	ok := false
	for _, h := range veridianGoogleRelayHosts {
		ips, err := VeridianRelayIPResolver(ctx, h)
		if err == nil {
			ok = true
			fresh = append(fresh, ips...)
		}
	}
	if ok {
		c.ips = fresh
	}
	c.at = time.Now()
	return c.ips
}

// VeridianIsGoogleRelayIP indique si ip est une adresse actuelle du relais.
func VeridianIsGoogleRelayIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, r := range VeridianGoogleRelayIPs() {
		if r.Equal(ip) {
			return true
		}
	}
	return false
}

// VeridianErrGoogleRelay est le refus lisible renvoyé au client.
const VeridianErrGoogleRelay = "le relais SMTP de Google Workspace (smtp-relay.gmail.com) est réservé à l'infrastructure Veridian : utilisez smtp.gmail.com avec un mot de passe d'application, ou connectez Gmail par le Hub"

// veridianValidateSMTPDestination est le contrôle À L'ENREGISTREMENT. La
// connexion refait les mêmes contrôles sur l'adresse résolue
// (service.veridianDialSMTP).
func veridianValidateSMTPDestination(s *SMTPSettings) error {
	if VeridianIsGoogleRelayHost(s.Host) {
		return fmt.Errorf("SMTP configuration: %s", VeridianErrGoogleRelay)
	}
	if ip := net.ParseIP(VeridianNormalizeSMTPHost(s.Host)); ip != nil && VeridianIsGoogleRelayIP(ip) {
		return fmt.Errorf("SMTP configuration: %s", VeridianErrGoogleRelay)
	}
	if !s.UseTLS && !veridianIsPrivateSMTPHost(VeridianNormalizeSMTPHost(s.Host)) {
		return fmt.Errorf("SMTP configuration: TLS (STARTTLS) est obligatoire vers un serveur public (%q) : activez use_tls", s.Host)
	}
	return nil
}
