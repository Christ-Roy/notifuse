package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/domain/mocks"
	pkgmocks "github.com/Notifuse/notifuse/pkg/mocks"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const createTestSecretKey = "test-secret-key-for-profiles-0001"

func newCreateServiceForTest(t *testing.T) (domain.VeridianEmailProfileCreateService, *mocks.MockWorkspaceRepository, *mocks.MockAuthService) {
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)
	repo := mocks.NewMockWorkspaceRepository(ctrl)
	auth := mocks.NewMockAuthService(ctrl)
	log := pkgmocks.NewMockLogger(ctrl)
	log.EXPECT().WithField(gomock.Any(), gomock.Any()).Return(log).AnyTimes()
	log.EXPECT().Error(gomock.Any()).AnyTimes()
	return NewVeridianEmailProfileCreateService(repo, auth, createTestSecretKey, log), repo, auth
}

func expectOwner(auth *mocks.MockAuthService, repo *mocks.MockWorkspaceRepository, role string) {
	auth.EXPECT().AuthenticateUserForWorkspace(gomock.Any(), "ws1").Return(context.Background(), &domain.User{ID: "u1"}, &domain.UserWorkspace{}, nil)
	repo.EXPECT().GetUserWorkspace(gomock.Any(), "u1", "ws1").Return(&domain.UserWorkspace{UserID: "u1", WorkspaceID: "ws1", Role: role}, nil)
}

func gmailRequest() domain.VeridianCreateEmailProfileRequest {
	return domain.VeridianCreateEmailProfileRequest{
		WorkspaceID: "ws1", Type: domain.VeridianCreateProfileTypeGmailAppPassword,
		Name: "Gmail Robert", SenderEmail: "Robert@Gmail.com", SenderName: "Robert",
		AppPassword: "abcd efgh ijkl mnop",
	}
}

func TestVeridianBuildProfileFromRequestGmail(t *testing.T) {
	provider, imap, err := veridianBuildProfileFromRequest(gmailRequest())
	require.NoError(t, err)
	assert.Equal(t, "smtp.gmail.com", provider.SMTP.Host)
	assert.Equal(t, 587, provider.SMTP.Port)
	assert.Equal(t, "robert@gmail.com", provider.SMTP.Username)
	assert.Equal(t, "abcdefghijklmnop", provider.SMTP.Password, "les espaces du mot de passe d'application sont retirés")
	assert.Equal(t, 30, provider.VeridianProfileDailyCap, "plafond Gmail par défaut")
	assert.Equal(t, 1, provider.RateLimitPerMinute)
	require.NotNil(t, imap)
	assert.Equal(t, "imap.gmail.com", imap.Host)
	assert.Equal(t, 993, imap.Port)
	assert.True(t, imap.UseTLS)
	assert.Equal(t, "robert@gmail.com", imap.Username)
	assert.Equal(t, "abcdefghijklmnop", imap.Password)
}

func TestVeridianBuildProfileFromRequestSMTPIMAP(t *testing.T) {
	req := domain.VeridianCreateEmailProfileRequest{
		WorkspaceID: "ws1", Type: domain.VeridianCreateProfileTypeSMTPIMAP,
		SenderEmail: "a@exemple.fr", SMTP: &domain.VeridianCreateProfileSMTP{Host: "smtp.exemple.fr", Port: 465, UseTLS: true, Username: "a", Password: "pw"},
	}
	provider, imap, err := veridianBuildProfileFromRequest(req)
	require.NoError(t, err)
	assert.Nil(t, imap, "IMAP facultatif")
	assert.Equal(t, 60, provider.RateLimitPerMinute)
	req.IMAP = &domain.VeridianCreateProfileIMAP{Host: "imap.exemple.fr", Port: 993, UseTLS: true, Username: "a", Password: "pw"}
	_, imap, err = veridianBuildProfileFromRequest(req)
	require.NoError(t, err)
	assert.Equal(t, "INBOX", imap.Folder)
}

