package mxpause

import (
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Notifuse/notifuse/pkg/logger"
)

func newMux(t *testing.T) *nethttp.ServeMux {
	t.Helper()
	s, _ := mockStore(t)
	mux := nethttp.NewServeMux()
	NewHandler(NewService(fakeAuth{owner: true}, s, NewChecker(s)), func() ([]byte, error) { return []byte("secret-de-test-32-octets-minimum!!"), nil }, logger.NewLogger()).RegisterRoutes(mux)
	return mux
}

// Sans jeton, aucune route ne répond autre chose qu'un refus d'authentification.
func TestNewHandler_RoutesRequireAuth(t *testing.T) {
	mux := newMux(t)
	for _, rt := range [][2]string{{"GET", "/api/veridian/mxPause.list"}, {"POST", "/api/veridian/mxPause.list"},
		{"POST", "/api/veridian/mxPause.set"}, {"POST", "/api/veridian/mxPause.delete"}} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(rt[0], rt[1], strings.NewReader(`{"workspace_id":"ws","suffix":"serviciodecorreo.es"}`)))
		assert.Equal(t, nethttp.StatusUnauthorized, rec.Code, "%s %s", rt[0], rt[1])
	}
}

// Les écritures ne sont montées qu'en POST.
func TestHandler_RegisterRoutes_WritesArePostOnly(t *testing.T) {
	mux := newMux(t)
	for _, p := range []string{"/api/veridian/mxPause.set", "/api/veridian/mxPause.delete"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		assert.Equal(t, nethttp.StatusMethodNotAllowed, rec.Code, p)
	}
}
