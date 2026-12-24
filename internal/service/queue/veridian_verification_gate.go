package queue

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Notifuse/notifuse/internal/domain"
)

// Porte de vérification d'adresse au PREMIER CONTACT commercial (24/12/2026, fiche 117).
//
// Cas : l'automatisation `blogsanimauxj0` (robertbrunon) a été montée directement dans Notifuse, sans passer par le
// verrou d'import d'acquisition (VER-309, `split_by_verification`). 84 premiers contacts sont partis sans aucune
// vérification, 15 non remis (17,9 %). Le verrou d'import ne voit que ce qui passe par l'import : la règle doit vivre
// au dernier endroit par où tout passe, le worker.
//
// Règle : une séquence ou une campagne, par un profil qui n'est pas le transactionnel réservé, vers un contact qui n'a
// JAMAIS reçu de message réussi de cet espace, ne part que si la source de vérification (ODH) admet l'adresse. Une
// relance (J0 déjà livré) n'est pas un premier contact et n'est pas concernée. Le transactionnel ne l'est jamais.
//
// Fermeture par défaut : source injoignable ou illisible, historique illisible, aucun verdict, verdict périmé ou
// refusé → l'entrée RESTE en file, raison stable visible dans `queue.explain`. Jamais un envoi, jamais une sortie de
// séquence : l'envoi repart seul quand le verdict arrive.

// VeridianVerificationDecision : verdict de la source pour une adresse.
type VeridianVerificationDecision struct {
	Admitted bool
	Reason   string // domain.VeridianReasonVerification* si refusée
	Detail   string // lisible, pour le journal des décisions
}

// VeridianVerificationChecker : la règle et sa source (module internal/veridian/verifgate).
type VeridianVerificationChecker interface {
	// Applies : la porte est-elle en service pour cet espace ?
	Applies(workspaceID string) bool
	// Admit : verdict pour l'adresse. Une erreur = source injoignable ou illisible.
	Admit(ctx context.Context, email string) (VeridianVerificationDecision, error)
}

type verificationHolder struct{ c VeridianVerificationChecker }

var verificationChecker atomic.Pointer[verificationHolder]

// SetVeridianVerificationChecker branche (ou retire, avec nil) la porte de vérification.
func SetVeridianVerificationChecker(c VeridianVerificationChecker) {
	if c == nil {
		verificationChecker.Store(nil)
		return
	}
	verificationChecker.Store(&verificationHolder{c: c})
}

const (
	veridianVerificationRetry      = time.Hour       // aucun verdict admis : relu toutes les heures
	veridianVerificationErrorRetry = 5 * time.Minute // source ou historique illisible : nouvel essai
)

// veridianPriorDelivered : le contact a-t-il déjà reçu un e-mail réussi de cet espace (hors l'entrée courante) ?
// Réussi = parti (sent_at), sans échec d'envoi, sans rebond dur ni refus de politique. Un rebond mou compte comme reçu.
func veridianPriorDelivered(history []*domain.MessageHistory, currentMessageID string) bool {
	for _, m := range history {
		if m == nil || m.ID == currentMessageID {
			continue
		}
		if m.Channel != "" && m.Channel != "email" {
			continue
		}
		if m.SentAt == nil || m.FailedAt != nil {
			continue
		}
		if m.BounceType == domain.VeridianBounceTypeHard || m.BounceType == domain.VeridianBounceTypePolicy {
			continue
		}
		if m.BouncedAt != nil && m.BounceType != domain.VeridianBounceTypeSoft {
			continue
		}
		return true
	}
	return false
}

// veridianVerificationGate rend true si l'entrée peut continuer, false si elle a été reportée ici.
func (w *EmailQueueWorker) veridianVerificationGate(workspace *domain.Workspace, entry *domain.EmailQueueEntry) bool {
	h := verificationChecker.Load()
	if h == nil || h.c == nil || workspace == nil || entry == nil || !veridianRelayIsCommercial(entry) {
		return true
	}
	if workspace.VeridianProfileUsageOf(entry.IntegrationID) == domain.VeridianProfileUsageTransactional {
		return true
	}
	if !h.c.Applies(workspace.ID) {
		return true
	}
	email := strings.ToLower(strings.TrimSpace(entry.ContactEmail))
	if email == "" {
		return true // le pré-filtre traite l'adresse vide
	}
	ctx := w.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	if w.messageHistoryRepo == nil {
		w.veridianDeferVerification(workspace, entry, domain.VeridianReasonVerificationUnavailable,
			"historique du contact indisponible : premier contact non prouvé", veridianVerificationErrorRetry)
		return false
	}
	history, _, err := w.messageHistoryRepo.GetByContact(ctx, workspace.ID, workspace.Settings.SecretKey, entry.ContactEmail, veridianThreadLookupLimit, 0)
	if err != nil {
		w.veridianDeferVerification(workspace, entry, domain.VeridianReasonVerificationUnavailable,
			veridianTrim("historique du contact illisible : "+err.Error(), 120), veridianVerificationErrorRetry)
		return false
	}
	if veridianPriorDelivered(history, entry.MessageID) {
		return true // pas un premier contact
	}

	d, err := h.c.Admit(ctx, email)
	if err != nil {
		w.veridianDeferVerification(workspace, entry, domain.VeridianReasonVerificationUnavailable,
			veridianTrim("source de vérification injoignable : "+err.Error(), 120), veridianVerificationErrorRetry)
		return false
	}
	if d.Admitted {
		return true
	}
	reason := d.Reason
	if !domain.VeridianIsVerificationReason(reason) {
		reason = domain.VeridianReasonVerificationMissing
	}
	w.veridianDeferVerification(workspace, entry, reason, d.Detail, veridianVerificationRetry)
	return false
}

func (w *EmailQueueWorker) veridianDeferVerification(workspace *domain.Workspace, entry *domain.EmailQueueEntry, reason, detail string, delay time.Duration) {
	w.logger.WithFields(map[string]interface{}{
		"entry_id":     entry.ID,
		"workspace_id": workspace.ID,
		"source_type":  entry.SourceType,
		"source_id":    entry.SourceID,
		"reason":       reason,
		"retry_in":     delay.String(),
	}).Info("Premier contact sans vérification d'adresse admise : envoi reporté")
	w.veridianDeferEntry(workspace, entry, veridianDeferral{
		Reason:  reason,
		Detail:  detail,
		Profile: entry.IntegrationID,
		Delay:   delay,
	}, nil, func() error {
		if w.queueRepo == nil {
			return errors.New("queue repository absent")
		}
		return w.queueRepo.SetNextRetry(w.ctx, workspace.ID, entry.ID, time.Now().Add(delay))
	})
}
