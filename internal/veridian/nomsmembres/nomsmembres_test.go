package nomsmembres

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type noms struct {
	m   map[string]string
	err error
	vus []string
}

func (n *noms) Noms(_ context.Context, ids []string) (map[string]string, error) {
	n.vus = ids
	return n.m, n.err
}

func amont(code int, corps string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(corps))
	})
}

const liste = `{"members":[{"user_id":"u-celine","email":"celine@x.fr","role":"owner"},{"user_id":"u-sans","email":"sans@x.fr","role":"member"}]}`

func appeler(t *testing.T, h http.Handler) (*httptest.ResponseRecorder, []map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, Route+"?id=ws", nil))
	var corps struct {
		Members []map[string]any `json:"members"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &corps)
	return rec, corps.Members
}

// Le nom du Hub (users.name) accompagne chaque membre ; un membre sans nom reçoit "" (la console montre alors l'adresse).
func TestCompleter_AddsHubNames(t *testing.T) {
	src := &noms{m: map[string]string{"u-celine": "Céline Gaetan"}}
	rec, m := appeler(t, Completer(amont(200, liste), src, nil))
	require.Equal(t, 200, rec.Code)
	require.Len(t, m, 2)
	assert.Equal(t, "Céline Gaetan", m[0]["name"])
	assert.Equal(t, "", m[1]["name"])
	assert.Equal(t, "celine@x.fr", m[0]["email"], "le reste de la ligne est gardé")
	assert.Equal(t, "owner", m[0]["role"])
	assert.Equal(t, []string{"u-celine", "u-sans"}, src.vus)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
}

// Base muette, réponse non 200 ou illisible : la réponse amont passe telle quelle.
func TestCompleter_PassesThroughOnFailure(t *testing.T) {
	rec, m := appeler(t, Completer(amont(200, liste), &noms{err: errors.New("db down")}, nil))
	assert.Equal(t, 200, rec.Code)
	_, aNom := m[0]["name"]
	assert.False(t, aNom, "base muette : la liste part sans les noms")

	for _, c := range []struct {
		code  int
		corps string
	}{{403, `{"error":"forbidden"}`}, {200, `pas du json`}, {200, `{"autre":1}`}} {
		rec := httptest.NewRecorder()
		Completer(amont(c.code, c.corps), &noms{m: map[string]string{}}, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, Route, nil))
		assert.Equal(t, c.code, rec.Code)
		assert.Equal(t, c.corps, rec.Body.String())
	}
}

// Mount enrobe la route amont une fois, et laisse un mux sans la route.
func TestMount(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle(Route, amont(200, liste))
	src := &noms{m: map[string]string{"u-celine": "Céline Gaetan"}}
	Mount(mux, src, nil)
	Mount(mux, src, nil) // déjà enrobée : pas de double enregistrement (ServeMux paniquerait)
	_, m := appeler(t, mux)
	require.Len(t, m, 2)
	assert.Equal(t, "Céline Gaetan", m[0]["name"])

	vide := http.NewServeMux()
	assert.NotPanics(t, func() { Mount(vide, src, nil) })
}
