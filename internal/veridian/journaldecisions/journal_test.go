package journaldecisions_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Notifuse/notifuse/internal/database"
	veridianmig "github.com/Notifuse/notifuse/internal/migrations/veridian"
	. "github.com/Notifuse/notifuse/internal/veridian/journaldecisions"
	"github.com/Notifuse/notifuse/internal/veridian/testpg"
)

func TestWeekStart_MondayUTC(t *testing.T) {
	jeudi := time.Date(2026, 12, 24, 23, 30, 0, 0, time.FixedZone("CET", 3600))
	assert.Equal(t, time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), WeekStart(jeudi))
	lundi := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, lundi, WeekStart(lundi), "le lundi 00:00 est sa propre semaine")
	dimanche := time.Date(2026, 12, 27, 23, 59, 0, 0, time.UTC)
	assert.Equal(t, lundi, WeekStart(dimanche))
	assert.Equal(t, "veridian_send_journal_s20261221", PartitionName(lundi))
}

func journalDB(t *testing.T) *sql.DB {
	t.Helper()
	return testpg.System(t, func(db *sql.DB) error {
		if err := database.InitializeWorkspaceDatabase(db); err != nil {
			return err
		}
		_, err := veridianmig.Default.ApplyWorkspace(context.Background(), db, "ws")
		return err
	})
}

func count(t *testing.T, db *sql.DB, q string, args ...interface{}) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow(q, args...).Scan(&n))
	return n
}

// La migration V99 pose le journal et ses semaines : une écriture d'aujourd'hui va dans sa semaine, une écriture hors
// des semaines créées ne casse rien (partition de secours).
func TestV99_JournalWritesTodayAndFarAway(t *testing.T) {
	db := journalDB(t)
	now := time.Now()
	ins := func(id string, at time.Time) {
		_, err := db.Exec(`INSERT INTO veridian_send_journal (id, at, contact_email, outcome) VALUES ($1, $2, 'a@x.fr', 'sent')`, id, at)
		require.NoError(t, err)
	}
	ins("today", now)
	ins("loin", now.AddDate(0, 3, 0))
	assert.Equal(t, 1, count(t, db, `SELECT count(*) FROM `+PartitionName(WeekStart(now))+` WHERE id = 'today'`))
	assert.Equal(t, 1, count(t, db, `SELECT count(*) FROM `+Defaut+` WHERE id = 'loin'`))
	assert.Equal(t, Ahead, count(t, db, `SELECT count(*) FROM pg_inherits WHERE inhparent = to_regclass($1)`, Table)-1,
		"les semaines d'avance plus la partition de secours")
	// L'ancienne table V62 n'est plus créée pour une base neuve (25/12/2026, fiche 119).
	assert.Equal(t, 0, count(t, db, `SELECT count(*) FROM pg_class WHERE relname = 'veridian_send_decisions'`))
}

// La conservation retire la semaine échue (et seulement elle), et vide la partition de secours du trop vieux.
func TestMaintain_DropsWeeksPastKeepOnly(t *testing.T) {
	db := journalDB(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	require.NoError(t, Ensure(ctx, db, now.AddDate(0, 0, -60), 9)) // neuf semaines en arrière
	_, err := db.Exec(`INSERT INTO `+Defaut+` (id, at, contact_email, outcome) VALUES ('vieux', $1, 'a@x.fr', 'sent'), ('jeune', $2, 'a@x.fr', 'sent')`,
		now.AddDate(0, 0, -300), now.AddDate(0, 0, 300))
	require.NoError(t, err)

	var want []string
	for i := 0; i < 9; i++ {
		from := WeekStart(now.AddDate(0, 0, -60)).AddDate(0, 0, 7*i)
		if !from.AddDate(0, 0, 7).After(now.Add(-Keep)) {
			want = append(want, PartitionName(from))
		}
	}
	require.NotEmpty(t, want)
	expired, err := Expired(ctx, db, now, Keep)
	require.NoError(t, err)
	assert.ElementsMatch(t, want, expired, "seules les semaines finies depuis plus de 30 jours")

	dropped, err := Maintain(ctx, db, now)
	require.NoError(t, err)
	assert.ElementsMatch(t, expired, dropped)
	for _, name := range dropped {
		assert.Equal(t, 0, count(t, db, `SELECT count(*) FROM pg_class WHERE relname = $1`, name), name)
	}
	// La semaine qui finit il y a moins de 30 jours reste.
	recent := PartitionName(WeekStart(now.Add(-Keep).AddDate(0, 0, 1)))
	assert.Equal(t, 1, count(t, db, `SELECT count(*) FROM pg_class WHERE relname = $1`, recent), recent)
	assert.Equal(t, 0, count(t, db, `SELECT count(*) FROM `+Defaut+` WHERE id = 'vieux'`))
	assert.Equal(t, 1, count(t, db, `SELECT count(*) FROM `+Defaut+` WHERE id = 'jeune'`))
	// Les semaines à venir existent.
	assert.Equal(t, 1, count(t, db, `SELECT count(*) FROM pg_class WHERE relname = $1`, PartitionName(WeekStart(now).AddDate(0, 0, 7*(Ahead-1)))))
}
