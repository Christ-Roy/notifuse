package repository

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/Notifuse/notifuse/internal/domain"
)

type veridianEmailProfileOverviewRepository struct {
	workspaceRepo domain.WorkspaceRepository

	// Cache du stock dû (23/12/2026) : la requête coûte ~250 ms sur un gros espace (parcours de la
	// file joint aux contacts). Un résultat ne resert que si l'empreinte des tables lues n'a pas
	// bougé ET qu'il a moins de veridianDueStockCacheTTL. Une action de l'utilisateur (diffusion,
	// inscription, pause, sortie, automation modifiée, réponse) change l'empreinte : l'écran se
	// recalcule tout de suite, sur n'importe quel exemplaire, puisque l'empreinte vit en base.
	dueMu    sync.Mutex
	dueCache map[string]veridianDueStockEntry
	now      func() time.Time
}

const veridianDueStockCacheTTL = 30 * time.Second

type veridianDueStockEntry struct {
	until       time.Time
	fingerprint string
	at          time.Time
	rows        []domain.VeridianStockRow
}

func NewVeridianEmailProfileOverviewRepository(repo domain.WorkspaceRepository) domain.VeridianEmailProfileOverviewRepository {
	return &veridianEmailProfileOverviewRepository{workspaceRepo: repo, dueCache: map[string]veridianDueStockEntry{}, now: time.Now}
}

// veridianDueStockFingerprintSQL : une lecture de quelques ms (agrégats sans jointure) qui change dès
// qu'une ligne lue par GetDueStock est ajoutée, retirée ou modifiée par une action : file (nombre et
// dernière modification), séquences (nombre, actives, dernière entrée, dernière échéance),
// automations (dernière modification), réponses (nombre).
const veridianDueStockFingerprintSQL = `
		SELECT /* veridian_due_stock_empreinte */
		  (SELECT count(*)::text || '/' || COALESCE(max(updated_at)::text, '') FROM email_queue) || '|' ||
		  (SELECT count(*)::text || '/' || count(*) FILTER (WHERE status = 'active')::text || '/' ||
		          COALESCE(max(entered_at)::text, '') || '/' || COALESCE(max(scheduled_at)::text, '') FROM contact_automations) || '|' ||
		  (SELECT count(*)::text || '/' || COALESCE(max(updated_at)::text, '') FROM automations) || '|' ||
		  (SELECT count(*)::text FROM veridian_contact_reply)
	`

// GetPlanObservations lit, en lecture seule, les deux sources que consulte le
// worker pour ses plafonds du jour : message_history (même filtre que les
// COUNT des portes : envois acceptés du jour de compte, failed_at IS NULL) et les
// compteurs atomiques de réservation de la date civile du jour de compte.
func (r *veridianEmailProfileOverviewRepository) GetPlanObservations(ctx context.Context, workspaceID string, day domain.VeridianDay) ([]domain.VeridianPlanObservationRow, []domain.VeridianPlanCounterRow, error) {
	db, err := r.workspaceRepo.GetConnection(ctx, workspaceID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get workspace connection: %w", err)
	}
	histRows, err := db.QueryContext(ctx, `
		SELECT COALESCE(veridian_profile_id, ''), COALESCE(veridian_sender_email, ''),
		       COALESCE(veridian_provider_class, ''),
		       CASE WHEN veridian_message_type = 'transactional' OR transactional_notification_id IS NOT NULL
		            THEN 'transactional' ELSE '' END,
		       COUNT(*)
		FROM message_history
		WHERE sent_at >= $1 AND sent_at < $2 AND failed_at IS NULL
		GROUP BY 1, 2, 3, 4
	`, day.Start.UTC(), day.End.UTC())
	if err != nil {
		return nil, nil, fmt.Errorf("query plan observations: %w", err)
	}
	defer histRows.Close()
	rows := []domain.VeridianPlanObservationRow{}
	for histRows.Next() {
		var row domain.VeridianPlanObservationRow
		if err := histRows.Scan(&row.ProfileID, &row.SenderEmail, &row.ProviderClass, &row.MessageType, &row.Accepted); err != nil {
			return nil, nil, fmt.Errorf("scan plan observation: %w", err)
		}
		rows = append(rows, row)
	}
	if err := histRows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate plan observations: %w", err)
	}

	counterRows, err := db.QueryContext(ctx, `
		SELECT quota_kind, sender_domain, provider_class, used
		FROM veridian_daily_quota_counters
		WHERE workspace_id = $2 AND quota_day = $1::date
	`, day.LabelDate(), workspaceID)
	if err != nil {
		return nil, nil, fmt.Errorf("query plan quota counters: %w", err)
	}
	defer counterRows.Close()
	counters := []domain.VeridianPlanCounterRow{}
	for counterRows.Next() {
		var c domain.VeridianPlanCounterRow
		if err := counterRows.Scan(&c.Kind, &c.Scope, &c.ProviderClass, &c.Used); err != nil {
			return nil, nil, fmt.Errorf("scan plan quota counter: %w", err)
		}
		counters = append(counters, c)
	}
	if err := counterRows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate plan quota counters: %w", err)
	}
	return rows, counters, nil
}

