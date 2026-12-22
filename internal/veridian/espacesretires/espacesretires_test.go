package espacesretires

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

type faux struct {
	retires map[string]bool
	err     error
	vus     []string
}

func (f *faux) Retires(_ context.Context, ids []string) (map[string]bool, error) {
	f.vus = ids
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]bool{}
	for _, id := range ids {
		if f.retires[id] {
			out[id] = true
		}
	}
	return out, nil
}

// muxAmont pose les deux routes amont comme l'application les pose (motif sans méthode).
func muxAmont(liste, me string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/workspaces.list", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Amont", "oui")
		_, _ = w.Write([]byte(liste))
	})
	mux.HandleFunc("/api/user.me", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(me))
	})
	return mux
}

func get(t *testing.T, mux *http.ServeMux, route string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route, nil))
	return rec
}

func ids(t *testing.T, brut []byte) []string {
	t.Helper()
	var l []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(brut, &l); err != nil {
		t.Fatalf("liste illisible %q : %v", brut, err)
	}
	out := make([]string, len(l))
	for i, e := range l {
		out[i] = e.ID
	}
	return out
}

const liste = `[{"id":"robertbrunon","name":"robert.brunon"},{"id":"antjacquet","name":"ant.jacquet"},{"id":"sirpe","name":"SIRPE"}]`
const me = `{"user":{"id":"u1","email":"r@x"},"workspaces":` + liste + `}`

func TestListeSansEspaceSupprime(t *testing.T) {
	mux := muxAmont(liste, me)
	Mount(mux, &faux{retires: map[string]bool{"antjacquet": true}}, nil)
	rec := get(t, mux, "/api/workspaces.list")
	if rec.Code != 200 || rec.Header().Get("X-Amont") != "oui" {
		t.Fatalf("code %d, en-têtes amont perdus : %v", rec.Code, rec.Header())
	}
	if got := ids(t, rec.Body.Bytes()); len(got) != 2 || got[0] != "robertbrunon" || got[1] != "sirpe" {
		t.Fatalf("liste filtrée : %v", got)
	}
}

func TestUserMeSansEspaceSupprime(t *testing.T) {
	mux := muxAmont(liste, me)
	Mount(mux, &faux{retires: map[string]bool{"antjacquet": true, "sirpe": true}}, nil)
	rec := get(t, mux, "/api/user.me")
	var corps map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &corps); err != nil {
		t.Fatal(err)
	}
	if got := ids(t, corps["workspaces"]); len(got) != 1 || got[0] != "robertbrunon" {
		t.Fatalf("user.me filtré : %v", got)
	}
	if string(corps["user"]) != `{"id":"u1","email":"r@x"}` {
		t.Fatalf("utilisateur altéré : %s", corps["user"])
	}
}

func TestRienASupprimerRendLAmontTelQuel(t *testing.T) {
	mux := muxAmont(liste, me)
	Mount(mux, &faux{}, nil)
	if rec := get(t, mux, "/api/workspaces.list"); rec.Body.String() != liste {
		t.Fatalf("corps modifié sans raison : %s", rec.Body.String())
	}
}

func TestBaseMuetteRendLaListeEntiere(t *testing.T) {
	mux := muxAmont(liste, me)
	Mount(mux, &faux{err: errors.New("base muette")}, nil)
	if got := ids(t, get(t, mux, "/api/workspaces.list").Body.Bytes()); len(got) != 3 {
		t.Fatalf("la liste doit partir entière : %v", got)
	}
}

func TestErreurAmontPasseTelleQuelle(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/workspaces.list", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"Unauthorized"}`))
	})
	f := &faux{retires: map[string]bool{"x": true}}
	Mount(mux, f, nil)
	rec := get(t, mux, "/api/workspaces.list")
	if rec.Code != 401 || rec.Body.String() != `{"error":"Unauthorized"}` || f.vus != nil {
		t.Fatalf("une erreur amont ne se filtre pas : %d %s (base lue : %v)", rec.Code, rec.Body.String(), f.vus)
	}
}

func TestMountDeuxFoisNePaniquePas(t *testing.T) {
	mux := muxAmont(liste, me)
	Mount(mux, &faux{}, nil)
	Mount(mux, &faux{}, nil) // ServeMux panique sur un motif enregistré deux fois
}

func TestSQLLitLesSuppressionsDouces(t *testing.T) {
	db, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m.ExpectQuery(regexp.QuoteMeta(`SELECT workspace_id FROM veridian_plan WHERE deleted_at IS NOT NULL AND workspace_id = ANY($1)`)).
		WillReturnRows(sqlmock.NewRows([]string{"workspace_id"}).AddRow("antjacquet"))
	got, err := SQL{DB: db}.Retires(context.Background(), []string{"robertbrunon", "antjacquet"})
	if err != nil || !got["antjacquet"] || got["robertbrunon"] {
		t.Fatalf("retirés : %v (%v)", got, err)
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if got, err := (SQL{DB: db}).Retires(context.Background(), nil); err != nil || len(got) != 0 {
		t.Fatalf("liste vide : aucune requête attendue (%v, %v)", got, err)
	}
}
