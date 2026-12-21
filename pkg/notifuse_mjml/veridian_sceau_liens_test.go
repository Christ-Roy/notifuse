package notifuse_mjml

import (
	"net/url"
	"strings"
	"testing"

	"github.com/Notifuse/notifuse/pkg/sceau"
)

// Un lien de suivi produit par Mail porte son sceau (fiche 113) ; sans clé, il sort tel que l'amont le produisait.
func TestLienDeSuiviScelle(t *testing.T) {
	sceau.Poser("secret-test")
	t.Cleanup(func() { sceau.Poser("") })
	lien := GenerateEmailRedirectionEndpoint("ws1", "msg1", "https://mail.exemple", "https://client.fr/offre?utm=1", 1700000000)
	u, err := url.Parse(lien)
	if err != nil || !strings.HasPrefix(u.Path, "/r/") {
		t.Fatalf("lien inattendu : %s", lien)
	}
	tok := strings.TrimPrefix(u.Path, "/r/")
	if !sceau.VerifierLien(tok, u.Query().Get(sceau.ParamLien)) {
		t.Fatalf("le lien doit porter le sceau de son jeton : %s", lien)
	}

	sceau.Poser("")
	brut := GenerateEmailRedirectionEndpoint("ws1", "msg1", "https://mail.exemple", "https://client.fr/", 1700000000)
	if strings.Contains(brut, "?s=") {
		t.Fatalf("sans clé, aucun sceau : %s", brut)
	}
}
