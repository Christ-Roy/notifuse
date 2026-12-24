package queue

import (
	"context"
	"errors"
	"testing"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAutoPause struct {
	paused bool
	err    error
	asked  []string
}

func (f *fakeAutoPause) Evaluate(_ context.Context, ws, auto string) (bool, string, error) {
	f.asked = append(f.asked, ws+"/"+auto)
	return f.paused, "arrêt automatique : 3 non-remises définitives sur 25 envois", f.err
}

// Séquence coupée : l'entrée ne part pas, le journal porte automation_paused et le détail. Évaluation en échec : le
// fusible laisse passer. Hors séquence ou profil transactionnel : rien n'est évalué.
func TestSetVeridianAutoPauseChecker_TrippedSequenceStops(t *testing.T) {
	env := newFMEnv(t)
	ws := &domain.Workspace{ID: "ws-1", Settings: domain.WorkspaceSettings{TransactionalEmailProviderID: "int-tx"}}
	entry := fmEntry("j0a", "tpl-a")

	assert.True(t, env.worker.veridianAutoPauseGate(ws, entry), "rien de branché")

	f := &fakeAutoPause{paused: true}
	SetVeridianAutoPauseChecker(f)
	t.Cleanup(func() { SetVeridianAutoPauseChecker(nil) })

	assert.False(t, env.worker.veridianAutoPauseGate(ws, entry))
	require.Len(t, env.journal.rows, 1)
	assert.Equal(t, domain.VeridianReasonAutomationPaused, env.journal.rows[0].Reason)
	assert.Contains(t, env.journal.rows[0].Detail, "25 envois")
	assert.Equal(t, []string{"ws-1/" + fmAuto}, f.asked)
	assert.Empty(t, env.exits, "aucun contact ne sort de la séquence")

	f.paused, f.err = false, errors.New("db down")
	assert.True(t, env.worker.veridianAutoPauseGate(ws, entry), "fusible : une évaluation en échec laisse passer")

	f.asked = nil
	b := vgEntry(domain.EmailQueueSourceBroadcast)
	assert.True(t, env.worker.veridianAutoPauseGate(ws, b), "campagne : hors périmètre")
	tx := fmEntry("j0a", "tpl-a")
	tx.IntegrationID = "int-tx"
	assert.True(t, env.worker.veridianAutoPauseGate(ws, tx), "profil transactionnel")
	assert.Empty(t, f.asked)
}
