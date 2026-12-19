package http

import (
	"context"
	"encoding/json"
	"errors"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Notifuse/notifuse/internal/domain"
	pkgmocks "github.com/Notifuse/notifuse/pkg/mocks"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type emailProfileCreateServiceStub struct {
	got    domain.VeridianCreateEmailProfileRequest
	result *domain.VeridianCreateEmailProfileResult
	err    error
}

func (s *emailProfileCreateServiceStub) CreateEmailProfile(_ context.Context, req domain.VeridianCreateEmailProfileRequest) (*domain.VeridianCreateEmailProfileResult, error) {
	s.got = req
	return s.result, s.err
}

func newCreateHandlerForTest(t *testing.T, svc domain.VeridianEmailProfileCreateService) *VeridianEmailProfileCreateHandler {
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)
	log := pkgmocks.NewMockLogger(ctrl)
	log.EXPECT().WithField(gomock.Any(), gomock.Any()).Return(log).AnyTimes()
	log.EXPECT().Error(gomock.Any()).AnyTimes()
	return NewVeridianEmailProfileCreateHandler(svc, func() ([]byte, error) { return []byte("secret"), nil }, log)
}

func TestVeridianEmailProfileCreateHandler(t *testing.T) {
	body := `{"workspace_id":"ws1","type":"gmail_app_password","sender_email":"a@gmail.com","app_password":"abcdefghijklmnop"}`

	t.Run("cree et ne renvoie que des identifiants", func(t *testing.T) {
		svc := &emailProfileCreateServiceStub{result: &domain.VeridianCreateEmailProfileResult{IntegrationID: "p1", IMAPIntegrationID: "i1"}}
		h := newCreateHandlerForTest(t, svc)
		rec := httptest.NewRecorder()
		h.handle(rec, httptest.NewRequest(nethttp.MethodPost, "/api/veridian/emailProfiles.create", strings.NewReader(body)))
		require.Equal(t, nethttp.StatusCreated, rec.Code)
		assert.Equal(t, "ws1", svc.got.WorkspaceID)
		var out domain.VeridianCreateEmailProfileResult
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		assert.Equal(t, "p1", out.IntegrationID)
		assert.NotContains(t, rec.Body.String(), "abcdefgh")
	})

	t.Run("JSON invalide", func(t *testing.T) {
		h := newCreateHandlerForTest(t, &emailProfileCreateServiceStub{})
		rec := httptest.NewRecorder()
		h.handle(rec, httptest.NewRequest(nethttp.MethodPost, "/x", strings.NewReader("{")))
		assert.Equal(t, nethttp.StatusBadRequest, rec.Code)
	})

	t.Run("erreur de validation en 400 avec son message", func(t *testing.T) {
		h := newCreateHandlerForTest(t, &emailProfileCreateServiceStub{err: domain.NewValidationError("Gmail app password must contain exactly 16 characters")})
		rec := httptest.NewRecorder()
		h.handle(rec, httptest.NewRequest(nethttp.MethodPost, "/x", strings.NewReader(body)))
		assert.Equal(t, nethttp.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), "16 characters")
	})

	t.Run("non proprietaire en 403", func(t *testing.T) {
		h := newCreateHandlerForTest(t, &emailProfileCreateServiceStub{err: &domain.ErrUnauthorized{Message: "user is not an owner of the workspace"}})
		rec := httptest.NewRecorder()
		h.handle(rec, httptest.NewRequest(nethttp.MethodPost, "/x", strings.NewReader(body)))
		assert.Equal(t, nethttp.StatusForbidden, rec.Code)
	})

	t.Run("erreur interne en 500 sans fuite", func(t *testing.T) {
		h := newCreateHandlerForTest(t, &emailProfileCreateServiceStub{err: errors.New("db secret=abcdefghijklmnop")})
		rec := httptest.NewRecorder()
		h.handle(rec, httptest.NewRequest(nethttp.MethodPost, "/x", strings.NewReader(body)))
		assert.Equal(t, nethttp.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "abcdefgh")
	})
}

func TestVeridianEmailProfileCreateHandlerRegistersPostRouteOnly(t *testing.T) {
	h := newCreateHandlerForTest(t, &emailProfileCreateServiceStub{})
	mux := nethttp.NewServeMux()
	h.RegisterRoutes(mux)

	_, pattern := mux.Handler(httptest.NewRequest(nethttp.MethodPost, "/api/veridian/emailProfiles.create", nil))
	assert.Equal(t, "POST /api/veridian/emailProfiles.create", pattern)
	_, pattern = mux.Handler(httptest.NewRequest(nethttp.MethodGet, "/api/veridian/emailProfiles.create", nil))
	assert.Empty(t, pattern, "une écriture ne se déclenche pas en GET")

	// Sans jeton, l'accès est refusé : la route n'est pas publique.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(nethttp.MethodPost, "/api/veridian/emailProfiles.create", strings.NewReader("{}")))
	assert.Equal(t, nethttp.StatusUnauthorized, rec.Code)
}

