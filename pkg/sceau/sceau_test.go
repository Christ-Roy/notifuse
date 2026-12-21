package sceau

import (
	"testing"
	"time"
)

func TestLienSigneEtFalsifie(t *testing.T) {
	Poser("secret-a")
	t.Cleanup(func() { Poser("") })
	s := SignerLien("jeton")
	if s == "" || !VerifierLien("jeton", s) {
		t.Fatal("un lien scellé doit se vérifier")
	}
	if VerifierLien("jeton2", s) || VerifierLien("jeton", "") || VerifierLien("jeton", autreDernier(s)) {
		t.Fatal("un sceau qui ne correspond pas doit être refusé")
	}
	Poser("secret-b")
	if VerifierLien("jeton", s) {
		t.Fatal("un sceau d'une autre clé doit être refusé")
	}
}

func TestSansCleRienNePasse(t *testing.T) {
	Poser("")
	if SignerLien("x") != "" || VerifierLien("x", "abc") {
		t.Fatal("sans clé : aucun sceau, aucune vérification")
	}
	if SignerTache("POST", "/api/cron", nil, time.Now()) != "" || VerifierTache("1.ab", "POST", "/api/cron", nil, time.Now()) {
		t.Fatal("sans clé : aucune signature de tâche")
	}
}

func TestTacheSigneeFenetreEtCorps(t *testing.T) {
	Poser("secret-a")
	t.Cleanup(func() { Poser("") })
	now := time.Now()
	body := []byte(`{"workspace_id":"w","id":"t"}`)
	v := SignerTache("POST", "/api/tasks.execute", body, now)
	if !VerifierTache(v, "POST", "/api/tasks.execute", body, now) {
		t.Fatal("signature valide refusée")
	}
	cas := map[string]bool{
		"corps modifié":  VerifierTache(v, "POST", "/api/tasks.execute", []byte(`{"workspace_id":"w","id":"u"}`), now),
		"autre route":    VerifierTache(v, "POST", "/api/cron", body, now),
		"autre méthode":  VerifierTache(v, "GET", "/api/tasks.execute", body, now),
		"trop vieille":   VerifierTache(v, "POST", "/api/tasks.execute", body, now.Add(Fenetre+time.Second)),
		"du futur":       VerifierTache(v, "POST", "/api/tasks.execute", body, now.Add(-Fenetre-time.Second)),
		"vide":           VerifierTache("", "POST", "/api/tasks.execute", body, now),
		"illisible":      VerifierTache("abc", "POST", "/api/tasks.execute", body, now),
		"hex non valide": VerifierTache("1.zz", "POST", "/api/tasks.execute", body, now),
	}
	for nom, ok := range cas {
		if ok {
			t.Errorf("%s : acceptée à tort", nom)
		}
	}
}

// autreDernier change le dernier caractère du sceau, quel qu'il soit.
func autreDernier(s string) string {
	if s[len(s)-1] == 'A' {
		return s[:len(s)-1] + "B"
	}
	return s[:len(s)-1] + "A"
}
