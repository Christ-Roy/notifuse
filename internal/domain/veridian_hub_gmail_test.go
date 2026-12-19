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

// L'adresse de réponse d'un envoi porte son UUID nu ; la partie locale tient dans les 64 caractères permis.
func TestVeridianReplyAddressFor(t *testing.T) {
	a := VeridianReplyAddressFor("F13750FC-807A-4FF3-9365-D414DB051D19", "robertbrunon_1b2c3d4e-0000-4000-8000-00000000abcd", "reponses.veridian.site")
	assert.Equal(t, "f13750fc807a+1b2c3d4e-0000-4000-8000-00000000abcd@reponses.veridian.site", a)
	local := a[:len(a)-len("@reponses.veridian.site")]
	assert.LessOrEqual(t, len(local), 64)
	assert.Equal(t, "f13750fc807a4ff39365d414db051d19@reponses.veridian.site",
		VeridianReplyAddressFor("F13750FC-807A-4FF3-9365-D414DB051D19", "", "reponses.veridian.site"), "sans envoi : l'adresse du profil")
	assert.Equal(t, "f13750fc807a4ff39365d414db051d19@reponses.veridian.site",
		VeridianReplyAddressFor("F13750FC-807A-4FF3-9365-D414DB051D19", "id avec espace", "reponses.veridian.site"), "jeton illisible : jamais injecté")
	assert.Equal(t, "", VeridianReplyAddressFor("abc", "x", ""))
}

func TestVeridianParseReplyAddress(t *testing.T) {
	p, tok, ok := VeridianParseReplyAddress("<f13750fc807a+1B2C-abc@Reponses.Veridian.Site>", "reponses.veridian.site")
	assert.True(t, ok)
	assert.Equal(t, "f13750fc807a", p)
	assert.Equal(t, "1B2C-abc", tok, "la casse de l'envoi est gardée")
	p, tok, ok = VeridianParseReplyAddress("f13750fc807a4ff39365d414db051d19@reponses.veridian.site", "reponses.veridian.site")
	assert.True(t, ok)
	assert.Equal(t, "", tok)
	assert.Equal(t, "f13750fc807a4ff39365d414db051d19", p)
	_, _, ok = VeridianParseReplyAddress("x+y@ailleurs.fr", "reponses.veridian.site")
	assert.False(t, ok)
	_, tok, _ = VeridianParseReplyAddress("p+a/b@reponses.veridian.site", "reponses.veridian.site")
	assert.Equal(t, "", tok, "jeton hors alphabet : ignoré")
}

func TestVeridianReplyTokensIn(t *testing.T) {
	SetVeridianReplyDomain("reponses.veridian.site")
	t.Cleanup(func() { SetVeridianReplyDomain("") })
	got := VeridianReplyTokensIn([]string{"A <p1+tok1@reponses.veridian.site>", "b@client.fr", "p2@reponses.veridian.site", "p3+tok3@reponses.veridian.site"})
	assert.Equal(t, []string{"tok1", "tok3"}, got)
}

func TestSetVeridianReplyDomain(t *testing.T) {
	SetVeridianReplyDomain(" Reponses.Veridian.Site ")
	t.Cleanup(func() { SetVeridianReplyDomain("") })
	assert.Equal(t, "reponses.veridian.site", VeridianReplyDomain())
}

func TestVeridianReplyDomain(t *testing.T) {
	SetVeridianReplyDomain("")
	assert.Equal(t, "", VeridianReplyDomain(), "éteint par défaut")
	assert.Nil(t, VeridianReplyTokensIn([]string{"p+t@reponses.veridian.site"}), "éteint : aucun jeton lu")
}
