package verifgate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var now = time.Date(2026, 12, 24, 22, 0, 0, 0, time.UTC)

const month = 30 * 24 * time.Hour

func TestDecide(t *testing.T) {
	fresh := now.Add(-2 * 24 * time.Hour)
	cases := []struct {
		name   string
		v      Verdict
		admit  bool
		reason string
	}{
		{"existe, confirmé, frais : admis", Verdict{Found: true, Verdict: "existe", Confirmed: true, CheckedAt: fresh}, true, ""},
		{"aucun verdict", Verdict{}, false, domain.VeridianReasonVerificationMissing},
		{"périmé (31 jours)", Verdict{Found: true, Verdict: "existe", Confirmed: true, CheckedAt: now.Add(-31 * 24 * time.Hour)}, false, domain.VeridianReasonVerificationStale},
		{"existe isolé, non confirmé", Verdict{Found: true, Verdict: "existe", CheckedAt: fresh}, false, domain.VeridianReasonVerificationRefused},
		{"inexistante", Verdict{Found: true, Verdict: "inexistante", Confirmed: true, CheckedAt: fresh}, false, domain.VeridianReasonVerificationRefused},
		{"sans_verdict", Verdict{Found: true, Verdict: "sans_verdict", CheckedAt: fresh}, false, domain.VeridianReasonVerificationRefused},
		{"daté dans le futur", Verdict{Found: true, Verdict: "existe", Confirmed: true, CheckedAt: now.Add(time.Hour)}, false, domain.VeridianReasonVerificationRefused},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(c.v, now, month)
			assert.Equal(t, c.admit, d.Admitted)
			assert.Equal(t, c.reason, d.Reason)
			if !c.admit {
				assert.NotEmpty(t, d.Detail)
			}
		})
	}
}

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigFromEnv(t *testing.T) {
	c, err := ConfigFromEnv(envOf(nil))
	require.NoError(t, err)
	assert.False(t, c.Enabled, "absente = hors service")

	c, err = ConfigFromEnv(envOf(map[string]string{
		envMode: "on", envWorkspaces: "robertbrunon, vgessai ,", envCHURL: "http://ch:28123/", envCHUser: "notifuse_verif",
	}))
	require.NoError(t, err)
	assert.True(t, c.Enabled)
	assert.Equal(t, map[string]bool{"robertbrunon": true, "vgessai": true}, c.Workspaces)
	assert.Equal(t, month, c.MaxAge)
	assert.Equal(t, "http://ch:28123", c.CHURL)
	assert.Equal(t, defaultTable, c.CHTable)

	for name, env := range map[string]map[string]string{
		"mode illisible":     {envMode: "oui"},
		"âge illisible":      {envMode: "on", envMaxAge: "0", envCHURL: "http://ch", envCHUser: "u"},
		"table mal formée":   {envMode: "on", envCHTable: "odh.x; DROP", envCHURL: "http://ch", envCHUser: "u"},
		"source sans compte": {envMode: "on", envCHURL: "http://ch"},
	} {
		_, err := ConfigFromEnv(envOf(env))
		assert.Error(t, err, name)
	}
}

// Configuration illisible alors que la porte est demandée : la porte s'applique PARTOUT et chaque lecture échoue.
func TestBuild_BrokenConfigFailsClosed(t *testing.T) {
	assert.Nil(t, Build(Config{}, nil), "hors service")
	c := Build(Config{}, errors.New("VERIDIAN_VERIFICATION_CH_URL absent"))
	require.NotNil(t, c)
	assert.True(t, c.Applies("n'importe quel espace"))
	_, err := c.Admit(context.Background(), "a@b.fr")
	assert.Error(t, err)

	ok := Build(Config{Enabled: true, Workspaces: map[string]bool{"vgessai": true}, CHTable: rawTable}, nil)
	assert.True(t, ok.Applies("vgessai"))
	assert.False(t, ok.Applies("greenbeamcraft"), "un espace hors liste n'est pas concerné")

	c2, err := ConfigFromEnv(envOf(map[string]string{envMode: "on", envWorkspaces: "vgessai*", envCHURL: "http://ch", envCHUser: "u"}))
	require.NoError(t, err)
	pre := Build(c2, nil)
	assert.True(t, pre.Applies("vgessai1234567"), "préfixe")
	assert.False(t, pre.Applies("robertbrunon"))
	assert.False(t, pre.Applies(""))
	assert.Equal(t, "vgessai*", describe(c2))
}

