package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/domain/mocks"
	"github.com/Notifuse/notifuse/internal/veridian/sceaux"
	pkgmocks "github.com/Notifuse/notifuse/pkg/mocks"
	"github.com/Notifuse/notifuse/pkg/sceau"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Le dispatch du planificateur porte une signature que la garde du serveur accepte (fiche 113) : sans elle,
// /api/tasks.execute répond 401 et plus aucune tâche ne tourne. Chaîne réelle : newDispatchRequest → sceaux.Taches.
func TestDispatchSigneAccepteParLaGarde(t *testing.T) {
	sceau.Poser("secret-test")
	t.Cleanup(func() { sceau.Poser("") })

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	svc := NewTaskService(mocks.NewMockTaskRepository(ctrl), mocks.NewMockSettingRepository(ctrl),
		pkgmocks.NewMockLogger(ctrl), nil, "http://localhost:8081")

	var recu string
	garde := sceaux.Taches(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		recu = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	srv := httptest.NewServer(garde)
	defer srv.Close()
	svc.apiEndpoint = srv.URL

	body := []byte(`{"workspace_id":"ws-1","id":"task-1"}`)
	req, cancel, err := svc.newDispatchRequest(context.Background(), &domain.Task{ID: "task-1", WorkspaceID: "ws-1", MaxRuntime: 5}, body)
	require.NoError(t, err)
	defer cancel()
	require.NotEmpty(t, req.Header.Get(sceau.EnTeteTache), "le dispatch doit être signé")

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode, "la garde doit laisser passer le dispatch signé")
	assert.Equal(t, string(body), recu, "le corps doit arriver intact")

	// Le même appel sans la signature est refusé : la garde n'est pas décorative.
	nu, err := http.NewRequest(http.MethodPost, srv.URL+"/api/tasks.execute", nil)
	require.NoError(t, err)
	resp2, err := http.DefaultClient.Do(nu)
	require.NoError(t, err)
	_ = resp2.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp2.StatusCode)
}

// Sans clé posée (outil, test amont), le dispatch part tel que l'amont le produisait.
func TestDispatchSansCleNonSigne(t *testing.T) {
	sceau.Poser("")
	req, err := http.NewRequest(http.MethodPost, "http://localhost/api/tasks.execute", nil)
	require.NoError(t, err)
	veridianSignerDispatch(req, []byte(`{}`))
	assert.Empty(t, req.Header.Get(sceau.EnTeteTache))
}