func TestNewVeridianEmailProfileCreateHandlerRetainsDependencies(t *testing.T) {
	svc := &emailProfileCreateServiceStub{}
	h := newCreateHandlerForTest(t, svc)
	assert.Same(t, svc, h.service)
	require.NotNil(t, h.getJWTSecret)
	secret, err := h.getJWTSecret()
	require.NoError(t, err)
	assert.Equal(t, []byte("secret"), secret)
}

// Fiche 112 : les routes des Gmail reliés au Hub (liste, déconnexion).
type hubGmailServiceStub struct {
	emailProfileCreateServiceStub
	gotWS    string
	gotDisc  domain.VeridianDisconnectGmailRequest
	accounts *domain.VeridianGmailAccountsResult
	err      error
}

func (s *hubGmailServiceStub) GmailAccounts(_ context.Context, req domain.VeridianGmailAccountsRequest) (*domain.VeridianGmailAccountsResult, error) {
	s.gotWS = req.WorkspaceID
	return s.accounts, s.err
}
func (s *hubGmailServiceStub) DisconnectGmail(_ context.Context, req domain.VeridianDisconnectGmailRequest) error {
	s.gotDisc = req
	return s.err
}

func TestVeridianHubGmailRoutes(t *testing.T) {
	t.Run("gmailAccounts rend les boîtes et la limite du plan", func(t *testing.T) {
		cinq := 5
		svc := &hubGmailServiceStub{accounts: &domain.VeridianGmailAccountsResult{Limite: &cinq,
			Comptes: []domain.VeridianGmailAccountView{{VeridianHubGmailAccount: domain.VeridianHubGmailAccount{Email: "r@gmail.com", AccountID: "acc1"}, IntegrationID: "p1"}}}}
		h := newCreateHandlerForTest(t, svc)
		rec := httptest.NewRecorder()
		h.handleGmailAccounts(rec, httptest.NewRequest(nethttp.MethodGet, "/api/veridian/emailProfiles.gmailAccounts?workspace_id=ws1", nil))
		require.Equal(t, nethttp.StatusOK, rec.Code)
		assert.Equal(t, "ws1", svc.gotWS)
		assert.JSONEq(t, `{"comptes":[{"email":"r@gmail.com","type":"","account_id":"acc1","needs_reauth":false,"plafond_jour":0,"integration_id":"p1"}],"limite":5}`, rec.Body.String())
	})

	t.Run("disconnectGmail transmet le profil, un refus métier est un 400 lisible", func(t *testing.T) {
		svc := &hubGmailServiceStub{}
		h := newCreateHandlerForTest(t, svc)
		rec := httptest.NewRecorder()
		h.handleDisconnectGmail(rec, httptest.NewRequest(nethttp.MethodPost, "/api/veridian/emailProfiles.disconnectGmail",
			strings.NewReader(`{"workspace_id":"ws1","integration_id":"p1"}`)))
		require.Equal(t, nethttp.StatusOK, rec.Code)
		assert.Equal(t, domain.VeridianDisconnectGmailRequest{WorkspaceID: "ws1", IntegrationID: "p1"}, svc.gotDisc)

		svc.err = domain.NewValidationError("seule la personne qui a relié ce Gmail peut le déconnecter")
		rec = httptest.NewRecorder()
		h.handleDisconnectGmail(rec, httptest.NewRequest(nethttp.MethodPost, "/api/veridian/emailProfiles.disconnectGmail",
			strings.NewReader(`{"workspace_id":"ws1","integration_id":"p1"}`)))
		assert.Equal(t, nethttp.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), "seule la personne")

		rec = httptest.NewRecorder()
		h.handleDisconnectGmail(rec, httptest.NewRequest(nethttp.MethodPost, "/api/veridian/emailProfiles.disconnectGmail", strings.NewReader("{")))
		assert.Equal(t, nethttp.StatusBadRequest, rec.Code)
	})

	t.Run("routes montées seulement si le service sait parler au Hub, et derrière l'authentification", func(t *testing.T) {
		avec := nethttp.NewServeMux()
		newCreateHandlerForTest(t, &hubGmailServiceStub{}).RegisterRoutes(avec)
		rec := httptest.NewRecorder()
		avec.ServeHTTP(rec, httptest.NewRequest(nethttp.MethodGet, "/api/veridian/emailProfiles.gmailAccounts?workspace_id=ws1", nil))
		assert.Equal(t, nethttp.StatusUnauthorized, rec.Code, "sans jeton : refusé, pas servi")

		sans := nethttp.NewServeMux()
		newCreateHandlerForTest(t, &emailProfileCreateServiceStub{}).RegisterRoutes(sans)
		rec = httptest.NewRecorder()
		sans.ServeHTTP(rec, httptest.NewRequest(nethttp.MethodPost, "/api/veridian/emailProfiles.disconnectGmail", strings.NewReader("{}")))
		assert.Equal(t, nethttp.StatusNotFound, rec.Code)
	})
}
