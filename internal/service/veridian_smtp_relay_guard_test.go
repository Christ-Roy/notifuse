package service

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/pkg/netguard"
)

func stubServiceRelayIPs(t *testing.T, ips ...string) {
	t.Helper()
	prev := domain.VeridianRelayIPResolver
	domain.VeridianRelayIPResolver = func(_ context.Context, host string) ([]net.IP, error) {
		if host != "smtp-relay.gmail.com" {
			return nil, errors.New("nxdomain")
		}
		out := make([]net.IP, 0, len(ips))
		for _, s := range ips {
			out = append(out, net.ParseIP(s))
		}
		return out, nil
	}
	domain.VeridianResetRelayIPCache()
	t.Cleanup(func() {
		domain.VeridianRelayIPResolver = prev
		domain.VeridianResetRelayIPCache()
	})
}

// Un réglage déjà en base qui vise le relais est refusé à la connexion, avant
// toute résolution ni ouverture de socket.
func TestVeridianSMTPRelayGuard_DialRefusesRelayName(t *testing.T) {
	stubServiceRelayIPs(t, "142.251.127.28")
	s := &domain.SMTPSettings{Host: "smtp-relay.gmail.com", Port: 587, UseTLS: true}
	err := sendRawEmailWithSettings(s, "a@veridian.site", []string{"b@example.com"}, []byte("Subject: x\r\n\r\nx"), nil)
	if err == nil || !strings.Contains(err.Error(), "smtp-relay.gmail.com") {
		t.Fatalf("refus du relais attendu, obtenu %v", err)
	}
}

// Un nom quelconque qui résout vers le relais est refusé sur l'adresse jointe.
func TestVeridianSMTPRelayGuard_ControlRefusesRelayAddress(t *testing.T) {
	stubServiceRelayIPs(t, "142.251.127.28", "2a00:1450:4001:c21::1c")
	s := &domain.SMTPSettings{Host: "mail.client-quelconque.fr", Port: 587, UseTLS: true}
	ctl := veridianSMTPDialControl(s, netguard.Allowlist{})
	for _, addr := range []string{"142.251.127.28:587", "[2a00:1450:4001:c21::1c]:25"} {
		if err := ctl("tcp", addr, nil); err == nil {
			t.Fatalf("adresse du relais %s acceptée", addr)
		}
	}
	if err := ctl("tcp", "142.251.127.109:587", nil); err != nil {
		t.Fatalf("smtp.gmail.com (autre adresse) refusé à tort : %v", err)
	}
}

// Vers une adresse publique : STARTTLS et certificat vérifié, sinon refus.
func TestVeridianSMTPRelayGuard_ControlRequiresStrictTLSToPublic(t *testing.T) {
	stubServiceRelayIPs(t, "142.251.127.28")
	cases := []struct {
		name string
		s    domain.SMTPSettings
		ok   bool
	}{
		{"tls vérifié", domain.SMTPSettings{UseTLS: true}, true},
		{"sans tls", domain.SMTPSettings{UseTLS: false}, false},
		{"tls sans vérification", domain.SMTPSettings{UseTLS: true, SkipTLSVerify: true}, false},
	}
	for _, c := range cases {
		c.s.Host = "mail.client.fr"
		err := veridianSMTPDialControl(&c.s, netguard.Allowlist{})("tcp", "203.0.114.10:587", nil)
		if (err == nil) != c.ok {
			t.Fatalf("%s : ok attendu=%v, obtenu %v", c.name, c.ok, err)
		}
	}
	// Un relais interne autorisé garde son mode (texte clair permis).
	allow := netguard.Allowlist{{IP: net.ParseIP("100.92.215.42"), Port: 587}}
	in := domain.SMTPSettings{Host: "100.92.215.42", UseTLS: false}
	if err := veridianSMTPDialControl(&in, allow)("tcp", "100.92.215.42:587", nil); err != nil {
		t.Fatalf("relais interne autorisé refusé : %v", err)
	}
}
