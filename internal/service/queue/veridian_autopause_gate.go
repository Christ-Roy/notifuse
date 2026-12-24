package queue

import (
	"context"
	"sync/atomic"

	"github.com/Notifuse/notifuse/internal/domain"
)

// Arrêt automatique d'une séquence commerciale sur ses non-remises (24/12/2026, fiche 118). La règle et la mise en
// pause vivent dans internal/veridian/autopause ; ici, le seul point d'appel : au dépilage d'une entrée de séquence.
//
// Fusible : une évaluation en échec laisse passer (journalisée). Une séquence coupée a toute sa file en pause par le
// chemin natif : `queue.explain` la montre en `automation_paused`, le journal des décisions porte le détail, et la
// ligne « AUTOMATION_AUTO_PAUSED » des journaux est relevée par l'alerte vrd-mail-sequence-coupee.

// VeridianAutoPauseChecker : évalue une séquence et la met en pause si le seuil est franchi.
type VeridianAutoPauseChecker interface {
	Evaluate(ctx context.Context, workspaceID, automationID string) (paused bool, detail string, err error)
}

type autoPauseHolder struct{ c VeridianAutoPauseChecker }

var autoPauseChecker atomic.Pointer[autoPauseHolder]

// SetVeridianAutoPauseChecker branche (ou retire, avec nil) l'arrêt automatique.
func SetVeridianAutoPauseChecker(c VeridianAutoPauseChecker) {
	if c == nil {
		autoPauseChecker.Store(nil)
		return
	}
	autoPauseChecker.Store(&autoPauseHolder{c: c})
}

// veridianAutoPauseGate rend false si la séquence de l'entrée vient d'être coupée (l'entrée est en pause avec elle).
func (w *EmailQueueWorker) veridianAutoPauseGate(workspace *domain.Workspace, entry *domain.EmailQueueEntry) bool {
	h := autoPauseChecker.Load()
	if h == nil || h.c == nil || workspace == nil || entry == nil ||
		entry.SourceType != domain.EmailQueueSourceAutomation || entry.SourceID == "" {
		return true
	}
	if workspace.VeridianProfileUsageOf(entry.IntegrationID) == domain.VeridianProfileUsageTransactional {
		return true
	}
	ctx := w.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	paused, detail, err := h.c.Evaluate(ctx, workspace.ID, entry.SourceID)
	if err != nil {
		w.logger.WithFields(map[string]interface{}{
			"workspace_id": workspace.ID, "automation_id": entry.SourceID, "error": err.Error(),
		}).Warn("Arrêt automatique : évaluation impossible, l'envoi continue (fusible)")
		return true
	}
	if !paused {
		return true
	}
	w.logger.WithFields(map[string]interface{}{
		"workspace_id":  workspace.ID,
		"automation_id": entry.SourceID,
		"detail":        detail,
		"marker":        "AUTOMATION_AUTO_PAUSED",
	}).Warn("AUTOMATION_AUTO_PAUSED : séquence commerciale mise en pause sur ses non-remises")
	if w.decisionLog != nil && w.veridianDecisionLevel(workspace) != domain.VeridianDecisionLogOff {
		trace := w.veridianBuildTrace(workspace, entry, nil, domain.VeridianTraceDecision{
			Outcome: domain.VeridianOutcomeDeferred, Reason: domain.VeridianReasonAutomationPaused, Detail: veridianTrimDetail(detail),
		}, false)
		w.veridianInsertDecision(workspace, entry, domain.VeridianOutcomeDeferred, domain.VeridianReasonAutomationPaused,
			veridianTrimDetail(detail), nil, entry.IntegrationID, false, trace)
	}
	return false
}
