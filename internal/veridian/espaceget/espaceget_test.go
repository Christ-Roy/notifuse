package espaceget

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Notifuse/notifuse/internal/domain"
)

type membres struct {
	existe, membre bool
}

func (m membres) GetByID(context.Context, string) (*domain.Workspace, error) {
	if !m.existe {
		return nil, &domain.ErrWorkspaceNotFound{WorkspaceID: "x"}
	}
	return &domain.Workspace{ID: "x"}, nil
}
func (m membres) GetUserWorkspace(context.Context, string, string) (*domain.UserWorkspace, error) {
	if !m.membre {
		return nil, errors.New("user is not a member of the workspace")
	}
	return &domain.UserWorkspace{}, nil
}

// L'amont tel qu'il est : toute erreur autre que « introuvable » devient 500.
var amont500 = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write([]byte(`{"error":"Failed to get workspace"}`))
})

func appel(h http.Handler, user string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, Route+"?id=greenbeamcraft", nil)
	if user != "" {
		r = r.WithContext(context.WithValue(r.Context(), domain.UserIDKey, user))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Cas mesuré par l'infra : un non-membre recevait 500, il reçoit 403.
func TestCorriger_NonMembreEst403(t *testing.T) {
	w := appel(Corriger(amont500, membres{existe: true, membre: false}), "u1")
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "not authorized for this workspace")
}

// Un vrai 500 reste un 500 : membre de l'espace, ou espace illisible, ou appelant inconnu.
func TestCorriger_Vrai500Reste500(t *testing.T) {
	assert.Equal(t, http.StatusInternalServerError, appel(Corriger(amont500, membres{existe: true, membre: true}), "u1").Code)
	assert.Equal(t, http.StatusInternalServerError, appel(Corriger(amont500, membres{existe: false}), "u1").Code)
	assert.Equal(t, http.StatusInternalServerError, appel(Corriger(amont500, membres{existe: true}), "").Code)
}

// Une réponse saine passe telle quelle.
func TestCorriger_ReponseSaineIntacte(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Test", "1")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"workspace":{}}`))
	})
	w := appel(Corriger(ok, membres{}), "u1")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "1", w.Header().Get("X-Test"))
	assert.Equal(t, `{"workspace":{}}`, w.Body.String())
}

// Mount : la lecture GET passe par l'enveloppe, une seule fois.
func TestMount(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle(Route, amont500)
	auth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), domain.UserIDKey, "u1")))
		})
	}
	Mount(mux, auth, membres{existe: true})
	Mount(mux, auth, membres{existe: true})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, Route+"?id=x", nil))
	assert.Equal(t, http.StatusForbidden, w.Code)
}
