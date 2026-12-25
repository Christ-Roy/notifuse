package verifgate

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Cibles de la porte 117 (infra et ODH, 25/12/2026) : la recette écrit dans la table d'essai et lit la vue d'essai ; la
// production lit la vue d'envoi réelle. Ce test échoue si la recette vise la vraie table (lecture ou écriture), ou si
// la production vise la vue d'essai ou un compte d'essai.

const (
	vueProd    = "odh.address_verifications_envoi_30j"
	vueEssai   = "odh.address_verifications_envoi_30j_essais"
	tableEssai = "odh.address_verifications_essais"
)

func envDe(t *testing.T, contenu []byte) (map[string]string, map[string]string) {
	t.Helper()
	var v struct {
		Composants map[string]struct {
			Env       map[string]any `yaml:"env"`
			EnvSecret map[string]struct {
				Secret string `yaml:"secret"`
				Cle    string `yaml:"cle"`
			} `yaml:"envSecret"`
		} `yaml:"composants"`
	}
	if err := yaml.Unmarshal(contenu, &v); err != nil {
		t.Fatalf("valeurs illisibles : %v", err)
	}
	env, sec := map[string]string{}, map[string]string{}
	for k, val := range v.Composants["notifuse"].Env {
		env[k] = fmt.Sprint(val)
	}
	for k, s := range v.Composants["notifuse"].EnvSecret {
		sec[k] = s.Secret + "/" + s.Cle
	}
	return env, sec
}

// ciblesProd : la production lit la vue d'envoi réelle (défaut, ou explicite) avec adresses_ro, jamais un objet d'essai.
func ciblesProd(env, sec map[string]string) error {
	if tbl, ok := env["VERIDIAN_VERIFICATION_CH_TABLE"]; ok && tbl != vueProd {
		return fmt.Errorf("prod : VERIDIAN_VERIFICATION_CH_TABLE=%q, attendu absent ou %q", tbl, vueProd)
	}
	if defaultTable != vueProd {
		return fmt.Errorf("vue par défaut de la porte : %q, attendu %q", defaultTable, vueProd)
	}
	if u, ok := env["VERIDIAN_VERIFICATION_CH_USER"]; ok && u != "adresses_ro" {
		return fmt.Errorf("prod : compte %q, attendu adresses_ro", u)
	}
	for k, v := range env {
		if strings.Contains(strings.ToLower(v), "essai") && strings.HasPrefix(k, "VERIDIAN_VERIFICATION") {
			return fmt.Errorf("prod : %s=%q vise un objet d'essai", k, v)
		}
	}
	if s := sec["VERIDIAN_VERIFICATION_CH_PASSWORD"]; strings.Contains(strings.ToUpper(s), "ESSAI") {
		return fmt.Errorf("prod : le mot de passe vient d'un secret d'essai (%s)", s)
	}
	return nil
}

// ciblesRecette : la recette lit la vue d'essai avec adresses_ro.
func ciblesRecette(env map[string]string) error {
	if tbl := env["VERIDIAN_VERIFICATION_CH_TABLE"]; tbl != vueEssai {
		return fmt.Errorf("recette : VERIDIAN_VERIFICATION_CH_TABLE=%q, attendu %q", tbl, vueEssai)
	}
	if u := env["VERIDIAN_VERIFICATION_CH_USER"]; u != "adresses_ro" {
		return fmt.Errorf("recette : compte de lecture %q, attendu adresses_ro", u)
	}
	return nil
}

var vraieTableRx = regexp.MustCompile(`odh\.address_verifications([^_a-z0-9]|$)|odh\.address_verifications_current|odh\.address_verifications_envoi_30j([^_]|$)`)