func TestVeridianCreateEmailProfileService(t *testing.T) {
	t.Run("gmail: SMTP et IMAP crees et lies d'un seul Update, secret chiffre et jamais renvoye", func(t *testing.T) {
		svc, repo, auth := newCreateServiceForTest(t)
		expectOwner(auth, repo, "owner")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
		var saved *domain.Workspace
		repo.EXPECT().Update(gomock.Any(), gomock.Any()).Times(1).DoAndReturn(func(_ context.Context, w *domain.Workspace) error {
			saved = w
			return nil
		})

		result, err := svc.CreateEmailProfile(context.Background(), gmailRequest())
		require.NoError(t, err)
		require.NotNil(t, saved)
		require.Len(t, saved.Integrations, 2)

		var email, inbox *domain.Integration
		for i := range saved.Integrations {
			switch saved.Integrations[i].Type {
			case domain.IntegrationTypeEmail:
				email = &saved.Integrations[i]
			case domain.IntegrationTypeIMAP:
				inbox = &saved.Integrations[i]
			}
		}
		require.NotNil(t, email)
		require.NotNil(t, inbox)
		assert.Equal(t, result.IntegrationID, email.ID)
		assert.Equal(t, result.IMAPIntegrationID, inbox.ID)
		assert.Equal(t, inbox.ID, email.EmailProvider.VeridianReturnIMAPIntegrationID, "le lien est posé dans la même écriture")
		assert.Nil(t, email.EmailProvider.VeridianTransportVerifiedAt, "non vérifié tant que le test n'a pas réussi")
		assert.NotEmpty(t, email.EmailProvider.SMTP.EncryptedPassword)
		assert.NotEmpty(t, inbox.IMAPSettings.EncryptedPassword)
		assert.Empty(t, saved.Settings.VeridianMarketingEmailProviderIDs, "le profil naît hors rotation")
		assert.Empty(t, saved.Settings.TransactionalEmailProviderID)

		body, err := json.Marshal(result)
		require.NoError(t, err)
		assert.False(t, strings.Contains(string(body), "abcdefgh"), "le secret n'est jamais renvoyé")
	})

	t.Run("refus pour un non-proprietaire", func(t *testing.T) {
		svc, repo, auth := newCreateServiceForTest(t)
		expectOwner(auth, repo, "member")
		_, err := svc.CreateEmailProfile(context.Background(), gmailRequest())
		var unauthorized *domain.ErrUnauthorized
		require.ErrorAs(t, err, &unauthorized)
	})

	t.Run("mot de passe d'application de mauvaise longueur: rien n'est ecrit", func(t *testing.T) {
		svc, repo, auth := newCreateServiceForTest(t)
		expectOwner(auth, repo, "owner")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
		repo.EXPECT().Update(gomock.Any(), gomock.Any()).Times(0)
		req := gmailRequest()
		req.AppPassword = "trop-court"
		_, err := svc.CreateEmailProfile(context.Background(), req)
		var validation domain.ValidationError
		require.ErrorAs(t, err, &validation)
	})

	t.Run("plafond hors limite Gmail personnel: rien n'est ecrit", func(t *testing.T) {
		svc, repo, auth := newCreateServiceForTest(t)
		expectOwner(auth, repo, "owner")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
		repo.EXPECT().Update(gomock.Any(), gomock.Any()).Times(0)
		req := gmailRequest()
		req.ProfileDailyCap = 5000
		_, err := svc.CreateEmailProfile(context.Background(), req)
		require.Error(t, err)
	})

	t.Run("une erreur d'ecriture est remontee", func(t *testing.T) {
		svc, repo, auth := newCreateServiceForTest(t)
		expectOwner(auth, repo, "owner")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
		repo.EXPECT().Update(gomock.Any(), gomock.Any()).Return(errors.New("db"))
		_, err := svc.CreateEmailProfile(context.Background(), gmailRequest())
		require.Error(t, err)
	})

	t.Run("forme invalide: aucune lecture", func(t *testing.T) {
		svc, _, _ := newCreateServiceForTest(t)
		req := gmailRequest()
		req.Type = "inconnu"
		_, err := svc.CreateEmailProfile(context.Background(), req)
		var validation domain.ValidationError
		require.ErrorAs(t, err, &validation)
	})
}

