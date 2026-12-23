package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/domain/mocks"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVeridianEmailProfileOverviewRepository(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil)
	// Jour de compte Europe/Paris du 8 octobre 2026 (heure d'ete, UTC+2) : du 7 a
	// 22h00 UTC inclus au 8 a 22h00 UTC exclu, compteurs de la date civile 2026-10-08.
	paris, err := time.LoadLocation("Europe/Paris")
	require.NoError(t, err)
	day := domain.VeridianDayAt(time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC), paris)
	// Même filtre que les COUNT des portes du worker : envois du jour de compte, failed_at IS NULL.
	mock.ExpectQuery(`(?s)FROM message_history\s+WHERE sent_at >= \$1 AND sent_at < \$2 AND failed_at IS NULL\s+GROUP BY`).
		WithArgs(time.Date(2026, 10, 7, 22, 0, 0, 0, time.UTC), time.Date(2026, 10, 8, 22, 0, 0, 0, time.UTC)).
		WillReturnRows(sqlmock.NewRows([]string{"profile", "sender", "class", "type", "n"}).
			AddRow("p1", "hello@envoi.example", "google", "", 4).
			AddRow("", "notif@envoi.example", "", "transactional", 2))
	mock.ExpectQuery(`(?s)FROM veridian_daily_quota_counters\s+WHERE workspace_id = \$2 AND quota_day = \$1::date`).WithArgs("2026-10-08", "ws1").
		WillReturnRows(sqlmock.NewRows([]string{"kind", "scope", "class", "used"}).
			AddRow("profile", "p1", "", 5).
			AddRow("provider_class", "envoi.example", "google", 4))
	repo := NewVeridianEmailProfileOverviewRepository(workspaceRepo)
	rows, counters, err := repo.GetPlanObservations(context.Background(), "ws1", day)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, 4, rows[0].Accepted)
	assert.Equal(t, "google", rows[0].ProviderClass)
	assert.Equal(t, "transactional", rows[1].MessageType)
	require.Len(t, counters, 2)
	assert.Equal(t, 5, counters[0].Used)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestNewVeridianEmailProfileOverviewRepositoryRetainsWorkspaceRepository(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	repo := NewVeridianEmailProfileOverviewRepository(workspaceRepo)
	concrete, ok := repo.(*veridianEmailProfileOverviewRepository)
	require.True(t, ok)
	assert.Same(t, workspaceRepo, concrete.workspaceRepo)
}

func TestVeridianEmailProfileOverviewRepositoryPropagatesQueryErrors(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil)
	mock.ExpectQuery(`FROM message_history`).WillReturnError(assert.AnError)
	repo := NewVeridianEmailProfileOverviewRepository(workspaceRepo)
	_, _, err := repo.GetPlanObservations(context.Background(), "ws1", domain.VeridianDayAt(time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC), nil))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "plan observations")
}

func TestVeridianEmailProfileOverviewRepository_GetTransactionalWatchInput(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil)

	paris, err := time.LoadLocation("Europe/Paris")
	require.NoError(t, err)
	now := time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC)
	day := domain.VeridianDayAt(now, paris)
	previousStart := day.Start.In(paris).AddDate(0, 0, -7).UTC()
	rollingStart := now.AddDate(0, 0, -7)

	// Uniquement les mails transactionnels de CE profil, partis et non echoues.
	mock.ExpectQuery(`(?s)FROM message_history\s+WHERE veridian_profile_id = \$1 AND sent_at >= \$6 AND failed_at IS NULL AND \(veridian_message_type = 'transactional' OR transactional_notification_id IS NOT NULL\)`).
		WithArgs("tx", day.Start.UTC(), day.End.UTC(), previousStart, rollingStart, previousStart).
		WillReturnRows(sqlmock.NewRows([]string{"today", "prev", "d7", "hard", "compl", "policy"}).AddRow(31, 70, 250, 4, 1, 2))

	in, err := NewVeridianEmailProfileOverviewRepository(workspaceRepo).GetTransactionalWatchInput(context.Background(), "ws1", "tx", day, previousStart, rollingStart)
	require.NoError(t, err)
	assert.Equal(t, domain.VeridianTransactionalWatchInput{SentToday: 31, SentPrevious7Days: 70, Sent7d: 250, HardBounces7d: 4, Complaints7d: 1, PolicyRefusals7d: 2}, in)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestVeridianEmailProfileOverviewRepository_GetTransactionalWatchInputErrors(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	day := domain.VeridianDayAt(time.Now(), nil)

	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(nil, errors.New("no db"))
	_, err := NewVeridianEmailProfileOverviewRepository(workspaceRepo).GetTransactionalWatchInput(context.Background(), "ws1", "tx", day, time.Now(), time.Now())
	require.Error(t, err)

	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	workspaceRepo = mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil)
	mock.ExpectQuery(`FROM message_history`).WillReturnError(errors.New("boom"))
	_, err = NewVeridianEmailProfileOverviewRepository(workspaceRepo).GetTransactionalWatchInput(context.Background(), "ws1", "tx", day, time.Now(), time.Now())
	require.Error(t, err)
}

