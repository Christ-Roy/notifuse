package mailbox

import (
	"testing"

	"github.com/Notifuse/notifuse/internal/domain"
)

// VER-297 : une réponse adressée à <profil>+<envoi>@domaine de réponse se rattache à CET envoi, même si son
// In-Reply-To cite le Message-ID réécrit par Gmail. Domaine éteint ou adresse ordinaire : rien n'est inventé.
func TestReplyTokenSentRefs(t *testing.T) {
	domain.SetVeridianReplyDomain("reponses.veridian.site")
	t.Cleanup(func() { domain.SetVeridianReplyDomain("") })
	uuid := "1b2c3d4e-0000-4000-8000-00000000abcd"
	got := ReplyTokenSentRefs("robertbrunon", []string{
		"Robert <f13750fc807a+" + uuid + "@reponses.veridian.site>",
		"autre@client.fr",
		"f13750fc807a4ff39365d414db051d19@reponses.veridian.site", // ancienne forme sans jeton
	})
	if len(got) != 1 || got[0] != "robertbrunon_"+uuid {
		t.Fatalf("attendu l'envoi robertbrunon_%s, obtenu %v", uuid, got)
	}
	domain.SetVeridianReplyDomain("")
	if got := ReplyTokenSentRefs("robertbrunon", []string{"f13750fc807a+" + uuid + "@reponses.veridian.site"}); len(got) != 0 {
		t.Fatalf("domaine de réponse éteint : rien, obtenu %v", got)
	}
}
