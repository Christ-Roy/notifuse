package veridian

// V97 (24/12/2026, fiche 116) : pause des envois commerciaux vers un hébergeur destinataire, désigné par le suffixe de
// ses MX (cas : hébergeur espagnol qui ne répond plus à l'IP d'un relais). Expand seulement : une table neuve.
func init() {
	Register(Spec{Number: 97, Lot: "MXPause", Name: "pause_mx", Workspace: []string{
		`CREATE TABLE IF NOT EXISTS veridian_mx_pause (
			mx_suffix TEXT PRIMARY KEY CHECK (mx_suffix <> '' AND mx_suffix = lower(mx_suffix)),
			raison    TEXT NOT NULL DEFAULT '',
			par       TEXT NOT NULL DEFAULT '',
			cree_le   TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
	}})
}
