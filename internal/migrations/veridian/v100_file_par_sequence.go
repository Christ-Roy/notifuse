package veridian

// V100 (25/12/2026, fiche 119) : le dépilage prend un vivier borné PAR SÉQUENCE (source_id), dans l'ordre des
// échéances. Cet index le sert sans parcourir les entrées des autres séquences. Expand seulement : un index partiel sur
// email_queue (au plus 46 000 lignes mesurées en prod le 25/12, construction instantanée).
func init() {
	Register(Spec{Number: 100, Lot: "Depilage", Name: "file_par_sequence", Workspace: []string{
		`CREATE INDEX IF NOT EXISTS idx_email_queue_source_due ON email_queue (source_id, next_retry_at) WHERE status = 'pending'`,
		`CREATE INDEX IF NOT EXISTS idx_email_queue_source_new ON email_queue (source_id, priority, created_at) WHERE status = 'pending' AND next_retry_at IS NULL`,
	}})
}
