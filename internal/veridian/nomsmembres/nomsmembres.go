// Package nomsmembres ajoute le nom de chaque membre à la liste des membres d'un espace (25/12/2026).
//
// Le Hub est la source du nom (CONTRAT-HUB §3.8) et le pousse dans users.name pour qu'il serve. Mais la liste des
// membres amont (GET /api/workspaces.members, repository GetWorkspaceUsersWithEmail) ne lit que l'adresse : la
// console et la CLI rendaient name: null pour « Céline Gaetan », nom pourtant reçu du Hub le 25/12 à 06:56.
//
// La route amont est enrobée, sans toucher son fichier (même motif que internal/veridian/espacesretires) : « GET
// /chemin » gagne sur « /chemin » pour ServeMux et appelle le gestionnaire amont relevé au câblage, authentification
// comprise. Seule une réponse 200 lisible {"members": [...]} est complétée : chaque membre reçoit "name" (vide si
// aucun). Base muette : la liste part telle quelle, l'affichage ne tombe pas pour un nom.
package nomsmembres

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

// Route : la liste des membres d'un espace.
const Route = "/api/workspaces.members"

// Noms rend le nom (non vide) de chaque utilisateur parmi ids.
type Noms interface {
	Noms(ctx context.Context, ids []string) (map[string]string, error)
}

// SQL lit users dans la base système.
type SQL struct{ DB *sql.DB }

func (s SQL) Noms(ctx context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, name FROM users WHERE id = ANY($1) AND COALESCE(btrim(name), '') <> ''`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, nom string
		if err := rows.Scan(&id, &nom); err != nil {
			return nil, err
		}
		out[id] = nom
	}
	return out, rows.Err()
}

func init() {
	platform.Register(platform.Capability{
		Name: "nomsmembres",
		Wire: func(h platform.Host) error {
			if h.Mux() == nil || h.DB() == nil {
				return nil
			}
			Mount(h.Mux(), SQL{DB: h.DB()}, h.Logger())
			return nil
		},
	})
}

// Mount enrobe la route si elle est enregistrée sur mux (sinon, ou déjà enrobée, rien).
func Mount(mux *http.ServeMux, src Noms, log logger.Logger) {
	amont, motif := mux.Handler(httptest.NewRequest(http.MethodGet, Route, nil))
	if motif == "" || motif == "GET "+Route {
		return
	}
	mux.Handle("GET "+Route, Completer(amont, src, log))
}

// Completer rend un gestionnaire qui appelle amont et ajoute le nom de chaque membre à sa réponse.
func Completer(amont http.Handler, src Noms, log logger.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		amont.ServeHTTP(rec, r)
		corps := rec.Body.Bytes()
		if rec.Code == http.StatusOK {
			if complete, ok := completer(r.Context(), corps, src, log); ok {
				corps = complete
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

func completer(ctx context.Context, corps []byte, src Noms, log logger.Logger) ([]byte, bool) {
	var objet map[string]json.RawMessage
	if err := json.Unmarshal(corps, &objet); err != nil || objet["members"] == nil {
		return nil, false
	}
	var membres []map[string]json.RawMessage
	if err := json.Unmarshal(objet["members"], &membres); err != nil {
		return nil, false
	}
	ids := make([]string, 0, len(membres))
	for _, m := range membres {
		var id string
		if json.Unmarshal(m["user_id"], &id) == nil && id != "" {
			ids = append(ids, id)
		}
	}
	noms, err := src.Noms(ctx, ids)
	if err != nil {
		if log != nil {
			log.WithField("error", err.Error()).Warn("nomsmembres: base muette, liste rendue sans les noms")
		}
		return nil, false
	}
	for _, m := range membres {
		var id string
		_ = json.Unmarshal(m["user_id"], &id)
		nom, _ := json.Marshal(noms[id])
		m["name"] = nom
	}
	tableau, err := json.Marshal(membres)
	if err != nil {
		return nil, false
	}
	objet["members"] = tableau
	sortie, err := json.Marshal(objet)
	if err != nil {
		return nil, false
	}
	return append(bytes.TrimSpace(sortie), '\n'), true
}
