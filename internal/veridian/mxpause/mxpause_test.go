package mxpause

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Notifuse/notifuse/internal/domain"
)

type oneDB struct{ db *sql.DB }

func (o oneDB) GetConnection(context.Context, string) (*sql.DB, error) { return o.db, nil }

func mockStore(t *testing.T) (Store, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return Store{WS: oneDB{db}}, mock
}

func pauseRows(suffixes ...string) *sqlmock.Rows {
	r := sqlmock.NewRows([]string{"mx_suffix", "raison", "par", "cree_le"})
	for _, s := range suffixes {
		r.AddRow(s, "filtrage", "ops@veridian.site", time.Now())
	}
	return r
}

func stubMX(t *testing.T, table map[string][]string, calls *int) {
	t.Helper()
	prev := LookupMX
	LookupMX = func(_ context.Context, d string) ([]string, error) {
		if calls != nil {
			*calls++
		}
		if hosts, ok := table[d]; ok {
			return hosts, nil
		}
		return nil, errors.New("nxdomain")
	}
	t.Cleanup(func() { LookupMX = prev })
}

type fakeAuth struct {
	perms domain.UserPermissions
	owner bool
	err   error
}

func (a fakeAuth) AuthenticateUserForWorkspace(ctx context.Context, _ string) (context.Context, *domain.User, *domain.UserWorkspace, error) {
	if a.err != nil {
		return ctx, nil, nil, a.err
	}
	role := "member"
	if a.owner {
		role = "owner"
	}
	return ctx, &domain.User{Email: "ops@veridian.site"}, &domain.UserWorkspace{Role: role, Permissions: a.perms}, nil
}

func TestStore_List(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectQuery("SELECT mx_suffix, raison, par, cree_le FROM veridian_mx_pause").WillReturnRows(pauseRows("buzondecorreo.com", "serviciodecorreo.es"))
	ps, err := s.List(context.Background(), "ws")
	require.NoError(t, err)
	assert.Len(t, ps, 2)
	assert.Equal(t, "buzondecorreo.com", ps[0].Suffix)
}

