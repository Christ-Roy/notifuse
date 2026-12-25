package veridian

import (
	"context"
	"fmt"
)

// V101 (25/12/2026, fiche 101) : la base refuse qu'une même étape d'automatisation mette deux fois en file le mail d'un
// même contact. Cause : à deux copies, l'ordonnanceur des automatisations tournait sur chacune (271 doublons en attente,
// 231 partis deux fois depuis le 27/11). L'ordonnanceur suit désormais l'élection du chef ; cette règle tient même si
// l'élection flanche.
//
// Expand : un index unique partiel sur les entrées vivantes (en attente, en cours) d'une étape connue. Une entrée envoyée
// ou mise de côté sort de l'index : un contact qui revient dans une automatisation plus tard n'est pas bloqué. Avant
// l'index, les doublons encore vivants sont mis de côté (statut paused, raison doublon_deux_copies), le plus ancien reste :
// rien n'est supprimé, et l'index ne peut pas échouer sur un doublon déjà là.
const v101MiseDeCote = `
	WITH g AS (
		SELECT id, row_number() OVER (PARTITION BY source_id, lower(contact_email), node_id ORDER BY created_at, id) AS rn
		FROM email_queue
		WHERE source_type = 'automation' AND node_id IS NOT NULL AND status IN ('pending', 'processing')
	)
	UPDATE email_queue e SET status = 'paused', defer_reason = 'doublon_deux_copies',
	       defer_detail = 'jumeau de deux copies, mis de cote par V101', updated_at = now()
	FROM g WHERE e.id = g.id AND g.rn > 1 AND e.status = 'pending'`

// V101Index : la règle elle-même (exportée pour l'essai d'insertion).
const V101Index = `CREATE UNIQUE INDEX IF NOT EXISTS idx_email_queue_automation_step_live
	ON email_queue (source_id, lower(contact_email), node_id)
	WHERE source_type = 'automation' AND node_id IS NOT NULL AND status IN ('pending', 'processing')`

func init() {
	Register(Spec{Number: 101, Lot: "Doublons", Name: "file_sans_doublon",
		WorkspaceFunc: func(ctx context.Context, _ string, db Executor) error {
			if _, err := db.ExecContext(ctx, v101MiseDeCote); err != nil {
				return fmt.Errorf("V101 mise de côté des doublons : %w", err)
			}
			if err := CheckExpandOnly(V101Index); err != nil {
				return err
			}
			if _, err := db.ExecContext(ctx, V101Index); err != nil {
				return fmt.Errorf("V101 index : %w", err)
			}
			return nil
		}})
}
