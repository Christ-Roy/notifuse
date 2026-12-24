package domain

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
)

// stubRelayIPs remplace la résolution du relais par des adresses connues.
func stubRelayIPs(t *testing.T, ips ...string) {
	t.Helper()
	prev := VeridianRelayIPResolver
	VeridianRelayIPResolver = func(_ context.Context, host string) ([]net.IP, error) {
		if host != "smtp-relay.gmail.com" {
			return nil, errors.New("nxdomain")
		}
		out := make([]net.IP, 0, len(ips))
		for _, s := range ips {
			out = append(out, net.ParseIP(s))
		}
		return out, nil
	}
	VeridianResetRelayIPCache()
	t.Cleanup(func() {
		VeridianRelayIPResolver = prev
		VeridianResetRelayIPCache()
	})
}

func TestVeridianSMTPRelayGuard_RefusesGoogleRelayName(t *testing.T) {
	stubRelayIPs(t, "142.251.127.28")
	for _, host := range []string{
		"smtp-relay.gmail.com", "SMTP-RELAY.GMAIL.COM", " smtp-relay.gmail.com. ",
		"smtp-relay.google.com", "eu.smtp-relay.gmail.com",
	} {
		s := &SMTPSettings{Host: host, Port: 587, UseTLS: true}
		err := s.Validate("passphrase-de-test-32-caracteres!")
		if err == nil || !strings.Contains(err.Error(), "smtp-relay.gmail.com") {
			t.Fatalf("host %q : refus attendu, obtenu %v", host, err)
		}
	}
}

func TestVeridianSMTPRelayGuard_RefusesRelayIPLiteral(t *testing.T) {
	stubRelayIPs(t, "142.251.127.28", "2a00:1450:4001:c21::1c")
	for _, host := range []string{"142.251.127.28", "[2a00:1450:4001:c21::1c]"} {
		s := &SMTPSettings{Host: host, Port: 25, UseTLS: true}
		if err := s.Validate("passphrase-de-test-32-caracteres!"); err == nil {
			t.Fatalf("IP du relais %q acceptée à l'enregistrement", host)
		}
	}
}

func TestVeridianSMTPRelayGuard_RequiresTLSToPublicServer(t *testing.T) {
	stubRelayIPs(t, "142.251.127.28")
	s := &SMTPSettings{Host: "142.251.127.109", Port: 587, UseTLS: false}
	err := s.Validate("passphrase-de-test-32-caracteres!")
	if err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("serveur public sans TLS : refus attendu, obtenu %v", err)
	}
}

func TestVeridianSMTPRelayGuard_KeepsLegitimateSettings(t *testing.T) {
	stubRelayIPs(t, "142.251.127.28")
	for _, s := range []*SMTPSettings{
		{Host: "smtp.gmail.com", Port: 587, UseTLS: true, Username: "u", Password: "p"},
		{Host: "142.251.127.109", Port: 587, UseTLS: true},
		{Host: "smtp-sink", Port: 25, UseTLS: false}, // nom interne (service du cluster)
	} {
		if err := s.Validate("passphrase-de-test-32-caracteres!"); err != nil {
			t.Fatalf("réglage légitime %q refusé : %v", s.Host, err)
		}
	}
}

func TestVeridianNormalizeSMTPHost(t *testing.T) {
	for in, want := range map[string]string{
		" SMTP-Relay.Gmail.COM. ": "smtp-relay.gmail.com",
		"[2a00:1450::1c]":         "2a00:1450::1c",
		"smtp.gmail.com":          "smtp.gmail.com",
	} {
		if got := VeridianNormalizeSMTPHost(in); got != want {
			t.Fatalf("%q : %q attendu, obtenu %q", in, want, got)
		}
	}
	if VeridianIsGoogleRelayHost("smtp.gmail.com") || VeridianIsGoogleRelayHost("notsmtp-relay.gmail.com") {
		t.Fatal("un nom voisin du relais est pris pour le relais")
	}
}

// Le cache évite une résolution par connexion, et une résolution en échec
// garde les adresses déjà connues (le verrou ne s'ouvre pas sur une panne DNS).
func TestVeridianGoogleRelayIPs_CacheKeepsKnownOnFailure(t *testing.T) {
	calls, fail := 0, false
	prev := VeridianRelayIPResolver
	VeridianRelayIPResolver = func(_ context.Context, host string) ([]net.IP, error) {
		calls++
		if fail || host != "smtp-relay.gmail.com" {
			return nil, errors.New("panne dns")
		}
		return []net.IP{net.ParseIP("142.251.127.28")}, nil
	}
	VeridianResetRelayIPCache()
	t.Cleanup(func() { VeridianRelayIPResolver = prev; VeridianResetRelayIPCache() })

	if !VeridianIsGoogleRelayIP(net.ParseIP("142.251.127.28")) {
		t.Fatal("adresse du relais non reconnue")
	}
	first := calls
	VeridianGoogleRelayIPs()
	if calls != first {
		t.Fatalf("résolution refaite dans la fenêtre du cache (%d puis %d appels)", first, calls)
	}
	fail = true
	veridianRelayIPCache.mu.Lock()
	veridianRelayIPCache.at = veridianRelayIPCache.at.Add(-2 * veridianRelayIPsTTL)
	veridianRelayIPCache.mu.Unlock()
	if !VeridianIsGoogleRelayIP(net.ParseIP("142.251.127.28")) {
		t.Fatal("une panne DNS a vidé les adresses connues du relais")
	}
	if VeridianIsGoogleRelayIP(nil) {
		t.Fatal("nil reconnu comme relais")
	}
}