// Fiche 79 : l'utilisateur d'un workspace cree ses profils avec sa propre cle.
func TestVeridianCreateEmailProfileService_ByAPIKey(t *testing.T) {
	keyAuth := func(auth *mocks.MockAuthService, repo *mocks.MockWorkspaceRepository, perms domain.UserPermissions) {
		auth.EXPECT().AuthenticateUserForWorkspace(gomock.Any(), "ws1").Return(context.Background(), &domain.User{ID: "key1", Type: domain.UserTypeAPIKey}, &domain.UserWorkspace{}, nil)
		repo.EXPECT().GetUserWorkspace(gomock.Any(), "key1", "ws1").Return(&domain.UserWorkspace{UserID: "key1", WorkspaceID: "ws1", Role: "member", Permissions: perms}, nil)
	}

	t.Run("cle avec l'ecriture sur le workspace : profil cree", func(t *testing.T) {
		svc, repo, auth := newCreateServiceForTest(t)
		keyAuth(auth, repo, domain.FullPermissions)
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
		repo.EXPECT().Update(gomock.Any(), gomock.Any()).Times(1).Return(nil)
		result, err := svc.CreateEmailProfile(context.Background(), gmailRequest())
		require.NoError(t, err)
		assert.NotEmpty(t, result.IntegrationID)
	})

	t.Run("cle en lecture seule : refusee, rien n'est lu ni ecrit", func(t *testing.T) {
		svc, repo, auth := newCreateServiceForTest(t)
		keyAuth(auth, repo, domain.UserPermissions{domain.PermissionResourceWorkspace: {Read: true}})
		_, err := svc.CreateEmailProfile(context.Background(), gmailRequest())
		var denied *domain.ErrUnauthorized
		require.ErrorAs(t, err, &denied)
	})

	t.Run("cle d'un autre workspace : refusee par l'authentification", func(t *testing.T) {
		svc, _, auth := newCreateServiceForTest(t)
		auth.EXPECT().AuthenticateUserForWorkspace(gomock.Any(), "ws1").Return(context.Background(), nil, nil, &domain.ErrUnauthorized{Message: "not authorized for this workspace"})
		_, err := svc.CreateEmailProfile(context.Background(), gmailRequest())
		var denied *domain.ErrUnauthorized
		require.ErrorAs(t, err, &denied)
	})
}

// ---- Gmail (Hub) : un profil par boîte reliée, rejouable, pool commercial (VER-289, VER-297, fiche 112) ----

type fauxHubComptes struct {
	comptes []domain.VeridianHubGmailAccount
	err     error
	deco    [][2]string
}

func (f *fauxHubComptes) Comptes(_ context.Context, hubUserID string) (*domain.VeridianHubGmailAccounts, error) {
	if f.err != nil {
		return nil, f.err
	}
	cinq := 5
	return &domain.VeridianHubGmailAccounts{Comptes: f.comptes, Limite: &cinq}, nil
}
func (f *fauxHubComptes) Deconnecter(_ context.Context, u, a string) error {
	f.deco = append(f.deco, [2]string{u, a})
	return nil
}
func (f *fauxHubComptes) Send(context.Context, string, string, []byte, string) error { return nil }

func newHubCreateService(t *testing.T, hub domain.VeridianHubMail) (*veridianEmailProfileCreateService, *mocks.MockWorkspaceRepository, *mocks.MockAuthService) {
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)
	repo := mocks.NewMockWorkspaceRepository(ctrl)
	auth := mocks.NewMockAuthService(ctrl)
	log := pkgmocks.NewMockLogger(ctrl)
	log.EXPECT().WithField(gomock.Any(), gomock.Any()).Return(log).AnyTimes()
	log.EXPECT().Error(gomock.Any()).AnyTimes()
	svc := NewVeridianEmailProfileCreateService(repo, auth, createTestSecretKey, log, hub).(*veridianEmailProfileCreateService)
	return svc, repo, auth
}

func expectHubOwner(auth *mocks.MockAuthService, repo *mocks.MockWorkspaceRepository, hubUserID string) {
	u := &domain.User{ID: "u1"}
	if hubUserID != "" {
		u.HubUserID = &hubUserID
	}
	auth.EXPECT().AuthenticateUserForWorkspace(gomock.Any(), "ws1").Return(context.Background(), u, &domain.UserWorkspace{}, nil)
	repo.EXPECT().GetUserWorkspace(gomock.Any(), "u1", "ws1").Return(&domain.UserWorkspace{UserID: "u1", WorkspaceID: "ws1", Role: "owner"}, nil)
}

