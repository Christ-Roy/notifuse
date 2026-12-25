// Package espaceget rend un 403 au lieu d'un 500 quand GET /api/workspaces.get est appelé par quelqu'un qui n'est pas
// membre de l'espace (25/12/2026, mesure de fiabilité de l'infra : un 500 toutes les 6 h depuis le bastion).
//
// Le gestionnaire amont ne reconnaît que « espace introuvable » (404) ; toute autre erreur du service, dont
// domain.ErrUnauthorized « not authorized for this workspace », devient 500 « Failed to get workspace ». Partout
// ailleurs (WriteAuthAwareError), ce refus est un 403. La route est enrobée sans toucher son fichier (motif de
// internal/veridian/nomsmembres) : seule une réponse 500 est relue, par l'appartenance de l'appelant à l'espace ; s'il
// n'en est pas membre, la réponse devient 403. Un vrai 500 (base en panne) reste un 500.
package espaceget

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/veridian/platform"
)

// Route : la lecture d'un espace.
const Route = "/api/workspaces.get"

// Membres : l'appartenance d'un utilisateur à un espace (domain.WorkspaceRepository).
type Membres interface {
	GetUserWorkspace(ctx context.Context, userID string, workspaceID string) (*domain.UserWorkspace, error)
	GetByID(ctx context.Context, id string) (*domain.Workspace, error)
}

func init() {
	platform.Register(platform.Capability{
		Name: "espaceget",
		Wire: func(h platform.Host) error {
			if h.Mux() == nil || h.WorkspaceRepository() == nil || h.RequireAuth() == nil {
				return nil
			}
			Mount(h.Mux(), h.RequireAuth(), h.WorkspaceRepository())
			return nil
		},
	})
}

// Mount enrobe la route si elle est enregistrée (sinon, ou déjà enrobée, rien).
func Mount(mux *http.ServeMux, auth func(http.Handler) http.Handler, m Membres) {
	amont, motif := mux.Handler(httptest.NewRequest(http.MethodGet, Route, nil))
	if motif == "" || motif == "GET "+Route {
		return
	}
	mux.Handle("GET "+Route, auth(Corriger(amont, m)))
}

// Corriger : appelle l'amont ; une réponse 500 d'un non-membre devient 403.
func Corriger(amont http.Handler, m Membres) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		amont.ServeHTTP(rec, r)
		if rec.Code == http.StatusInternalServerError {
			userID, _ := r.Context().Value(domain.UserIDKey).(string)
			id := r.URL.Query().Get("id")
			if userID != "" && id != "" {
				// L'espace existe (sinon l'amont aurait rendu 404) mais l'appelant n'en est pas membre : refus, pas panne.
				if ws, wErr := m.GetByID(r.Context(), id); wErr == nil && ws != nil {
					if uw, err := m.GetUserWorkspace(r.Context(), userID, id); err != nil || uw == nil {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusForbidden)
						_ = json.NewEncoder(w).Encode(map[string]string{"error": "not authorized for this workspace"})
						return
					}
				}
			}
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	})
}