func TestVeridianEmailProfileOverviewRepository_GetDueStock(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil)
	until := time.Date(2026, 10, 8, 17, 0, 0, 0, time.UTC)
	expectDueStockFingerprint(mock, "e1")
	// Même prédicat « dû » que FetchPending, sans les entrées en pause, plus les séquences.
	mock.ExpectQuery(`(?s)FROM email_queue q.*q\.status = 'pending'.*q\.status = 'failed' AND q\.attempts < q\.max_attempts.*q\.status = 'processing'.*next_retry_at IS NULL OR q\.next_retry_at < \$1.*UNION ALL.*FROM contact_automations ca.*a\.status = 'live'.*IN \('email', 'delay'\)`).
		WithArgs(until).
		WillReturnRows(sqlmock.NewRows([]string{"tag", "domain", "n"}).
			AddRow("ovh", "client.fr", 3).
			AddRow("", "gmail.com", 2).
			AddRow("", "inconnu.example", 4))
	repo := NewVeridianEmailProfileOverviewRepository(workspaceRepo)
	rows, err := repo.GetDueStock(context.Background(), "ws1", until)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	byClass := domain.VeridianStockByClass(rows)
	assert.Equal(t, 3, byClass["ovh"], "étiquette canonique")
	assert.Equal(t, 2, byClass["google"], "sans étiquette : classification par suffixe")
	assert.Equal(t, 4, byClass["corporate"], "sans étiquette ni suffixe connu")
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestVeridianEmailProfileOverviewRepository_GetDueStockPropagatesErrors(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil)
	expectDueStockFingerprint(mock, "e1")
	mock.ExpectQuery(`FROM email_queue q`).WillReturnError(assert.AnError)
	_, err := NewVeridianEmailProfileOverviewRepository(workspaceRepo).GetDueStock(context.Background(), "ws1", time.Now())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "due stock")
}

const dueStockHeavySQL = `(?s)FROM email_queue q.*UNION ALL.*FROM contact_automations ca`

func expectDueStockFingerprint(mock sqlmock.Sqlmock, value string) {
	mock.ExpectQuery(`veridian_due_stock_empreinte`).
		WillReturnRows(sqlmock.NewRows([]string{"fp"}).AddRow(value))
}

func expectDueStockHeavy(mock sqlmock.Sqlmock, n int) {
	mock.ExpectQuery(dueStockHeavySQL).
		WillReturnRows(sqlmock.NewRows([]string{"tag", "domain", "n"}).AddRow("ovh", "client.fr", n))
}