func TestVeridianCreateHubGmailProfiles(t *testing.T) {
	deux := []domain.VeridianHubGmailAccount{
		{Email: "r@gmail.com", Type: "gratuit", AccountID: "acc1"},
		{Email: "v@veridian.site", Type: "workspace", AccountID: "acc2"},
		{Email: "x@gmail.com", Type: "gratuit", AccountID: "acc3", NeedsReauth: true},
	}
	req := domain.VeridianCreateEmailProfileRequest{WorkspaceID: "ws1", Type: domain.VeridianCreateProfileTypeGmailHub,
		SenderEmail: "pirate@ailleurs.fr"}

	t.Run("un profil par boîte reliée valide, comptes lus au Hub, hors campagne, une seule écriture", func(t *testing.T) {
		svc, repo, auth := newHubCreateService(t, &fauxHubComptes{comptes: deux})
		expectHubOwner(auth, repo, "hub-1")
		ws := &domain.Workspace{ID: "ws1"}
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(ws, nil)
		var saved *domain.Workspace
		repo.EXPECT().Update(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, w *domain.Workspace) error { saved = w; return nil })
		res, err := svc.CreateEmailProfile(context.Background(), req)
		require.NoError(t, err)
		require.Len(t, res.IntegrationIDs, 2, "la boîte à reconnecter n'est pas créée")
		assert.Equal(t, res.IntegrationIDs[0], res.IntegrationID)
		require.Len(t, saved.Integrations, 2)
		a, b := saved.Integrations[0].EmailProvider, saved.Integrations[1].EmailProvider
		assert.Equal(t, "r@gmail.com", a.Senders[0].Email, "l'adresse vient du Hub, jamais de la requête")
		assert.True(t, a.VeridianIsHubGmailProfile())
		assert.Equal(t, "hub-1", a.VeridianHubUser())
		assert.Equal(t, "acc1", a.VeridianHubAccount())
		assert.Equal(t, "personal", a.VeridianGmailAccountType)
		assert.Equal(t, "workspace", b.VeridianGmailAccountType)
		assert.Equal(t, domain.VeridianGmailDefaultDailyCap, a.VeridianProfileDailyCap)
		assert.Empty(t, a.SMTP.Password, "aucun secret dans un profil Hub")
		assert.Empty(t, saved.Settings.VeridianMarketingEmailProviderIDs, "relier une boîte ne l'ajoute à aucune campagne")
	})

	t.Run("rejeu : les boîtes déjà profilées ne sont pas dupliquées et rien n'est écrit", func(t *testing.T) {
		svc, repo, auth := newHubCreateService(t, &fauxHubComptes{comptes: deux[:1]})
		expectHubOwner(auth, repo, "hub-1")
		existant := domain.Integration{ID: "p-exist", Type: domain.IntegrationTypeEmail, EmailProvider: domain.EmailProvider{
			Kind: domain.EmailProviderKindSMTP, SMTP: &domain.SMTPSettings{Host: domain.VeridianHubGmailHost, VeridianHubUserID: "hub-1", VeridianHubMailAccountID: "acc1"}}}
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1", Integrations: []domain.Integration{existant}}, nil)
		res, err := svc.CreateEmailProfile(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, "p-exist", res.IntegrationID)
		assert.Empty(t, res.IntegrationIDs)
	})

	t.Run("refus clairs : aucune boîte, personne sans Hub, Hub injoignable, serveur sans Hub", func(t *testing.T) {
		svc, repo, auth := newHubCreateService(t, &fauxHubComptes{})
		expectHubOwner(auth, repo, "hub-1")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
		_, err := svc.CreateEmailProfile(context.Background(), req)
		var v domain.ValidationError
		require.ErrorAs(t, err, &v)
		assert.Contains(t, v.Message, "Connecter Gmail")

		svc, repo, auth = newHubCreateService(t, &fauxHubComptes{comptes: deux})
		expectHubOwner(auth, repo, "")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
		_, err = svc.CreateEmailProfile(context.Background(), req)
		require.ErrorAs(t, err, &v)
		assert.Contains(t, v.Message, "Hub")

		svc, repo, auth = newHubCreateService(t, &fauxHubComptes{err: domain.ErrHubMailUnavailable})
		expectHubOwner(auth, repo, "hub-1")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
		_, err = svc.CreateEmailProfile(context.Background(), req)
		require.ErrorAs(t, err, &v)

		plain, repo2, auth2 := newCreateServiceForTest(t)
		expectHubOwner(auth2, repo2, "hub-1")
		repo2.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
		_, err = plain.CreateEmailProfile(context.Background(), req)
		require.ErrorAs(t, err, &v)
		assert.Contains(t, v.Message, "indisponible")
	})
}