// veridianTransactionalRowSQL : les messages transactionnels (même définition que la
// dimension analytics message_type et que les compteurs, à l'inverse de
// veridianCommercialRowSQL).
const veridianTransactionalRowSQL = ` AND (veridian_message_type = 'transactional' OR transactional_notification_id IS NOT NULL)`

// GetTransactionalWatchInput : un seul balayage de message_history pour le profil.
// Les rejets durs se comptent comme ceux du fusible commercial (bounced_at posé et
// bounce_type dur), les refus de politique par bounce_type = 'PolicyBounce'. Un envoi
// compte s'il est parti (sent_at) et n'a pas échoué (failed_at IS NULL).
func (r *veridianEmailProfileOverviewRepository) GetTransactionalWatchInput(ctx context.Context, workspaceID, profileID string, day domain.VeridianDay, previousStart, rollingStart time.Time) (domain.VeridianTransactionalWatchInput, error) {
	var in domain.VeridianTransactionalWatchInput
	db, err := r.workspaceRepo.GetConnection(ctx, workspaceID)
	if err != nil {
		return in, fmt.Errorf("failed to get workspace connection: %w", err)
	}
	earliest := previousStart
	if rollingStart.Before(earliest) {
		earliest = rollingStart
	}
	err = db.QueryRowContext(ctx, `
		SELECT
		  COUNT(*) FILTER (WHERE sent_at >= $2 AND sent_at < $3),
		  COUNT(*) FILTER (WHERE sent_at >= $4 AND sent_at < $2),
		  COUNT(*) FILTER (WHERE sent_at >= $5),
		  COUNT(*) FILTER (WHERE sent_at >= $5 AND bounced_at IS NOT NULL AND bounce_type ILIKE 'hard%'),
		  COUNT(*) FILTER (WHERE sent_at >= $5 AND complained_at IS NOT NULL),
		  COUNT(*) FILTER (WHERE sent_at >= $5 AND bounce_type = 'PolicyBounce')
		FROM message_history
		WHERE veridian_profile_id = $1 AND sent_at >= $6 AND failed_at IS NULL`+veridianTransactionalRowSQL,
		profileID, day.Start.UTC(), day.End.UTC(), previousStart.UTC(), rollingStart.UTC(), earliest.UTC(),
	).Scan(&in.SentToday, &in.SentPrevious7Days, &in.Sent7d, &in.HardBounces7d, &in.Complaints7d, &in.PolicyRefusals7d)
	if err != nil {
		return in, fmt.Errorf("query transactional watch: %w", err)
	}
	return in, nil
}

// GetDueStock : le stock dû avant `until`, en lecture seule. Deux sources, la file (même
// prédicat « dû » que FetchPending : en attente, à rejouer, en cours, échéance passée ou
// nulle ; les entrées en pause sont écartées) et les contacts actifs d'une automation
// vivante dont la prochaine étape (envoi ou attente) échoit avant `until`. Un contact qui a
// répondu n'est plus dû (sortie sur réponse).
func (r *veridianEmailProfileOverviewRepository) GetDueStock(ctx context.Context, workspaceID string, until time.Time) ([]domain.VeridianStockRow, error) {
	db, err := r.workspaceRepo.GetConnection(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("failed to get workspace connection: %w", err)
	}
	// Empreinte illisible : pas de cache pour cet appel, le calcul complet fait foi.
	var fingerprint string
	cacheable := db.QueryRowContext(ctx, veridianDueStockFingerprintSQL).Scan(&fingerprint) == nil
	if cacheable {
		if rows, ok := r.cachedDueStock(workspaceID, until, fingerprint); ok {
			return rows, nil
		}
	}
	out, err := queryVeridianDueStock(ctx, db, until)
	if err != nil {
		return nil, err
	}
	if cacheable {
		r.storeDueStock(workspaceID, until, fingerprint, out)
	}
	return out, nil
}

