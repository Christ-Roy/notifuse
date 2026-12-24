// Package suppression dit si une adresse est morte (rebond dur) ou plaignante dans un espace, toutes
// listes et tous envois confondus, pour la garde finale de la file (queue.SetVeridianSuppressionChecker).
//
// Pourquoi (24/12/2026) : un rebond dur n'était reporté que sur la ligne de liste du message rebondi,
// et une séquence sans liste passait la garde. 9 relances sont parties en décembre vers des adresses
// déjà en rebond dur. Même définition que le réservoir (rebond dur = bounce_type « hard… ») : un
// rebond temporaire ne bloque pas.
package suppression

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Notifuse/notifuse/internal/service/queue"
	"github.com/Notifuse/notifuse/internal/veridian/platform"
)

// Connector ouvre la base d'un espace.
type Connector interface {
	GetConnection(ctx context.Context, workspaceID string) (*sql.DB, error)
}

// Checker lit les rebonds durs et plaintes d'une adresse dans la base de l'espace.
type Checker struct{ WS Connector }

// suppressedSQL : « complained » prime sur « bounced ». Index utilisés : contact_lists (email),
// message_history (contact_email).
const suppressedSQL = `
	SELECT reason FROM (
		SELECT CASE status WHEN 'complained' THEN 'complained' ELSE 'bounced' END AS reason
		  FROM contact_lists WHERE email = $1 AND status IN ('bounced', 'complained')
		UNION ALL
		SELECT CASE WHEN complained_at IS NOT NULL THEN 'complained' ELSE 'bounced' END
		  FROM message_history WHERE contact_email = $1
		   AND (complained_at IS NOT NULL OR (bounced_at IS NOT NULL AND bounce_type ILIKE 'hard%'))
	) s ORDER BY CASE reason WHEN 'complained' THEN 0 ELSE 1 END LIMIT 1`

// Suppressed rend « complained », « bounced » ou "".
func (c Checker) Suppressed(ctx context.Context, workspaceID, email string) (string, error) {
	db, err := c.WS.GetConnection(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	var reason string
	err = db.QueryRowContext(ctx, suppressedSQL, email).Scan(&reason)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return reason, err
}

func init() {
	platform.Register(platform.Capability{Name: "suppression", Wire: func(h platform.Host) error {
		repo := h.WorkspaceRepository()
		if repo == nil {
			return nil // assemblage de test sans dépôt
		}
		queue.SetVeridianSuppressionChecker(Checker{WS: repo})
		return nil
	}})
}
