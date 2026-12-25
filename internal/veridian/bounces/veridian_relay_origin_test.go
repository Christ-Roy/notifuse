package bounces

import (
	"context"
	"strings"
	"testing"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/veridian/mailbox"
	"github.com/Notifuse/notifuse/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recLogger garde les lignes d'erreur et leurs champs.
type recLogger struct {
	fields map[string]interface{}
	errors *[]map[string]interface{}
}

func newRecLogger() *recLogger { return &recLogger{errors: &[]map[string]interface{}{}} }

func (l *recLogger) Debug(string) {}
func (l *recLogger) Info(string)  {}
func (l *recLogger) Warn(string)  {}
func (l *recLogger) Fatal(string) {}
func (l *recLogger) Error(msg string) {
	f := map[string]interface{}{"msg": msg}
	for k, v := range l.fields {
		f[k] = v
	}
	*l.errors = append(*l.errors, f)
}
func (l *recLogger) WithField(k string, v interface{}) logger.Logger {
	return l.WithFields(map[string]interface{}{k: v})
}
func (l *recLogger) WithFields(fs map[string]interface{}) logger.Logger {
	n := &recLogger{fields: map[string]interface{}{}, errors: l.errors}
	for k, v := range l.fields {
		n.fields[k] = v
	}
	for k, v := range fs {
		n.fields[k] = v
	}
	return n
}

// relayWorkspaces : un espace dont le profil SMTP passe par notre relais smtp.messagerie-nord-776.fr.
type relayWorkspaces struct{ domain.WorkspaceRepository }

func (relayWorkspaces) GetByID(_ context.Context, id string) (*domain.Workspace, error) {
	return &domain.Workspace{ID: id, Integrations: []domain.Integration{
		{ID: "smtp-a", Type: domain.IntegrationTypeEmail, EmailProvider: domain.EmailProvider{Kind: domain.EmailProviderKindSMTP,
			SMTP: &domain.SMTPSettings{Host: "smtp.messagerie-nord-776.fr"}}},
		{ID: "smtp-ovh", Type: domain.IntegrationTypeEmail, EmailProvider: domain.EmailProvider{Kind: domain.EmailProviderKindSMTP,
			SMTP: &domain.SMTPSettings{Host: "smtp.mail.ovh.net"}}},
	}}, nil
}

func relayBounce(remote string) mailbox.Bounce {
	return mailbox.Bounce{ProfileID: "smtp-a", SentMessageID: "ws_1", Recipient: "contact@client.fr", Code: "5.7.1",
		Diagnostic: "smtp; 554 5.7.1 <contact@client.fr>: Relay access denied", Severity: "hard",
		RemoteMTA: remote, ReportingMTA: "smtp.messagerie-nord-776.fr"}
}

func newRelayApplier() (*Applier, *fakeWebhooks, *fakeAutomations, *recLogger) {
	a, wh, au := newApplier()
	a.Workspaces = relayWorkspaces{}
	log := newRecLogger()
	a.Log = log
	return a, wh, au, log
}

// Le serveur du destinataire refuse : adresse morte, le contact sort de ses séquences, aucune alerte.
func TestApply_RelayDeniedByRecipientServerIsHard(t *testing.T) {
	a, wh, _, log := newRelayApplier()
	out, err := a.Apply(context.Background(), "ws", relayBounce("mx1.mail.ovh.net"))
	require.NoError(t, err)
	assert.Equal(t, domain.BounceClassificationHard, out.Class)
	assert.Equal(t, "smtp; 554 5.7.1 <contact@client.fr>: Relay access denied [veridian-remote-mta=externe:mx1.mail.ovh.net]",
		wh.got[0].DiagnosticCode, "la chaîne reçoit l'origine")
	assert.Equal(t, domain.BounceClassificationHard, domain.ClassifyBounce(domain.BounceInput{Provider: domain.EmailProviderKindSMTP,
		Type: "Bounce", Subtype: wh.got[0].BounceCategory, Diagnostic: wh.got[0].DiagnosticCode}), "et la classe autant que l'applicateur")
	assert.Empty(t, *log.errors)
}

// Essai rouge (infra, 25/12/2026) : le même texte émis par NOTRE relais reste un échec temporaire,
// personne ne sort de ses séquences, et une alerte part.
func TestApply_RelayDeniedByOurRelayStaysTemporaryAndAlerts(t *testing.T) {
	for _, remote := range []string{"smtp.messagerie-nord-776.fr.", "relay.veridian.site"} {
		a, wh, au, log := newRelayApplier()
		out, err := a.Apply(context.Background(), "ws", relayBounce(remote))
		require.NoError(t, err)
		assert.Equal(t, domain.BounceClassificationSoftCount, out.Class, remote)
		assert.Zero(t, out.Exited, remote)
		assert.Empty(t, au.updated, remote)
		assert.Equal(t, domain.BounceClassificationSoftCount, domain.ClassifyBounce(domain.BounceInput{Provider: domain.EmailProviderKindSMTP,
			Type: "Bounce", Subtype: wh.got[0].BounceCategory, Diagnostic: wh.got[0].DiagnosticCode}), "la chaîne ne bannit pas")
		require.Len(t, *log.errors, 1, remote)
		e := (*log.errors)[0]
		assert.True(t, strings.HasPrefix(e["msg"].(string), RelayDeniedByOurRelayLog), "ligne relevée par l'alerte")
		assert.Equal(t, "ws", e["workspace_id"])
		assert.Equal(t, remote, e["remote_mta"])
		assert.Equal(t, "client.fr", e["recipient_domain"], "le domaine, jamais l'adresse")
		_, hasRecipient := e["recipient"]
		assert.False(t, hasRecipient)
	}
}

// Un profil qui envoie par un fournisseur public (smtp.mail.ovh.net) ne fait pas d'OVH « notre relais ».
func TestApply_PublicProviderProfileIsNotOurRelay(t *testing.T) {
	a, _, _, log := newRelayApplier()
	b := relayBounce("mx4.mail.ovh.net")
	b.ProfileID, b.ReportingMTA = "smtp-ovh", "mo558.mail-out.ovh.net"
	out, err := a.Apply(context.Background(), "ws", b)
	require.NoError(t, err)
	assert.Equal(t, domain.BounceClassificationHard, out.Class)
	assert.Empty(t, *log.errors)
}

// Sans Remote-MTA, origine inconnue : refus de politique (le contact reste dans ses listes), pas de ban.
func TestApply_RelayDeniedUnknownOriginIsPolicy(t *testing.T) {
	a, wh, _, log := newRelayApplier()
	out, err := a.Apply(context.Background(), "ws", relayBounce(""))
	require.NoError(t, err)
	assert.Equal(t, domain.BounceClassificationPolicyRefusal, out.Class)
	assert.Equal(t, "smtp; 554 5.7.1 <contact@client.fr>: Relay access denied", wh.got[0].DiagnosticCode, "rien d'annoté")
	assert.Empty(t, *log.errors)
}