type stubSource struct {
	v     Verdict
	err   error
	calls int
}

func (s *stubSource) Lookup(context.Context, string) (Verdict, error) { s.calls++; return s.v, s.err }

// Un verdict lu est gardé TTL ; une erreur n'est jamais gardée (la lecture suivante réessaie).
func TestChecker_CacheKeepsVerdictsNotErrors(t *testing.T) {
	src := &stubSource{err: errors.New("down")}
	clock := now
	c := &Checker{Cfg: Config{Enabled: true, AllSpaces: true, MaxAge: month}, Source: src, Now: func() time.Time { return clock }}

	_, err := c.Admit(context.Background(), "a@b.fr")
	require.Error(t, err)
	src.err = nil
	src.v = Verdict{Found: true, Verdict: "existe", Confirmed: true, CheckedAt: now.Add(-time.Hour)}
	d, err := c.Admit(context.Background(), "a@b.fr")
	require.NoError(t, err)
	assert.True(t, d.Admitted)
	_, _ = c.Admit(context.Background(), "a@b.fr")
	assert.Equal(t, 2, src.calls, "le verdict est gardé, l'erreur ne l'a pas été")
	clock = clock.Add(6 * time.Minute)
	_, _ = c.Admit(context.Background(), "a@b.fr")
	assert.Equal(t, 3, src.calls, "relu après le TTL")
}

func chServer(t *testing.T, status int, body string, seen *http.Request, seenBody *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = *r.Clone(context.Background())
		b, _ := io.ReadAll(r.Body)
		*seenBody = string(b)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestClickHouse_Lookup(t *testing.T) {
	var req http.Request
	var sql string
	srv := chServer(t, 200, `{"verdict":"existe","confirmed":1,"checked_ts":1766534400}`+"\n", &req, &sql)
	s := ClickHouse{URL: srv.URL, User: "notifuse_verif", Password: "pw", Table: rawTable}

	v, err := s.Lookup(context.Background(), "x'; DROP TABLE odh.t; --@b.fr")
	require.NoError(t, err)
	assert.Equal(t, Verdict{Found: true, Verdict: "existe", Confirmed: true, CheckedAt: time.Unix(1766534400, 0).UTC()}, v)
	assert.Equal(t, "x'; DROP TABLE odh.t; --@b.fr", req.URL.Query().Get("param_email"), "l'adresse passe en paramètre typé")
	assert.Equal(t, "1", req.URL.Query().Get("readonly"))
	assert.NotContains(t, sql, "DROP", "jamais concaténée dans le SQL")
	assert.Contains(t, sql, "WHERE email = {email:String}")
	assert.Equal(t, "notifuse_verif", req.Header.Get("X-ClickHouse-User"))
	assert.Equal(t, "pw", req.Header.Get("X-ClickHouse-Key"))
}

func TestClickHouse_LookupStates(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		found   bool
		wantErr bool
	}{
		{"aucune ligne : pas de verdict (pas une erreur)", 200, "", false, false},
		{"booléen JSON accepté", 200, `{"verdict":"existe","confirmed":true,"checked_ts":1766534400}`, true, false},
		{"HTTP 500", 500, "Code: 60. DB::Exception: Unknown table", false, true},
		{"HTTP 403 (droits)", 403, "Code: 497. Not enough privileges", false, true},
		{"JSON illisible", 200, "<html>", false, true},
		{"champ manquant", 200, `{"verdict":"existe","checked_ts":1}`, false, true},
		{"confirmed hors 0/1", 200, `{"verdict":"existe","confirmed":7,"checked_ts":1766534400}`, false, true},
		{"deux lignes pour une adresse", 200, "{\"verdict\":\"existe\",\"confirmed\":1,\"checked_ts\":1}\n{\"verdict\":\"existe\",\"confirmed\":1,\"checked_ts\":2}", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var req http.Request
			var sql string
			srv := chServer(t, c.status, c.body, &req, &sql)
			v, err := ClickHouse{URL: srv.URL, User: "u", Table: rawTable}.Lookup(context.Background(), "a@b.fr")
			if c.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.found, v.Found)
		})
	}

	_, err := ClickHouse{URL: "http://127.0.0.1:1", User: "u", Table: rawTable}.Lookup(context.Background(), "a@b.fr")
	assert.Error(t, err, "source injoignable")
	_, err = ClickHouse{URL: "http://x", User: "u", Table: "odh.t WHERE 1"}.Lookup(context.Background(), "a@b.fr")
	assert.True(t, err != nil && strings.Contains(err.Error(), "mal formée"))
}

