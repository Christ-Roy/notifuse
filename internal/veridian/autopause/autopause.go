// Package autopause : une séquence commerciale se met d'elle-même en pause quand ses non-remises définitives
// dépassent un seuil (24/12/2026, fiche 118, demande de l'infra).
//
// Cas : `blogsanimauxj0` (robertbrunon) a envoyé 84 premiers contacts, 15 rejetés (10 « Relay access denied »,
// 5 boîtes inexistantes). Rien ne l'a arrêtée. Avec un arrêt à 5 % après 20 envois, elle se coupait vers le 20e envoi.
//
// Règle : au dépilage d'une entrée de séquence commerciale, on compte les envois de la séquence (message_history,
// `sent_at` posé) et leurs non-remises définitives (rebond dur, ou « Relay access denied », adresse morte, VER-220).
// Au moins MinSent envois et rejets > MaxRate × envois : la séquence passe en pause par le chemin natif (déclencheur
// retiré, statut `paused`, file en pause), dans une transaction, et la coupure est écrite dans
// `veridian_automation_autopause`. Le compte repart de la dernière coupure : une séquence relancée par un humain a
// de nouveau MinSent envois devant elle avant d'être réévaluée.
//
// C'est un FUSIBLE : une lecture en échec laisse passer (journalisée), jamais un blocage de toute la file.
package autopause

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/service/queue"
)

// Config : seuils, lus dans l'environnement.
type Config struct {
	Enabled bool
	MinSent int
	MaxRate float64 // 0.05 = 5 %
	// Espaces couverts (VERIDIAN_AUTOPAUSE_WORKSPACES : ids, préfixes « x* », ou « * »). Allumé sans espace : erreur.
	// Décision de l'infra (25/12/2026) : robertbrunon seul en prod ; chez un client, une pause automatique se décide
	// avec Robert.
	Workspaces map[string]bool
	Prefixes   []string
	AllSpaces  bool
}

// Scope : les espaces couverts, lisibles (« * », ids triés, préfixes en « x* »).
func (c Config) Scope() string {
	if c.AllSpaces {
		return "*"
	}
	out := make([]string, 0, len(c.Workspaces)+len(c.Prefixes))
	for id := range c.Workspaces {
		out = append(out, id)
	}
	sort.Strings(out)
	for _, p := range c.Prefixes {
		out = append(out, p+"*")
	}
	return strings.Join(out, ",")
}

// Covers : l'espace est-il couvert par l'arrêt automatique ?
func (c Config) Covers(workspaceID string) bool {
	if c.AllSpaces || c.Workspaces[workspaceID] {
		return true
	}
	for _, p := range c.Prefixes {
		if p != "" && strings.HasPrefix(workspaceID, p) {
			return true
		}
	}
	return false
}

const (
	envMode    = "VERIDIAN_AUTOPAUSE"              // on | off (défaut off)
	envMinSent = "VERIDIAN_AUTOPAUSE_MIN_SENT"     // défaut 20
	envMaxPct  = "VERIDIAN_AUTOPAUSE_MAX_RATE_PCT" // défaut 5
	envSpaces  = "VERIDIAN_AUTOPAUSE_WORKSPACES"   // ids séparés par des virgules, préfixes « x* », ou « * »
)

// ConfigFromEnv lit la configuration ; une valeur illisible rend une erreur (le module reste éteint et le dit).
func ConfigFromEnv(get func(string) string) (Config, error) {
	if get == nil {
		get = os.Getenv
	}
	c := Config{MinSent: 20, MaxRate: 0.05}
	switch strings.ToLower(strings.TrimSpace(get(envMode))) {
	case "", "off":
		return c, nil
	case "on":
		c.Enabled = true
	default:
		return c, fmt.Errorf("%s illisible : %q (on ou off)", envMode, get(envMode))
	}
	for _, id := range strings.Split(get(envSpaces), ",") {
		switch id = strings.TrimSpace(id); {
		case id == "*":
			c.AllSpaces = true
		case strings.HasSuffix(id, "*"):
			c.Prefixes = append(c.Prefixes, strings.TrimSuffix(id, "*"))
		case id != "":
			if c.Workspaces == nil {
				c.Workspaces = map[string]bool{}
			}
			c.Workspaces[id] = true
		}
	}
	if !c.AllSpaces && len(c.Workspaces) == 0 && len(c.Prefixes) == 0 {
		c.Enabled = false
		return c, fmt.Errorf("%s=on sans %s : aucun espace couvert, l'arrêt automatique reste éteint", envMode, envSpaces)
	}
	if raw := strings.TrimSpace(get(envMinSent)); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return c, fmt.Errorf("%s illisible : %q", envMinSent, raw)
		}
		c.MinSent = n
	}
	if raw := strings.TrimSpace(get(envMaxPct)); raw != "" {
		p, err := strconv.ParseFloat(strings.ReplaceAll(raw, ",", "."), 64)
		if err != nil || p <= 0 || p >= 100 {
			return c, fmt.Errorf("%s illisible : %q", envMaxPct, raw)
		}
		c.MaxRate = p / 100
	}
	return c, nil
}

// Over : le seuil est-il franchi ? Au moins minSent envois et rejets STRICTEMENT au-dessus de maxRate.
func Over(sent, rejected, minSent int, maxRate float64) bool {
	return sent >= minSent && sent > 0 && float64(rejected) > maxRate*float64(sent)
}

// Connector : la base de l'espace.
type Connector interface {
	GetConnection(ctx context.Context, workspaceID string) (*sql.DB, error)
}

