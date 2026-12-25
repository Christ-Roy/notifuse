package queue

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Portée de la porte 117 (infra, 25/12/2026, condition avant l'allumage en production) : elle ne retient QUE les
// séquences et campagnes commerciales. Les mails transactionnels de l'espace (formulaires, factures, connexions,
// alertes) partent sans verdict.

// Dans la file, seules les sources séquence (automation) et campagne (broadcast) sont lues par la porte. Toute autre
// source, connue ou à venir, passe sans interroger la source de vérification.
func TestVeridianVerificationGate_OnlyCommercialSourcesAreHeld(t *testing.T) {
	env := newFMEnv(t)
	f := &fakeVerification{applies: true, d: VeridianVerificationDecision{Reason: domain.VeridianReasonVerificationMissing}}
	SetVeridianVerificationChecker(f)
	t.Cleanup(func() { SetVeridianVerificationChecker(nil) })
	ws := &domain.Workspace{ID: "ws-1"}

	for _, src := range []domain.EmailQueueSourceType{domain.EmailQueueSourceMail, "", "transactional", "notification"} {
		assert.True(t, env.worker.veridianVerificationGate(ws, vgEntry(src)), "source %q", src)
	}
	assert.Empty(t, f.asked, "aucune source non commerciale n'interroge la vérification")
	assert.True(t, veridianRelayIsCommercial(vgEntry(domain.EmailQueueSourceAutomation)))
	assert.True(t, veridianRelayIsCommercial(vgEntry(domain.EmailQueueSourceBroadcast)))
	assert.False(t, veridianRelayIsCommercial(vgEntry(domain.EmailQueueSourceMail)))
}

// Un transactionnel (API transactional.send, formulaires, factures, alertes) ne passe JAMAIS par la file d'envoi : il
// part par EmailService.SendEmailForTemplate, directement chez le fournisseur. La porte n'est appelée que par le
// pipeline du worker de la file. Si quelqu'un branche un jour le transactionnel sur la file, ou la porte ailleurs,
// cet essai tombe et la question de la portée se repose.
func TestVeridianVerificationGate_TransactionalNeverReachesIt(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		require.NoError(t, err, p)
		return string(b)
	}
	queueRef := regexp.MustCompile(`(?i)emailqueue|email_queue|\.Enqueue\(`)
	for _, p := range []string{"../transactional_service.go", "../email_service.go"} {
		assert.False(t, queueRef.MatchString(read(p)), "%s ne doit pas passer par la file d'envoi", p)
	}

	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	callers := []string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		if strings.Contains(read(f), "w.veridianVerificationGate(") {
			callers = append(callers, f)
		}
	}
	assert.Equal(t, []string{"veridian_send_pipeline.go"}, callers, "la porte n'est appelée que par le pipeline de la file")

	all, err := filepath.Glob("../../../internal/*/*.go")
	require.NoError(t, err)
	more, _ := filepath.Glob("../../../internal/*/*/*.go")
	for _, f := range append(all, more...) {
		if strings.HasSuffix(f, "_test.go") || strings.Contains(f, "/service/queue/") {
			continue
		}
		assert.NotContains(t, read(f), "veridianVerificationGate(", "%s : la porte appelée hors de la file", f)
	}
}
