package veridian

// V98 (24/12/2026, fiche 118) : coupures automatiques d'une séquence commerciale (non-remises au-delà du seuil). Le
// compte d'une séquence repart de sa dernière coupure. Expand seulement : une table neuve.
func init() {
	Register(Spec{Number: 98, Lot: "ArretAut", Name: "autopause", Workspace: []string{
		`CREATE TABLE IF NOT EXISTS veridian_automation_autopause (
			automation_id VARCHAR(36) NOT NULL,
			coupe_le      TIMESTAMPTZ NOT NULL DEFAULT now(),
			envois        INTEGER NOT NULL CHECK (envois >= 0),
			rejets        INTEGER NOT NULL CHECK (rejets >= 0),
			seuil_pct     NUMERIC(5,2) NOT NULL,
			minimum       INTEGER NOT NULL,
			PRIMARY KEY (automation_id, coupe_le)
		)`,
	}})
}
