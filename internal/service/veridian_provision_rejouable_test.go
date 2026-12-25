package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Provision rejouable (Hub, recalage de la préprod, 25/12/2026) : l'utilisateur technique de la clé d'un espace perdu
// survit à l'espace, et la provision échouait en 500 (« create api key: this user already exists »).

const cleDeProvision = "veridian-api-e2ealms4i69qs@notifuse.app.veridian.site"

// La clé d'un espace disparu (aucune appartenance) est retirée, puis la clé est recréée sous le même préfixe.
func TestFreeProvisionAPIKeyPrefix_OrphanKeyIsRemoved(t *testing.T) {
	svc, m := newVeridianServiceSansCleLibre(t)
	ctx := context.Background()
	m.userRepo.EXPECT().GetUserByEmail(ctx, cleDeProvision).Return(&domain.User{ID: "u-cle", Email: cleDeProvision, Type: domain.UserTypeAPIKey}, nil)
	m.workspaceRepo.EXPECT().GetUserWorkspaces(ctx, "u-cle").Return(nil, nil)
	m.userRepo.EXPECT().Delete(ctx, "u-cle").Return(nil)
	assert.Equal(t, "veridian-api-e2ealms4i69qs", svc.freeProvisionAPIKeyPrefix(ctx, "e2ealms4i69qs", "veridian-api-e2ealms4i69qs"))
}

// Personne à cette adresse : la voie habituelle, rien n'est supprimé.
func TestFreeProvisionAPIKeyPrefix_FreeAddress(t *testing.T) {
	svc, m := newVeridianServiceSansCleLibre(t)
	ctx := context.Background()
	m.userRepo.EXPECT().GetUserByEmail(ctx, cleDeProvision).Return(nil, &domain.ErrUserNotFound{Message: "user not found"})
	assert.Equal(t, "veridian-api-e2ealms4i69qs", svc.freeProvisionAPIKeyPrefix(ctx, "e2ealms4i69qs", "veridian-api-e2ealms4i69qs"))
}

// Une clé encore rattachée (peut-être utilisée), un compte humain, ou une lecture en échec : rien n'est supprimé, le
// préfixe reçoit un suffixe unique.
func TestFreeProvisionAPIKeyPrefix_NeverDeletesALiveKey(t *testing.T) {
	for nom, monte := range map[string]func(m *veridianServiceMocks, ctx context.Context){
		"clé rattachée à un espace": func(m *veridianServiceMocks, ctx context.Context) {
			m.userRepo.EXPECT().GetUserByEmail(ctx, cleDeProvision).Return(&domain.User{ID: "u-cle", Type: domain.UserTypeAPIKey}, nil)
			m.workspaceRepo.EXPECT().GetUserWorkspaces(ctx, "u-cle").Return([]*domain.UserWorkspace{{UserID: "u-cle", WorkspaceID: "e2ealms4i69qs"}}, nil)
		},
		"compte humain à cette adresse": func(m *veridianServiceMocks, ctx context.Context) {
			m.userRepo.EXPECT().GetUserByEmail(ctx, cleDeProvision).Return(&domain.User{ID: "u-humain", Type: domain.UserTypeUser}, nil)
		},
		"appartenances illisibles": func(m *veridianServiceMocks, ctx context.Context) {
			m.userRepo.EXPECT().GetUserByEmail(ctx, cleDeProvision).Return(&domain.User{ID: "u-cle", Type: domain.UserTypeAPIKey}, nil)
			m.workspaceRepo.EXPECT().GetUserWorkspaces(ctx, "u-cle").Return(nil, errors.New("db down"))
		},
		"suppression en échec": func(m *veridianServiceMocks, ctx context.Context) {
			m.userRepo.EXPECT().GetUserByEmail(ctx, cleDeProvision).Return(&domain.User{ID: "u-cle", Type: domain.UserTypeAPIKey}, nil)
			m.workspaceRepo.EXPECT().GetUserWorkspaces(ctx, "u-cle").Return(nil, nil)
			m.userRepo.EXPECT().Delete(ctx, "u-cle").Return(errors.New("db down"))
		},
	} {
		t.Run(nom, func(t *testing.T) {
			svc, m := newVeridianServiceSansCleLibre(t)
			ctx := context.Background()
			monte(m, ctx)
			m.userRepo.EXPECT().Delete(gomock.Any(), gomock.Any()).Times(0).Return(nil)
			got := svc.freeProvisionAPIKeyPrefix(ctx, "e2ealms4i69qs", "veridian-api-e2ealms4i69qs")
			require.True(t, strings.HasPrefix(got, "veridian-api-e2ealms4i69qs-r"), got)
			assert.NotEqual(t, "veridian-api-e2ealms4i69qs", got)
		})
	}
}

// Une ligne de plan sans espace (robertstagingtest177) : le statut dit 404 pour que le Hub recrée l'espace.
func TestVeridianService_GetStatus_PlanWithoutWorkspaceIsNotFound(t *testing.T) {
	svc, m := newVeridianServiceSansCleLibre(t)
	ctx := context.Background()
	m.planRepo.EXPECT().Get(ctx, "robertstagingtest177").Return(&domain.VeridianPlan{WorkspaceID: "robertstagingtest177", Plan: "free"}, nil)
	m.workspaceRepo.EXPECT().GetByID(ctx, "robertstagingtest177").Return(nil, &domain.ErrWorkspaceNotFound{WorkspaceID: "robertstagingtest177"})
	_, err := svc.GetStatus(ctx, "robertstagingtest177")
	require.Error(t, err)
	assert.True(t, errors.Is(err, sql.ErrNoRows), "le gestionnaire le rend en 404 tenant_not_found : %v", err)
}

// Un espace en suppression douce garde sa réponse (deleted_at), sans lecture de l'espace.
func TestVeridianService_GetStatus_SoftDeletedKeepsItsAnswer(t *testing.T) {
	svc, m := newVeridianServiceSansCleLibre(t)
	ctx := context.Background()
	at := time.Now()
	m.planRepo.EXPECT().Get(ctx, "parti").Return(&domain.VeridianPlan{WorkspaceID: "parti", Plan: "free", DeletedAt: &at}, nil)
	m.workspaceRepo.EXPECT().GetByID(gomock.Any(), gomock.Any()).Times(0)
	resp, err := svc.GetStatus(ctx, "parti")
	require.NoError(t, err)
	assert.Equal(t, &at, resp.DeletedAt)
}