// Le stock dû se relit en cache tant que rien n'a bougé : le second appel ne relance pas la requête
// lourde (23/12 : ~250 ms par appel sur greenbeamcraft).
func TestVeridianEmailProfileOverviewRepository_GetDueStockCacheSansChangement(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil).Times(2)
	until := time.Date(2026, 10, 8, 22, 0, 0, 0, time.UTC)
	expectDueStockFingerprint(mock, "e1")
	expectDueStockHeavy(mock, 3)
	expectDueStockFingerprint(mock, "e1")
	repo := NewVeridianEmailProfileOverviewRepository(workspaceRepo)
	first, err := repo.GetDueStock(context.Background(), "ws1", until)
	require.NoError(t, err)
	second, err := repo.GetDueStock(context.Background(), "ws1", until)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.NoError(t, mock.ExpectationsWereMet(), "le second appel ne doit lire que l'empreinte")
}

// Une action de l'utilisateur (diffusion lancée, contact inscrit, pause) change l'empreinte : le
// calcul repart tout de suite, l'écran ne montre pas un stock d'avant l'action.
func TestVeridianEmailProfileOverviewRepository_GetDueStockRecalculeApresAction(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil).Times(2)
	until := time.Date(2026, 10, 8, 22, 0, 0, 0, time.UTC)
	expectDueStockFingerprint(mock, "e1")
	expectDueStockHeavy(mock, 3)
	expectDueStockFingerprint(mock, "e2")
	expectDueStockHeavy(mock, 40)
	repo := NewVeridianEmailProfileOverviewRepository(workspaceRepo)
	_, err := repo.GetDueStock(context.Background(), "ws1", until)
	require.NoError(t, err)
	rows, err := repo.GetDueStock(context.Background(), "ws1", until)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 40, rows[0].Count)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// Au-delà de 30 s, ou pour un autre horizon, le cache ne sert pas, même sans changement visible.
func TestVeridianEmailProfileOverviewRepository_GetDueStockCacheExpire(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil).Times(3)
	until := time.Date(2026, 10, 8, 22, 0, 0, 0, time.UTC)
	clock := time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC)
	repo := NewVeridianEmailProfileOverviewRepository(workspaceRepo).(*veridianEmailProfileOverviewRepository)
	repo.now = func() time.Time { return clock }
	expectDueStockFingerprint(mock, "e1")
	expectDueStockHeavy(mock, 3)
	_, err := repo.GetDueStock(context.Background(), "ws1", until)
	require.NoError(t, err)
	clock = clock.Add(veridianDueStockCacheTTL)
	expectDueStockFingerprint(mock, "e1")
	expectDueStockHeavy(mock, 4)
	rows, err := repo.GetDueStock(context.Background(), "ws1", until)
	require.NoError(t, err)
	assert.Equal(t, 4, rows[0].Count, "30 s écoulées : recalcul")
	expectDueStockFingerprint(mock, "e1")
	expectDueStockHeavy(mock, 5)
	rows, err = repo.GetDueStock(context.Background(), "ws1", until.Add(24*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 5, rows[0].Count, "autre horizon (jour suivant) : recalcul")
	assert.NoError(t, mock.ExpectationsWereMet())
}

// Une empreinte illisible ne bloque rien : le calcul complet fait foi et rien n'est gardé.
func TestVeridianEmailProfileOverviewRepository_GetDueStockSansEmpreinte(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	workspaceRepo := mocks.NewMockWorkspaceRepository(ctrl)
	workspaceRepo.EXPECT().GetConnection(gomock.Any(), "ws1").Return(db, nil).Times(2)
	until := time.Date(2026, 10, 8, 22, 0, 0, 0, time.UTC)
	repo := NewVeridianEmailProfileOverviewRepository(workspaceRepo)
	mock.ExpectQuery(`veridian_due_stock_empreinte`).WillReturnError(assert.AnError)
	expectDueStockHeavy(mock, 3)
	mock.ExpectQuery(`veridian_due_stock_empreinte`).WillReturnError(assert.AnError)
	expectDueStockHeavy(mock, 6)
	_, err := repo.GetDueStock(context.Background(), "ws1", until)
	require.NoError(t, err)
	rows, err := repo.GetDueStock(context.Background(), "ws1", until)
	require.NoError(t, err)
	assert.Equal(t, 6, rows[0].Count)
	assert.NoError(t, mock.ExpectationsWereMet())
}
