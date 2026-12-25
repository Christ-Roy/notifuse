package veridian

import (
	"context"
	"time"

	"github.com/Notifuse/notifuse/internal/veridian/journaldecisions"
)

// V99 (25/12/2026, fiche 62) : journal des décisions partitionné par semaine, pour que la conservation rende la place
// au disque (un DELETE ne la rend pas). Expand seulement : une table neuve, sa partition de secours et les semaines à
// venir. L'ancienne veridian_send_decisions reste intacte (le tag précédent y écrit encore) ; son retrait est un
// CONTRACT à part, avec l'accord de Robert.
func init() {
	Register(Spec{Number: 99, Lot: "Journal", Name: "journal_decisions", Workspace: journaldecisions.SchemaStatements,
		WorkspaceFunc: func(ctx context.Context, _ string, db Executor) error {
			return journaldecisions.Ensure(ctx, db, time.Now(), journaldecisions.Ahead)
		}})
}
