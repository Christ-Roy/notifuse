package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/domain/mocks"
)

// Deux copies, une seule élue : seule l'élue demande les contacts à faire avancer. La relève reprend au tour suivant.
func TestAutomationScheduler_DeuxCopiesSeulLeChefOrdonnance(t *testing.T) {
	ctrl := gomock.NewController(t)
	copie := func(appels *int32) *AutomationScheduler {
		repo := mocks.NewMockAutomationRepository(ctrl)
		repo.EXPECT().GetScheduledContactAutomationsGlobal(gomock.Any(), gomock.Any(), 50).
			DoAndReturn(func(context.Context, time.Time, int) ([]*domain.ContactAutomationWithWorkspace, error) {
				atomic.AddInt32(appels, 1)
				return nil, nil
			}).AnyTimes()
		log := setupMockLogger(ctrl)
		return NewAutomationScheduler(&AutomationExecutor{automationRepo: repo, logger: log}, log, time.Minute, 50)
	}
	var appelsA, appelsB int32
	a, b := copie(&appelsA), copie(&appelsB)
	var chefEstA atomic.Bool
	chefEstA.Store(true)
	a.VeridianFollowLeader(func() bool { return chefEstA.Load() })
	b.VeridianFollowLeader(func() bool { return !chefEstA.Load() })
	t.Cleanup(func() { a.VeridianFollowLeader(nil); b.VeridianFollowLeader(nil) })

	ctx := context.Background()
	for i := 0; i < 3; i++ {
		a.processBatch(ctx)
		b.processBatch(ctx)
	}
	assert.Equal(t, int32(3), atomic.LoadInt32(&appelsA), "le chef ordonnance à chaque tour")
	assert.Equal(t, int32(0), atomic.LoadInt32(&appelsB), "l'autre copie n'ordonnance jamais")

	chefEstA.Store(false) // relève
	a.processBatch(ctx)
	b.processBatch(ctx)
	assert.Equal(t, int32(3), atomic.LoadInt32(&appelsA))
	assert.Equal(t, int32(1), atomic.LoadInt32(&appelsB), "la nouvelle élue reprend au tour suivant")
}

// Sans élection branchée (une seule copie, essais), l'ordonnanceur tourne comme avant.
func TestAutomationScheduler_SansElectionOrdonnance(t *testing.T) {
	assert.True(t, (&AutomationScheduler{}).veridianLeads())
}
