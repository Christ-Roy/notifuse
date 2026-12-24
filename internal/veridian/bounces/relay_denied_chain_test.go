package bounces

import (
	"testing"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/veridian/mailbox"
)

// Chaîne entière (25/12/2026, fiche 118) : un rapport Postfix RÉEL « 554 5.7.1 <adresse longue>: Relay access denied », au
// Diagnostic-Code replié sur deux lignes, est lu par la boîte unifiée puis classé par la chaîne des rebonds : rejet
// DÉFINITIF (adresse morte, VER-220), donc contact bloqué, et non refus de politique. Cas de blogsanimauxj0 (8 sur 15).
const relayDeniedFoldedNDR = "From: MAILER-DAEMON@relais.agences-veridian.fr (Mail Delivery System)\r\n" +
	"To: bounce@agences-veridian.fr\r\n" +
	"Subject: Undelivered Mail Returned to Sender\r\n" +
	"Message-ID: <ndr-1@relais.agences-veridian.fr>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/report; report-type=delivery-status;\r\n" +
	"\tboundary=\"RAD1\"\r\n" +
	"\r\n" +
	"--RAD1\r\n" +
	"Content-Type: text/plain; charset=us-ascii\r\n" +
	"\r\n" +
	"This is the mail system at host relais.agences-veridian.fr.\r\n" +
	"\r\n" +
	"--RAD1\r\n" +
	"Content-Type: message/delivery-status\r\n" +
	"\r\n" +
	"Reporting-MTA: dns; relais.agences-veridian.fr\r\n" +
	"\r\n" +
	"Final-Recipient: rfc822; contact.redaction@association-protection-animaux-du-sud.fr\r\n" +
	"Action: failed\r\n" +
	"Status: 5.7.1\r\n" +
	"Remote-MTA: dns; mx.association-protection-animaux-du-sud.fr\r\n" +
	"Diagnostic-Code: smtp; 554 5.7.1\r\n" +
	"    <contact.redaction@association-protection-animaux-du-sud.fr>: Relay access\r\n" +
	"    denied\r\n" +
	"\r\n" +
	"--RAD1--\r\n"

func TestRelayAccessDenied_FoldedRealDSN_IsDefinitiveReject(t *testing.T) {
	raw := []byte(relayDeniedFoldedNDR)
	p, err := mailbox.ParseRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	v := mailbox.Classify(p, raw, false)
	if v.Kind != mailbox.KindBounceHard || v.DSN == nil {
		t.Fatalf("rebond dur attendu : %+v", v)
	}
	if v.Recipient != "contact.redaction@association-protection-animaux-du-sud.fr" {
		t.Fatalf("adresse en échec : %q", v.Recipient)
	}
	if got := Classify(v.DSN.Code, v.DSN.Diagnostic); got != domain.BounceClassificationHard {
		t.Fatalf("classement %v (diagnostic lu : %q) : un « Relay access denied » est une adresse morte", got, v.DSN.Diagnostic)
	}
	if lbl := domain.VeridianBounceTypeLabel(domain.BounceClassificationHard); lbl != domain.VeridianBounceTypeHard {
		t.Fatalf("libellé %q", lbl)
	}
}