// ciblesEssai : le script d'essai n'écrit et ne lit qu'en table d'essai, par le compte d'essai ; aucune ligne de code
// (hors commentaire et docstring) ne nomme la vraie table, la vue brute ou la vue de prod.
func ciblesEssai(script string) error {
	if !strings.Contains(script, `ESSAIS_TABLE = "`+tableEssai+`"`) {
		return fmt.Errorf("essai : ESSAIS_TABLE n'est pas %q", tableEssai)
	}
	if !strings.Contains(script, `user != "adresses_essais_rw"`) {
		return fmt.Errorf("essai : le compte d'essai n'est pas exigé")
	}
	if strings.Contains(script, "clickhouse-client") {
		return fmt.Errorf("essai : clickhouse-client dans le pod (compte odh) est interdit")
	}
	docstring := false
	for i, l := range strings.Split(script, "\n") {
		s := strings.TrimSpace(l)
		if strings.Count(s, `"""`) == 1 {
			docstring = !docstring
			continue
		}
		if docstring || strings.HasPrefix(s, "#") {
			continue
		}
		if vraieTableRx.MatchString(s) {
			return fmt.Errorf("essai, ligne %d : vise la vraie table ou la vue de prod : %s", i+1, s)
		}
	}
	return nil
}

func lire(t *testing.T, chemin string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", chemin))
	if err != nil {
		t.Fatalf("%s : %v", chemin, err)
	}
	return string(b)
}

func TestCibles_RecetteEtProductionSeparees(t *testing.T) {
	envP, secP := envDe(t, []byte(lire(t, "deploy/k8s/valeurs-prod.yaml")))
	if err := ciblesProd(envP, secP); err != nil {
		t.Fatal(err)
	}
	envS, _ := envDe(t, []byte(lire(t, "deploy/k8s/valeurs-staging.yaml")))
	if err := ciblesRecette(envS); err != nil {
		t.Fatal(err)
	}
	if err := ciblesEssai(lire(t, "scripts/e2e/verification-gate.py")); err != nil {
		t.Fatal(err)
	}
}

// La garde elle-même, vue rouge : chaque erreur de cible qu'elle doit refuser.
func TestCibles_GardeRefuseLesMelanges(t *testing.T) {
	if ciblesProd(map[string]string{"VERIDIAN_VERIFICATION_CH_TABLE": vueEssai}, nil) == nil {
		t.Error("prod sur la vue d'essai : non refusé")
	}
	if ciblesProd(map[string]string{"VERIDIAN_VERIFICATION_CH_USER": "adresses_essais_rw"}, nil) == nil {
		t.Error("prod avec le compte d'essai : non refusé")
	}
	if ciblesProd(map[string]string{}, map[string]string{"VERIDIAN_VERIFICATION_CH_PASSWORD": "notifuse-app/ODH_ADRESSES_ESSAIS_RW_PASSWORD"}) == nil {
		t.Error("prod avec le secret d'essai : non refusé")
	}
	if ciblesRecette(map[string]string{"VERIDIAN_VERIFICATION_CH_TABLE": vueProd, "VERIDIAN_VERIFICATION_CH_USER": "adresses_ro"}) == nil {
		t.Error("recette sur la vue de prod : non refusé")
	}
	if ciblesRecette(map[string]string{"VERIDIAN_VERIFICATION_CH_USER": "adresses_ro"}) == nil {
		t.Error("recette sans vue (défaut = prod) : non refusé")
	}
	bon := lire(t, "scripts/e2e/verification-gate.py")
	for nom, mauvais := range map[string]string{
		"écriture dans la vraie table":   strings.Replace(bon, `INSERT INTO {ESSAIS_TABLE}`, `INSERT INTO odh.address_verifications`, 1),
		"effacement dans la vraie table": strings.Replace(bon, `ALTER TABLE {ESSAIS_TABLE} DELETE`, `ALTER TABLE odh.address_verifications DELETE`, 1),
		"table d'essai changée":          strings.Replace(bon, `ESSAIS_TABLE = "`+tableEssai+`"`, `ESSAIS_TABLE = "odh.address_verifications"`, 1),
		"retour de clickhouse-client":    bon + "\nsubprocess.run(['clickhouse-client'])\n",
	} {
		if mauvais == bon {
			t.Fatalf("%s : la mutation n'a rien changé (le script a bougé, la garde ne s'éprouve plus)", nom)
		}
		if ciblesEssai(mauvais) == nil {
			t.Errorf("%s : non refusé", nom)
		}
	}
}