// 21/12 : relier le Gmail de travail de Robert l'ajoutait d'office à la rotation, et des prospects ont reçu ses campagnes.
// Aucun type de liaison ne touche aux réglages d'envoi, que l'espace ait une rotation, un seul profil par défaut ou rien.
func TestVeridianRelierUneBoiteNeLAjouteAAucuneCampagne(t *testing.T) {
	smtp := gmailRequest()
	smtp.Type, smtp.AppPassword, smtp.GmailAccountType = domain.VeridianCreateProfileTypeSMTPIMAP, "", ""
	smtp.SMTP = &domain.VeridianCreateProfileSMTP{Host: "smtp.exemple.fr", Port: 465, UseTLS: true, Username: "a", Password: "pw"}
	liaisons := map[string]domain.VeridianCreateEmailProfileRequest{
		"gmail_hub":          {WorkspaceID: "ws1", Type: domain.VeridianCreateProfileTypeGmailHub},
		"gmail_app_password": gmailRequest(),
		"smtp_imap":          smtp,
	}
	reglages := map[string]domain.WorkspaceSettings{
		"rotation existante": {VeridianMarketingEmailProviderIDs: []string{"nord", "relai"}, MarketingEmailProviderID: "nord"},
		"profil par défaut":  {MarketingEmailProviderID: "nord"},
		"espace neuf":        {},
	}
	for type_, req := range liaisons {
		for cas, avant := range reglages {
			t.Run(type_+", "+cas, func(t *testing.T) {
				svc, repo, auth := newHubCreateService(t, &fauxHubComptes{comptes: []domain.VeridianHubGmailAccount{
					{Email: "moi@veridian.site", Type: "workspace", AccountID: "acc1"}}})
				expectHubOwner(auth, repo, "hub-1")
				repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1", Settings: avant}, nil)
				var saved *domain.Workspace
				repo.EXPECT().Update(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, w *domain.Workspace) error { saved = w; return nil })
				res, err := svc.CreateEmailProfile(context.Background(), req)
				require.NoError(t, err)
				require.NotNil(t, saved.GetIntegrationByID(res.IntegrationID), "la boîte est bien reliée")
				assert.Equal(t, avant.VeridianMarketingEmailProviderIDs, saved.Settings.VeridianMarketingEmailProviderIDs)
				assert.Equal(t, avant.MarketingEmailProviderID, saved.Settings.MarketingEmailProviderID)
				assert.Empty(t, saved.Settings.TransactionalEmailProviderID)
				assert.NotEqual(t, domain.VeridianProfileUsageCommercial, saved.VeridianProfileUsageOf(res.IntegrationID))
			})
		}
	}
}

