// Package espacesretires retire de la liste d'espaces de la console les espaces supprimés au Hub (fiche 114).
//
// Un compte supprimé au Hub passe son espace Mail en suppression douce (veridian_plan.deleted_at, CONTRAT-HUB §5.8) :
// les données restent, restaurables, jusqu'à une purge décidée par un humain. Mais l'espace restait listé : le
// 22/12/2026, Robert voyait dix espaces supprimés (comptes de test, comptes retirés) dans son sélecteur.
//
// Les deux routes amont qui rendent la liste sont enrobées, sans toucher leur fichier :
//
//	GET /api/workspaces.list   un tableau d'espaces
//	GET /api/user.me           {"user": …, "workspaces": [ … ]}
//
// Un motif « GET /chemin » est plus précis que « /chemin » pour ServeMux : il gagne, et appelle le gestionnaire
// amont relevé au câblage. Seule une réponse 200 lisible est filtrée ; toute autre passe telle quelle. Si la base ne
// répond pas, la liste part entière (l'affichage ne doit pas tomber pour un filtre). Restaurer l'espace au Hub le
// fait réapparaître.
package espacesretires

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"github.com/Notifuse/notifuse/internal/veridian/platform"
	"github.com/Notifuse/notifuse/pkg/logger"
	"github.com/lib/pq"
)

// Routes : les routes amont qui rendent la liste des espaces de l'utilisateur.
var Routes = []string{"/api/workspaces.list", "/api/user.me"}

// Retires dit, parmi ids, lesquels sont supprimés (suppression douce).
type Retires interface {
	Retires(ctx context.Context, ids []string) (map[string]bool, error)
}

// SQL lit veridian_plan dans la base système.
type SQL struct{ DB *sql.DB }

func (s SQL) Retires(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT workspace_id FROM veridian_plan WHERE deleted_at IS NOT NULL AND workspace_id = ANY($1)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func init() {
	platform.Register(platform.Capability{
		Name: "espacesretires",
		Wire: func(h platform.Host) error {
			if h.Mux() == nil || h.DB() == nil {
				return nil
			}
			Mount(h.Mux(), SQL{DB: h.DB()}, h.Logger())
			return nil
		},
	})
}

// Mount enrobe chaque route de Routes déjà enregistrée sur mux. Une route absente est laissée.
func Mount(mux *http.ServeMux, src Retires, log logger.Logger) {
	for _, route := range Routes {
		amont, motif := mux.Handler(httptest.NewRequest(http.MethodGet, route, nil))
		if motif == "" || motif == "GET "+route {
			continue // pas de route amont, ou déjà enrobée
		}
		mux.Handle("GET "+route, Filtre(amont, src, log))
	}
}

// Filtre rend un gestionnaire qui appelle amont et retire de sa réponse les espaces supprimés.
func Filtre(amont http.Handler, src Retires, log logger.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		amont.ServeHTTP(rec, r)
		corps := rec.Body.Bytes()
		if rec.Code == http.StatusOK {
			if filtre, ok := filtrer(r.Context(), corps, src, log); ok {
				corps = filtre
			}
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(rec.Code)
		_, _ = w.Write(corps)
	})
}

// filtrer accepte un tableau d'espaces, ou un objet qui porte ce tableau sous "workspaces".
func filtrer(ctx context.Context, corps []byte, src Retires, log logger.Logger) ([]byte, bool) {
	var liste []json.RawMessage
	var objet map[string]json.RawMessage
	dansObjet := false
	if err := json.Unmarshal(corps, &liste); err != nil {
		if err := json.Unmarshal(corps, &objet); err != nil || objet["workspaces"] == nil {
			return nil, false
		}
		if err := json.Unmarshal(objet["workspaces"], &liste); err != nil {
			return nil, false
		}
		dansObjet = true
	}
	ids := make([]string, len(liste))
	for i, brut := range liste {
		var e struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(brut, &e)
		ids[i] = e.ID
	}
	retires, err := src.Retires(ctx, ids)
	if err != nil {
		if log != nil {
			log.WithField("error", err.Error()).Warn("espacesretires: base muette, liste rendue entière")
		}
		return nil, false
	}
	if len(retires) == 0 {
		return nil, false
	}
	garde := make([]json.RawMessage, 0, len(liste))
	for i, brut := range liste {
		if !retires[ids[i]] {
			garde = append(garde, brut)
		}
	}
	tableau, err := json.Marshal(garde)
	if err != nil {
		return nil, false
	}
	if !dansObjet {
		return append(tableau, '\n'), true
	}
	objet["workspaces"] = tableau
	sortie, err := json.Marshal(objet)
	if err != nil {
		return nil, false
	}
	return append(bytes.TrimSpace(sortie), '\n'), true
}
