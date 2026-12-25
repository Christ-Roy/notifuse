package autopause

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOver(t *testing.T) {
	assert.False(t, Over(19, 19, 20, 0.05), "moins de 20 envois : jamais")
	assert.False(t, Over(20, 1, 20, 0.05), "5 % pile : pas au-delà")
	assert.True(t, Over(20, 2, 20, 0.05), "10 %")
	assert.True(t, Over(84, 15, 20, 0.05), "blogsanimauxj0 : 17,9 %")
	assert.False(t, Over(100, 5, 20, 0.05))
	assert.True(t, Over(100, 6, 20, 0.05))
	assert.False(t, Over(0, 0, 0, 0.05))
}

func TestConfigFromEnv(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	c, err := ConfigFromEnv(get(nil))
	require.NoError(t, err)
	assert.False(t, c.Enabled)
	c, err = ConfigFromEnv(get(map[string]string{envMode: "on", envSpaces: "robertbrunon", envMinSent: "30", envMaxPct: "2,5"}))
	require.NoError(t, err)
	assert.Equal(t, Config{Enabled: true, MinSent: 30, MaxRate: 0.025, Workspaces: map[string]bool{"robertbrunon": true}}, c)
	for _, m := range []map[string]string{{envMode: "oui"}, {envMode: "on", envSpaces: "*", envMinSent: "0"}, {envMode: "on", envSpaces: "*", envMaxPct: "100"}} {
		_, err := ConfigFromEnv(get(m))
		assert.Error(t, err, m)
	}
}

type oneDB struct{ db *sql.DB }

func (o oneDB) GetConnection(context.Context, string) (*sql.DB, error) { return o.db, nil }

type fakeAutos struct {
	status  domain.AutomationStatus
	dropped bool
	updated *domain.Automation
}

func (f *fakeAutos) GetByIDTx(_ context.Context, _ *sql.Tx, _, id string) (*domain.Automation, error) {
	return &domain.Automation{ID: id, Status: f.status}, nil
}
func (f *fakeAutos) DropAutomationTriggerTx(context.Context, *sql.Tx, string, string) error {
	f.dropped = true
	return nil
}
func (f *fakeAutos) UpdateTx(_ context.Context, _ *sql.Tx, _ string, a *domain.Automation) error {
	f.updated = a
	return nil
}

type fakeQueue struct{ paused []string }

func (f *fakeQueue) PauseBySourceTx(_ context.Context, _ *sql.Tx, st domain.EmailQueueSourceType, id string) (int64, error) {
	f.paused = append(f.paused, string(st)+":"+id)
	return 3, nil
}

var now = time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)

func breaker(t *testing.T) (*Breaker, sqlmock.Sqlmock, *fakeAutos, *fakeQueue) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	a, q := &fakeAutos{status: domain.AutomationStatusLive}, &fakeQueue{}
	return &Breaker{Cfg: Config{Enabled: true, MinSent: 20, MaxRate: 0.05, AllSpaces: true}, WS: oneDB{db}, Automations: a, Queue: q,
		Now: func() time.Time { return now }}, mock, a, q
}

func expectCounts(mock sqlmock.Sqlmock, last interface{}, sent, rejected int) {
	mock.ExpectQuery(regexp.QuoteMeta(lastTripSQL)).WithArgs("blogsanimauxj0").
		WillReturnRows(sqlmock.NewRows([]string{"max"}).AddRow(last))
	mock.ExpectQuery(regexp.QuoteMeta(countSQL)).WithArgs("blogsanimauxj0", sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"sent", "rejected"}).AddRow(sent, rejected))
}

// Cas du 24/12 rejoué : 25 envois, 3 rejets (12 %) → la séquence passe en pause par le chemin natif, la coupure est écrite.
func TestBreaker_TripsAboveThresholdByNativePause(t *testing.T) {
	b, mock, autos, q := breaker(t)
	expectCounts(mock, nil, 25, 3)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`SELECT 1 FROM automations WHERE id = $1 FOR UPDATE`)).WithArgs("blogsanimauxj0").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(recordSQL)).WithArgs("blogsanimauxj0", now, 25, 3, 5.0, 20).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	paused, detail, err := b.Evaluate(context.Background(), "robertbrunon", "blogsanimauxj0")
	require.NoError(t, err)
	assert.True(t, paused)
	assert.Contains(t, detail, "3 non-remises définitives sur 25 envois")
	assert.True(t, autos.dropped, "déclencheur retiré")
	require.NotNil(t, autos.updated)
	assert.Equal(t, domain.AutomationStatusPaused, autos.updated.Status)
	assert.Equal(t, []string{"automation:blogsanimauxj0"}, q.paused, "file de la séquence en pause")
	require.NoError(t, mock.ExpectationsWereMet())
}

