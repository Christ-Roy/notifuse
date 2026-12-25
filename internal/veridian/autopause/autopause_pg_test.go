package autopause

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Notifuse/notifuse/internal/database"
	veridianmig "github.com/Notifuse/notifuse/internal/migrations/veridian"
	"github.com/Notifuse/notifuse/internal/veridian/testpg"
)

func workspaceDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := testpg.DSN(t, "VERIDIAN_AUTOPAUSE_TEST_DSN")
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	name := fmt.Sprintf("autopause_test_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE DATABASE " + pq.QuoteIdentifier(name))
	require.NoError(t, err)
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = admin.Exec("DROP DATABASE " + pq.QuoteIdentifier(name) + " WITH (FORCE)")
		_ = admin.Close()
	})
	require.NoError(t, database.InitializeWorkspaceDatabase(db))
	_, err = veridianmig.Default.ApplyWorkspace(context.Background(), db, "ws")
	require.NoError(t, err)
	return db
}

// Vraie base d'espace : le compte lit les vrais rejets (dur, « Relay access denied » encore en politique), ignore le mou
// et la politique véritable, coupe au-delà du seuil, et repart de zéro après la coupure.
func TestBreaker_RealSchemaCountsAndRearms(t *testing.T) {
	db := workspaceDB(t)
	ins := func(id, bounceType, info string, bounced bool) {
		t.Helper()
		var b interface{}
		if bounced {
			b = time.Now().Add(-time.Minute)
		}
		var bt, si interface{}
		if bounceType != "" {
			bt = bounceType
		}
		if info != "" {
			si = info
		}
		_, err := db.Exec(`INSERT INTO message_history (id, contact_email, template_id, template_version, channel, message_data,
			automation_id, sent_at, bounced_at, bounce_type, status_info) VALUES ($1, $2, 't', 1, 'email', '{}', 'seq', NOW() - interval '1 hour', $3, $4, $5)`,
			id, id+"@x.fr", b, bt, si)
		require.NoError(t, err)
	}
	for i := 0; i < 16; i++ {
		ins(fmt.Sprintf("ok%d", i), "", "", false)
	}
	ins("dur", "HardBounce", "Bounce 5.1.1 smtp; 550 5.1.1 User unknown", true)
	ins("relais", "PolicyBounce", "Bounce 5.7.1 smtp; 554 5.7.1 <a@b.fr>: Relay access", false)
	ins("mou", "SoftBounce", "Bounce 4.2.2 mailbox full", true)
	ins("politique", "PolicyBounce", "Bounce 5.7.1 rejected by rspamd", false)

	b := &Breaker{Cfg: Config{Enabled: true, MinSent: 20, MaxRate: 0.05, AllSpaces: true}, WS: oneDB{db},
		Automations: &fakeAutos{status: "live"}, Queue: &fakeQueue{}, TTL: time.Nanosecond}
	paused, detail, err := b.Evaluate(context.Background(), "ws", "seq")
	require.NoError(t, err)
	assert.True(t, paused, "20 envois, 2 rejets définitifs (10 %%) : coupure")
	assert.Contains(t, detail, "2 non-remises définitives sur 20 envois")
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM veridian_automation_autopause WHERE automation_id = 'seq' AND envois = 20 AND rejets = 2`).Scan(&n))
	assert.Equal(t, 1, n, "coupure écrite")

	// Relancée par un humain : le compte repart de la coupure (aucun envoi depuis), pas de nouvelle coupure.
	b.Automations = &fakeAutos{status: "live"}
	paused, _, err = b.Evaluate(context.Background(), "ws", "seq")
	require.NoError(t, err)
	assert.False(t, paused, "réarmé : le compte repart de la dernière coupure")
}
