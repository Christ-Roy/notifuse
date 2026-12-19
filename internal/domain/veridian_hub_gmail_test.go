package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVeridianReplyAddress(t *testing.T) {
	assert.Equal(t, "9f1c2a3b@reponses.veridian.site", VeridianReplyAddress(" 9F1C-2A3B ", " Reponses.Veridian.Site "))
	assert.Equal(t, "", VeridianReplyAddress("", "reponses.veridian.site"), "sans profil : aucune adresse")
	assert.Equal(t, "", VeridianReplyAddress("abc", ""), "domaine de réponse éteint : aucune adresse")
}

func TestVeridianIsHubGmailProfile(t *testing.T) {
	hub := &EmailProvider{Kind: EmailProviderKindSMTP, SMTP: &SMTPSettings{Host: VeridianHubGmailHost + ".", VeridianHubUserID: "u", VeridianHubMailAccountID: "a"}}
	assert.True(t, hub.VeridianIsHubGmailProfile())
	assert.Equal(t, "u", hub.VeridianHubUser())
	assert.Equal(t, "a", hub.VeridianHubAccount())
	assert.True(t, hub.VeridianIsGmailProfile(), "un Gmail relié au Hub reste un profil Gmail : ses plafonds s'appliquent")

	for _, p := range []*EmailProvider{nil, {Kind: EmailProviderKindSES}, {Kind: EmailProviderKindSMTP},
		{Kind: EmailProviderKindSMTP, SMTP: &SMTPSettings{Host: "smtp.gmail.com"}}} {
		assert.False(t, p.VeridianIsHubGmailProfile())
		assert.Equal(t, "", p.VeridianHubUser())
		assert.Equal(t, "", p.VeridianHubAccount())
	}
}

func TestVeridianGmailAccountTypeFromHub(t *testing.T) {
	assert.Equal(t, "workspace", VeridianHubGmailAccount{Type: "Workspace"}.VeridianGmailAccountTypeFromHub())
	assert.Equal(t, "personal", VeridianHubGmailAccount{Type: "gratuit"}.VeridianGmailAccountTypeFromHub())
	assert.Equal(t, "personal", VeridianHubGmailAccount{}.VeridianGmailAccountTypeFromHub(), "inconnu : le plafond le plus prudent")
}

// La partie locale désigne un seul profil de la plateforme : l'id sans tirets, en minuscules, stable d'un appel à l'autre
// (le MX la recalcule à la réception, elle doit tomber juste).
func TestVeridianReplyLocalPart(t *testing.T) {
	id := "9F1C2A3B-0000-4000-8000-000000000001"
	assert.Equal(t, "9f1c2a3b000040008000000000000001", VeridianReplyLocalPart(id))
	assert.Equal(t, VeridianReplyLocalPart(id), VeridianReplyLocalPart(" "+id+" "), "espaces ignorés : même adresse")
	assert.NotEqual(t, VeridianReplyLocalPart(id), VeridianReplyLocalPart("9F1C2A3B-0000-4000-8000-000000000002"))
	assert.Equal(t, "", VeridianReplyLocalPart(""))
}

// La personne qui a relié la boîte : seule elle peut la déconnecter. Jamais lue d'un profil qui n'a pas de SMTP.
func TestVeridianHubUser(t *testing.T) {
	assert.Equal(t, "hub-1", (&EmailProvider{SMTP: &SMTPSettings{VeridianHubUserID: "hub-1"}}).VeridianHubUser())
	assert.Equal(t, "", (&EmailProvider{}).VeridianHubUser())
	var nul *EmailProvider
	assert.Equal(t, "", nul.VeridianHubUser())
}

// La boîte reliée au Hub : c'est elle que le Hub reçoit pour envoyer et pour déconnecter.
func TestVeridianHubAccount(t *testing.T) {
	assert.Equal(t, "acc1", (&EmailProvider{SMTP: &SMTPSettings{VeridianHubMailAccountID: "acc1"}}).VeridianHubAccount())
	assert.Equal(t, "", (&EmailProvider{}).VeridianHubAccount())
	var nul *EmailProvider
	assert.Equal(t, "", nul.VeridianHubAccount())
}
