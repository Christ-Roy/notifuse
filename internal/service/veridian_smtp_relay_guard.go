package service

// Veridian fork, fiche 115 : verrou du relais SMTP de Google Workspace, côté
// CONNEXION. L'enregistrement est tranché par domain.SMTPSettings.Validate ;
// ici on retranche sur l'adresse réellement jointe (pas de rebinding entre les
// deux) : un réglage ancien ou un nom qui change de cible est refusé aussi.

import (
	"fmt"
	"net"
	"syscall"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/pkg/netguard"
)

// veridianDialSMTP ouvre la connexion TCP vers le serveur SMTP d'un espace.
func veridianDialSMTP(settings *domain.SMTPSettings, addr string) (net.Conn, error) {
	if domain.VeridianIsGoogleRelayHost(settings.Host) {
		return nil, fmt.Errorf("refusing to connect to %s: %s", settings.Host, domain.VeridianErrGoogleRelay)
	}
	d := &net.Dialer{Timeout: getSMTPDialTimeout()}
	d.Control = veridianSMTPDialControl(settings, smtpDialAllowlist())
	return d.Dial("tcp", addr)
}

// veridianSMTPDialControl tranche CHAQUE adresse tentée, après résolution :
// garde réseau partagée, puis adresse du relais Google, puis TLS strict
// (STARTTLS et certificat vérifié) obligatoire vers toute adresse publique.
func veridianSMTPDialControl(settings *domain.SMTPSettings, allow netguard.Allowlist) func(network, address string, c syscall.RawConn) error {
	base := netguard.Control(allow)
	return func(network, address string, c syscall.RawConn) error {
		if err := base(network, address, c); err != nil {
			return err
		}
		h, _, err := net.SplitHostPort(address)
		if err != nil {
			return fmt.Errorf("invalid dial address %q: %w", address, err)
		}
		ip := net.ParseIP(h)
		if domain.VeridianIsGoogleRelayIP(ip) {
			return fmt.Errorf("refusing to connect to %s: %s", address, domain.VeridianErrGoogleRelay)
		}
		// Une adresse interne n'arrive ici que si elle est dans la liste
		// d'exceptions (nos relais) : elle garde son mode. Une adresse publique
		// exige TLS vérifié : c'est ce qui ferme tout nom pointé vers le relais.
		if !netguard.IsBlockedIP(ip) && (!settings.UseTLS || settings.SkipTLSVerify) {
			return fmt.Errorf("refusing to connect to %s: STARTTLS with certificate verification is required for a public SMTP server", address)
		}
		return nil
	}
}