func TestVeridianGmailAccountsEtDeconnexion(t *testing.T) {
	hubProfil := domain.Integration{ID: "p1", Type: domain.IntegrationTypeEmail, EmailProvider: domain.EmailProvider{
		Kind: domain.EmailProviderKindSMTP, SMTP: &domain.SMTPSettings{Host: domain.VeridianHubGmailHost, VeridianHubUserID: "hub-1", VeridianHubMailAccountID: "acc1"}}}
	ws := func() *domain.Workspace {
		return &domain.Workspace{ID: "ws1", Integrations: []domain.Integration{hubProfil}}
	}

	t.Run("liste : boîtes, limite du plan, profil lié", func(t *testing.T) {
		svc, repo, auth := newHubCreateService(t, &fauxHubComptes{comptes: []domain.VeridianHubGmailAccount{{Email: "r@gmail.com", AccountID: "acc1"}, {Email: "z@gmail.com", AccountID: "acc9"}}})
		expectHubOwner(auth, repo, "hub-1")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(ws(), nil)
		res, err := svc.GmailAccounts(context.Background(), domain.VeridianGmailAccountsRequest{WorkspaceID: "ws1"})
		require.NoError(t, err)
		require.Len(t, res.Comptes, 2)
		assert.Equal(t, "p1", res.Comptes[0].IntegrationID)
		assert.Equal(t, "", res.Comptes[1].IntegrationID)
		assert.Equal(t, 5, *res.Limite)
	})

	t.Run("déconnexion : révoque au Hub la boîte du profil, seulement pour la personne qui l'a reliée", func(t *testing.T) {
		hub := &fauxHubComptes{}
		svc, repo, auth := newHubCreateService(t, hub)
		expectHubOwner(auth, repo, "hub-1")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(ws(), nil)
		require.NoError(t, svc.DisconnectGmail(context.Background(), domain.VeridianDisconnectGmailRequest{WorkspaceID: "ws1", IntegrationID: "p1"}))
		assert.Equal(t, [][2]string{{"hub-1", "acc1"}}, hub.deco)

		svc, repo, auth = newHubCreateService(t, hub)
		expectHubOwner(auth, repo, "hub-autre")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(ws(), nil)
		err := svc.DisconnectGmail(context.Background(), domain.VeridianDisconnectGmailRequest{WorkspaceID: "ws1", IntegrationID: "p1"})
		var v domain.ValidationError
		require.ErrorAs(t, err, &v)
		assert.Len(t, hub.deco, 1, "la boîte d'une autre personne n'est jamais révoquée")

		svc, repo, auth = newHubCreateService(t, hub)
		expectHubOwner(auth, repo, "hub-1")
		repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1", Integrations: []domain.Integration{{ID: "smtp", Type: domain.IntegrationTypeEmail,
			EmailProvider: domain.EmailProvider{Kind: domain.EmailProviderKindSMTP, SMTP: &domain.SMTPSettings{Host: "smtp.exemple.fr"}}}}}, nil)
		err = svc.DisconnectGmail(context.Background(), domain.VeridianDisconnectGmailRequest{WorkspaceID: "ws1", IntegrationID: "smtp"})
		require.ErrorAs(t, err, &v)
		assert.Len(t, hub.deco, 1, "un profil SMTP ne se « déconnecte » pas")
	})
}

// Prod, 19/12 : la session de Robert (connecté par le Hub) ne portait pas son hub_user_id, 400 « compte non relié ».
// Le hub_user_id se lit alors en base ; une personne vraiment non reliée reste refusée.
func TestVeridianHubUser_LuEnBaseQuandLaSessionNeLePortePas(t *testing.T) {
	hub := &fauxHubComptes{comptes: []domain.VeridianHubGmailAccount{{Email: "r@gmail.com", AccountID: "acc1"}}}
	svc, repo, auth := newHubCreateService(t, hub)
	svc.SetHubUserResolver(func(_ context.Context, userID string) (string, error) {
		if userID == "u1" {
			return "hub-lu-en-base", nil
		}
		return "", nil
	})
	expectHubOwner(auth, repo, "")
	repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
	res, err := svc.GmailAccounts(context.Background(), domain.VeridianGmailAccountsRequest{WorkspaceID: "ws1"})
	require.NoError(t, err)
	require.Len(t, res.Comptes, 1)

	svc.SetHubUserResolver(func(context.Context, string) (string, error) { return "", nil })
	expectHubOwner(auth, repo, "")
	repo.EXPECT().GetByID(gomock.Any(), "ws1").Return(&domain.Workspace{ID: "ws1"}, nil)
	_, err = svc.GmailAccounts(context.Background(), domain.VeridianGmailAccountsRequest{WorkspaceID: "ws1"})
	var v domain.ValidationError
	require.ErrorAs(t, err, &v)
	assert.Contains(t, v.Message, "non relié")
}