// Sous le seuil : rien, et la séquence saine n'est pas relue avant le TTL.
func TestBreaker_HealthyIsCachedAndUntouched(t *testing.T) {
	b, mock, autos, _ := breaker(t)
	expectCounts(mock, now.Add(-time.Hour), 40, 2)
	for i := 0; i < 3; i++ {
		paused, _, err := b.Evaluate(context.Background(), "robertbrunon", "blogsanimauxj0")
		require.NoError(t, err)
		assert.False(t, paused)
	}
	assert.False(t, autos.dropped)
	require.NoError(t, mock.ExpectationsWereMet(), "une seule lecture pendant le TTL")
}

// Déjà en pause (un humain, ou l'autre exemplaire) : rien n'est réécrit.
func TestBreaker_NotLiveDoesNothing(t *testing.T) {
	b, mock, autos, q := breaker(t)
	autos.status = domain.AutomationStatusPaused
	expectCounts(mock, nil, 84, 15)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`SELECT 1 FROM automations WHERE id = $1 FOR UPDATE`)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectRollback()
	paused, _, err := b.Evaluate(context.Background(), "robertbrunon", "blogsanimauxj0")
	require.NoError(t, err)
	assert.False(t, paused)
	assert.False(t, autos.dropped)
	assert.Empty(t, q.paused)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestBreaker_ReadErrorAndDisabled(t *testing.T) {
	b, mock, _, _ := breaker(t)
	mock.ExpectQuery(regexp.QuoteMeta(lastTripSQL)).WillReturnError(errors.New("db down"))
	_, _, err := b.Evaluate(context.Background(), "robertbrunon", "blogsanimauxj0")
	assert.Error(t, err)

	b.Cfg.Enabled = false
	paused, _, err := b.Evaluate(context.Background(), "robertbrunon", "blogsanimauxj0")
	assert.NoError(t, err)
	assert.False(t, paused)
	var nilB *Breaker
	paused, _, err = nilB.Evaluate(context.Background(), "a", "b")
	assert.False(t, paused)
	assert.NoError(t, err)
}

// Le compte SQL range « Relay access denied » encore en politique parmi les non-remises, et pas un rebond mou.
func TestCountSQL_DefinitiveRejects(t *testing.T) {
	assert.Contains(t, countSQL, "bounce_type = 'HardBounce'")
	assert.Contains(t, countSQL, "status_info ILIKE '%relay access%'")
	assert.Contains(t, countSQL, "NOT IN ('SoftBounce', 'PolicyBounce')")
	assert.Contains(t, countSQL, "sent_at > $2", "le compte repart de la dernière coupure")
}

// Décision de l'infra (25/12/2026) : robertbrunon seul. Allumé sans espace, l'arrêt reste éteint et le dit ;
// un espace hors liste n'est jamais coupé, même au-delà du seuil.
func TestConfig_WorkspaceScope(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	c, err := ConfigFromEnv(get(map[string]string{envMode: "on"}))
	assert.Error(t, err, "allumé sans espace")
	assert.False(t, c.Enabled)
	c, err = ConfigFromEnv(get(map[string]string{envMode: "on", envSpaces: " robertbrunon , apessai* "}))
	require.NoError(t, err)
	assert.True(t, c.Covers("robertbrunon"))
	assert.True(t, c.Covers("apessai8174603"))
	assert.False(t, c.Covers("guilhemjacquet"), "un espace client n'est pas couvert")
	assert.False(t, c.Covers(""))
	assert.Equal(t, "robertbrunon,apessai*", c.Scope())
	c, err = ConfigFromEnv(get(map[string]string{envMode: "on", envSpaces: "*"}))
	require.NoError(t, err)
	assert.True(t, c.Covers("guilhemjacquet"))
}

func TestBreaker_OutOfScopeWorkspaceIsNeverPaused(t *testing.T) {
	b, mock, _, _ := breaker(t)
	b.Cfg.AllSpaces, b.Cfg.Workspaces = false, map[string]bool{"robertbrunon": true}
	paused, _, err := b.Evaluate(context.Background(), "guilhemjacquet", "seq")
	assert.NoError(t, err)
	assert.False(t, paused)
	assert.NoError(t, mock.ExpectationsWereMet(), "aucune lecture pour un espace hors liste")
}