func TestStore_Set(t *testing.T) {
	s, mock := mockStore(t)
	at := time.Date(2026, 12, 24, 19, 0, 0, 0, time.UTC)
	mock.ExpectQuery("INSERT INTO veridian_mx_pause").WithArgs("serviciodecorreo.es", "filtrage", "ops").WillReturnRows(sqlmock.NewRows([]string{"cree_le"}).AddRow(at))
	got, err := s.Set(context.Background(), "ws", Pause{Suffix: "serviciodecorreo.es", Reason: "filtrage", By: "ops"})
	require.NoError(t, err)
	assert.Equal(t, at, got, "la date de création réelle est rendue")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStore_Delete(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectExec("DELETE FROM veridian_mx_pause").WithArgs("absent.es").WillReturnResult(sqlmock.NewResult(0, 0))
	ok, err := s.Delete(context.Background(), "ws", "absent.es")
	require.NoError(t, err)
	assert.False(t, ok, "une pause absente le dit")
}

func TestNormalizeSuffix(t *testing.T) {
	n, err := NormalizeSuffix(" .ServicioDeCorreo.ES. ")
	require.NoError(t, err)
	assert.Equal(t, "serviciodecorreo.es", n)
	for _, bad := range []string{"", "es", "*.es", "a b.es", "-x.es"} {
		_, err := NormalizeSuffix(bad)
		assert.Error(t, err, bad)
	}
}

func TestMatchSuffix(t *testing.T) {
	assert.True(t, MatchSuffix("mx.serviciodecorreo.es.", "serviciodecorreo.es"))
	assert.True(t, MatchSuffix("serviciodecorreo.es", "serviciodecorreo.es"))
	assert.False(t, MatchSuffix("mx.notserviciodecorreo.es", "serviciodecorreo.es"), "étiquette entière seulement")
	assert.False(t, MatchSuffix("mx.serviciodecorreo.es.evil.com", "serviciodecorreo.es"))
}

// Le cas d'ilumphotos : un domaine dont le MX est chez l'hébergeur en pause est retenu ; un autre non.
func TestChecker_PausedMX(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectQuery("SELECT mx_suffix").WillReturnRows(pauseRows("serviciodecorreo.es"))
	stubMX(t, map[string][]string{"floristeria.es": {"mx.serviciodecorreo.es."}, "gmail.com": {"gmail-smtp-in.l.google.com."}}, nil)
	c := NewChecker(s)
	sfx, mx, err := c.PausedMX(context.Background(), "ws", "Floristeria.ES")
	require.NoError(t, err)
	assert.Equal(t, "serviciodecorreo.es", sfx)
	assert.Equal(t, "mx.serviciodecorreo.es", mx)
	sfx, _, err = c.PausedMX(context.Background(), "ws", "gmail.com")
	require.NoError(t, err)
	assert.Empty(t, sfx)
	sfx, _, err = c.PausedMX(context.Background(), "ws", "introuvable.es")
	require.NoError(t, err)
	assert.Empty(t, sfx, "une panne DNS ne met rien en pause")
}

// Aucune pause dans l'espace : aucune résolution DNS, et les pauses restent en cache une minute.
func TestNewChecker_NoPauseNoDNSAndCached(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectQuery("SELECT mx_suffix").WillReturnRows(pauseRows())
	calls := 0
	stubMX(t, map[string][]string{}, &calls)
	c := NewChecker(s)
	for i := 0; i < 3; i++ {
		sfx, _, err := c.PausedMX(context.Background(), "ws", "x.es")
		require.NoError(t, err)
		assert.Empty(t, sfx)
	}
	assert.Equal(t, 0, calls)
	require.NoError(t, mock.ExpectationsWereMet(), "une seule lecture de la table en une minute")
}

func TestChecker_Invalidate(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectQuery("SELECT mx_suffix").WillReturnRows(pauseRows())
	mock.ExpectQuery("SELECT mx_suffix").WillReturnRows(pauseRows("serviciodecorreo.es"))
	stubMX(t, map[string][]string{"f.es": {"mx.serviciodecorreo.es"}}, nil)
	c := NewChecker(s)
	sfx, _, _ := c.PausedMX(context.Background(), "ws", "f.es")
	assert.Empty(t, sfx)
	c.Invalidate("ws")
	sfx, _, _ = c.PausedMX(context.Background(), "ws", "f.es")
	assert.Equal(t, "serviciodecorreo.es", sfx, "une pause posée est vue tout de suite après Invalidate")
}

func TestValidationError_Error(t *testing.T) {
	assert.Equal(t, "x", (&ValidationError{Msg: "x"}).Error())
}

func TestNewService_ListNeedsRead(t *testing.T) {
	s, _ := mockStore(t)
	svc := NewService(fakeAuth{}, s, NewChecker(s))
	_, err := svc.List(context.Background(), "ws")
	require.Error(t, err, "un membre sans droit de lecture ne lit pas les pauses")
	_, err = svc.List(context.Background(), "")
	var ve *ValidationError
	assert.ErrorAs(t, err, &ve)
}

func TestService_List(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectQuery("SELECT mx_suffix").WillReturnRows(pauseRows("serviciodecorreo.es"))
	svc := NewService(fakeAuth{perms: domain.UserPermissions{domain.PermissionResourceWorkspace: {Read: true}}}, s, NewChecker(s))
	ps, err := svc.List(context.Background(), "ws")
	require.NoError(t, err)
	assert.Len(t, ps, 1)
}

func TestService_Set(t *testing.T) {
	s, mock := mockStore(t)
	svc := NewService(fakeAuth{perms: domain.UserPermissions{domain.PermissionResourceWorkspace: {Read: true}}}, s, NewChecker(s))
	_, err := svc.Set(context.Background(), "ws", "serviciodecorreo.es", "")
	require.Error(t, err, "écrire exige le droit d'écriture")

	svc = NewService(fakeAuth{owner: true}, s, NewChecker(s))
	_, err = svc.Set(context.Background(), "ws", "es", "")
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "un TLD seul est refusé")

	mock.ExpectQuery("INSERT INTO veridian_mx_pause").WithArgs("mx.serviciodecorreo.es", "relais refusé", "ops@veridian.site").WillReturnRows(sqlmock.NewRows([]string{"cree_le"}).AddRow(time.Now()))
	p, err := svc.Set(context.Background(), "ws", "MX.ServicioDeCorreo.es", "relais refusé")
	require.NoError(t, err)
	assert.False(t, p.CreatedAt.IsZero(), "la réponse porte la date de création")
	assert.Equal(t, "mx.serviciodecorreo.es", p.Suffix, "le suffixe est gardé tel que normalisé")
}

func TestService_Delete(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectExec("DELETE FROM veridian_mx_pause").WithArgs("serviciodecorreo.es").WillReturnResult(sqlmock.NewResult(0, 0))
	svc := NewService(fakeAuth{owner: true}, s, NewChecker(s))
	assert.ErrorIs(t, svc.Delete(context.Background(), "ws", "serviciodecorreo.es"), ErrNotFound)
}