// Automations : le chemin natif de mise en pause (repository.AutomationRepository).
type Automations interface {
	GetByIDTx(ctx context.Context, tx *sql.Tx, workspaceID, id string) (*domain.Automation, error)
	DropAutomationTriggerTx(ctx context.Context, tx *sql.Tx, workspaceID, automationID string) error
	UpdateTx(ctx context.Context, tx *sql.Tx, workspaceID string, automation *domain.Automation) error
}

// QueuePauser : mise en pause des entrées en file d'une source (repository.EmailQueueRepository).
type QueuePauser interface {
	PauseBySourceTx(ctx context.Context, tx *sql.Tx, sourceType domain.EmailQueueSourceType, sourceID string) (int64, error)
}

// Breaker implémente queue.VeridianAutoPauseChecker.
type Breaker struct {
	Cfg         Config
	WS          Connector
	Automations Automations
	Queue       QueuePauser
	Now         func() time.Time
	TTL         time.Duration // une séquence saine est relue au plus toutes les TTL (défaut 1 min)

	mu      sync.Mutex
	healthy map[string]time.Time
}

var _ queue.VeridianAutoPauseChecker = (*Breaker)(nil)

// Les non-remises définitives : rebond dur (bounce_type HardBounce, ou bounced_at sans libellé mou ni politique), et
// « Relay access denied » encore rangé en politique (diagnostics coupés avant le correctif du 24/12, fiche 17).
const countSQL = `
	SELECT count(*) FILTER (WHERE sent_at IS NOT NULL),
	       count(*) FILTER (WHERE sent_at IS NOT NULL AND (
	           bounce_type = 'HardBounce'
	        OR (bounced_at IS NOT NULL AND COALESCE(bounce_type, '') NOT IN ('SoftBounce', 'PolicyBounce'))
	        OR (bounce_type = 'PolicyBounce' AND status_info ILIKE '%relay access%')))
	  FROM message_history
	 WHERE automation_id = $1 AND sent_at > $2`

const lastTripSQL = `SELECT max(coupe_le) FROM veridian_automation_autopause WHERE automation_id = $1`

const recordSQL = `INSERT INTO veridian_automation_autopause (automation_id, coupe_le, envois, rejets, seuil_pct, minimum)
	VALUES ($1, $2, $3, $4, $5, $6)`

// Evaluate : (true, détail) si la séquence vient d'être mise en pause ici ; (false, "") sinon.
func (b *Breaker) Evaluate(ctx context.Context, workspaceID, automationID string) (bool, string, error) {
	if b == nil || !b.Cfg.Enabled || workspaceID == "" || automationID == "" || !b.Cfg.Covers(workspaceID) {
		return false, "", nil
	}
	key := workspaceID + "\x00" + automationID
	now := b.now()
	ttl := b.TTL
	if ttl <= 0 {
		ttl = time.Minute
	}
	b.mu.Lock()
	if at, ok := b.healthy[key]; ok && now.Sub(at) < ttl {
		b.mu.Unlock()
		return false, "", nil
	}
	b.mu.Unlock()

	db, err := b.WS.GetConnection(ctx, workspaceID)
	if err != nil {
		return false, "", err
	}
	var since time.Time
	var sinceRaw sql.NullTime
	if err := db.QueryRowContext(ctx, lastTripSQL, automationID).Scan(&sinceRaw); err != nil {
		return false, "", fmt.Errorf("dernière coupure illisible : %w", err)
	}
	if sinceRaw.Valid {
		since = sinceRaw.Time
	}
	var sent, rejected int
	if err := db.QueryRowContext(ctx, countSQL, automationID, since).Scan(&sent, &rejected); err != nil {
		return false, "", fmt.Errorf("compte des envois illisible : %w", err)
	}
	if !Over(sent, rejected, b.Cfg.MinSent, b.Cfg.MaxRate) {
		b.mu.Lock()
		if b.healthy == nil || len(b.healthy) > 10000 {
			b.healthy = map[string]time.Time{}
		}
		b.healthy[key] = now
		b.mu.Unlock()
		return false, "", nil
	}
	detail := fmt.Sprintf("arrêt automatique : %d non-remises définitives sur %d envois (%.1f %%, seuil %.1f %% après %d envois)",
		rejected, sent, 100*float64(rejected)/float64(sent), 100*b.Cfg.MaxRate, b.Cfg.MinSent)
	paused, err := b.trip(ctx, db, workspaceID, automationID, now, sent, rejected)
	if err != nil {
		return false, "", err
	}
	return paused, detail, nil
}

// trip met la séquence en pause par le chemin natif. false si elle n'était plus live (rien fait).
func (b *Breaker) trip(ctx context.Context, db *sql.DB, workspaceID, automationID string, now time.Time, sent, rejected int) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM automations WHERE id = $1 FOR UPDATE`, automationID); err != nil {
		return false, fmt.Errorf("verrou de la séquence : %w", err)
	}
	a, err := b.Automations.GetByIDTx(ctx, tx, workspaceID, automationID)
	if err != nil {
		return false, fmt.Errorf("séquence illisible : %w", err)
	}
	if a == nil || a.Status != domain.AutomationStatusLive {
		return false, nil
	}
	if err := b.Automations.DropAutomationTriggerTx(ctx, tx, workspaceID, automationID); err != nil {
		return false, err
	}
	a.Status = domain.AutomationStatusPaused
	if err := b.Automations.UpdateTx(ctx, tx, workspaceID, a); err != nil {
		return false, err
	}
	if _, err := b.Queue.PauseBySourceTx(ctx, tx, domain.EmailQueueSourceAutomation, automationID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, recordSQL, automationID, now.UTC(), sent, rejected, 100*b.Cfg.MaxRate, b.Cfg.MinSent); err != nil {
		return false, fmt.Errorf("coupure non écrite : %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (b *Breaker) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}