func (r *veridianEmailProfileOverviewRepository) clock() time.Time {
	if r.now == nil {
		return time.Now()
	}
	return r.now()
}

func (r *veridianEmailProfileOverviewRepository) cachedDueStock(workspaceID string, until time.Time, fingerprint string) ([]domain.VeridianStockRow, bool) {
	r.dueMu.Lock()
	defer r.dueMu.Unlock()
	e, ok := r.dueCache[workspaceID]
	if !ok || !e.until.Equal(until) || e.fingerprint != fingerprint || r.clock().Sub(e.at) >= veridianDueStockCacheTTL {
		return nil, false
	}
	return append([]domain.VeridianStockRow(nil), e.rows...), true
}

func (r *veridianEmailProfileOverviewRepository) storeDueStock(workspaceID string, until time.Time, fingerprint string, rows []domain.VeridianStockRow) {
	r.dueMu.Lock()
	defer r.dueMu.Unlock()
	if r.dueCache == nil {
		r.dueCache = map[string]veridianDueStockEntry{}
	}
	now := r.clock()
	for ws, e := range r.dueCache { // borne : un espace supprimé ne reste pas en mémoire
		if now.Sub(e.at) >= veridianDueStockCacheTTL {
			delete(r.dueCache, ws)
		}
	}
	r.dueCache[workspaceID] = veridianDueStockEntry{until: until, fingerprint: fingerprint, at: now, rows: append([]domain.VeridianStockRow(nil), rows...)}
}

func queryVeridianDueStock(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...interface{}) (*sql.Rows, error)
}, until time.Time) ([]domain.VeridianStockRow, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(NULLIF(q.payload->>'veridian_provider_class', ''), NULLIF(lower(c.custom_string_5), ''), ''),
		       lower(split_part(q.contact_email, '@', 2)), COUNT(*)
		FROM email_queue q
		LEFT JOIN contacts c ON c.email = q.contact_email
		WHERE q.source_type IN ('broadcast', 'automation')
		  AND (q.status = 'pending' OR (q.status = 'failed' AND q.attempts < q.max_attempts) OR q.status = 'processing')
		  AND (q.next_retry_at IS NULL OR q.next_retry_at < $1)
		  AND NOT EXISTS (SELECT 1 FROM veridian_contact_reply rp WHERE rp.contact_email = q.contact_email)
		GROUP BY 1, 2
		UNION ALL
		SELECT COALESCE(NULLIF(lower(c.custom_string_5), ''), ''), lower(split_part(ca.contact_email, '@', 2)), COUNT(*)
		FROM contact_automations ca
		JOIN automations a ON a.id = ca.automation_id AND a.status = 'live' AND a.deleted_at IS NULL
		LEFT JOIN contacts c ON c.email = ca.contact_email
		WHERE ca.status = 'active' AND ca.scheduled_at IS NOT NULL AND ca.scheduled_at < $1
		  AND EXISTS (SELECT 1 FROM jsonb_array_elements(a.nodes) n
		              WHERE n->>'id' = ca.current_node_id AND n->>'type' IN ('email', 'delay'))
		  AND NOT EXISTS (SELECT 1 FROM veridian_contact_reply rp WHERE rp.contact_email = ca.contact_email)
		GROUP BY 1, 2
	`, until.UTC())
	if err != nil {
		return nil, fmt.Errorf("query due stock: %w", err)
	}
	defer rows.Close()
	out := []domain.VeridianStockRow{}
	for rows.Next() {
		var row domain.VeridianStockRow
		if err := rows.Scan(&row.Tag, &row.Domain, &row.Count); err != nil {
			return nil, fmt.Errorf("scan due stock: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate due stock: %w", err)
	}
	return out, nil
}