func TestDescribe(t *testing.T) {
	assert.Equal(t, "*", describe(Config{AllSpaces: true}))
	assert.Equal(t, "(aucun)", describe(Config{}))
	assert.Equal(t, "a,b", describe(Config{Workspaces: map[string]bool{"b": true, "a": true}}))
}

// Vue d'envoi d'ODH (0214, 25/12/2026) : pas de colonne confirmed, la vue ne rend que des verdicts confirmés de moins
// de 30 jours. Une ligne est donc confirmée ; aucune ligne, le premier contact attend ; un verdict autre que « existe »
// le retient aussi.
func TestClickHouse_SendingView(t *testing.T) {
	var req http.Request
	var sql string
	srv := chServer(t, 200, `{"verdict":"existe","checked_ts":1766534400}`+"\n", &req, &sql)
	v, err := ClickHouse{URL: srv.URL, User: "adresses_ro", Password: "pw", Table: defaultTable}.Lookup(context.Background(), "a@b.fr")
	require.NoError(t, err)
	assert.Equal(t, Verdict{Found: true, Verdict: "existe", Confirmed: true, CheckedAt: time.Unix(1766534400, 0).UTC()}, v)
	assert.Contains(t, sql, "FROM odh.address_verifications_envoi_30j WHERE email = {email:String}")
	assert.NotContains(t, sql, "confirmed", "la vue d'envoi n'a pas de colonne confirmed")
	assert.Equal(t, "adresses_ro", req.Header.Get("X-ClickHouse-User"), "utilisateur en en-tête (en paramètre d'URL : 516 empty user name)")
	assert.Empty(t, req.URL.Query().Get("user"))
	assert.Equal(t, "pw", req.Header.Get("X-ClickHouse-Key"))

	now := time.Unix(1766534400, 0).Add(time.Hour)
	assert.True(t, Decide(v, now, 30*24*time.Hour).Admitted)
	for _, body := range []string{"", `{"verdict":"inexistante","checked_ts":1766534400}`} {
		srv := chServer(t, 200, body, &req, &sql)
		v, err := ClickHouse{URL: srv.URL, User: "adresses_ro", Table: defaultTable}.Lookup(context.Background(), "a@b.fr")
		require.NoError(t, err)
		assert.False(t, Decide(v, now, 30*24*time.Hour).Admitted, "vue vide ou verdict autre que « existe » : le contact attend (%q)", body)
	}
}

// Allumée sans espace : éteinte, comme l'arrêt automatique (fiche 118), même si le reste est illisible (infra, 25/12/2026).
func TestBuild_OnWithoutSpaceStaysOff(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"source lisible":     {envMode: "on", envCHURL: "http://ch", envCHUser: "adresses_ro"},
		"liste vide":         {envMode: "on", envWorkspaces: " , ", envCHURL: "http://ch", envCHUser: "adresses_ro"},
		"source sans compte": {envMode: "on", envCHURL: "http://ch"},
		"âge illisible":      {envMode: "on", envMaxAge: "0", envCHURL: "http://ch", envCHUser: "u"},
	} {
		cfg, err := ConfigFromEnv(envOf(env))
		assert.Nil(t, Build(cfg, err), name)
	}
}

// Configuration illisible avec une liste d'espaces lue : seuls ces espaces sont retenus, jamais un espace client.
func TestBuild_BrokenConfigKeepsItsScope(t *testing.T) {
	cfg, err := ConfigFromEnv(envOf(map[string]string{envMode: "on", envWorkspaces: "robertbrunon", envCHURL: "http://ch"}))
	require.Error(t, err)
	c := Build(cfg, err)
	require.NotNil(t, c)
	assert.True(t, c.Applies("robertbrunon"))
	assert.False(t, c.Applies("greenbeamcraft"), "un espace client n'est jamais retenu par une variable mal écrite")
	_, aErr := c.Admit(context.Background(), "a@b.fr")
	assert.Error(t, aErr, "dans l'espace visé, rien ne part")
}
