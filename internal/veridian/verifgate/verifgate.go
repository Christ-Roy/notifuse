// Package verifgate : porte de vérification d'adresse au premier contact commercial (24/12/2026, fiche 117).
//
// La règle est celle du verrou d'import d'acquisition (VER-309, `batch/verification_gate.json`) : une adresse n'est
// admise que sur un verdict `existe`, confirmé (deux sondes concordantes), daté de moins de MaxAge. La source est la
// vue ClickHouse d'ODH `odh.address_verifications_current` (une ligne par adresse, le dernier verdict). La porte du
// worker (queue/veridian_verification_gate.go) décide QUAND la règle s'applique (premier contact commercial) ; ce
// paquet décide SI l'adresse est admise.
//
// Fermeture par défaut : porte en service mais source mal configurée, injoignable ou illisible = erreur, donc
// l'entrée reste en file (verification_unavailable). Aucune lecture n'est jamais traitée comme un « admis ».
package verifgate

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/service/queue"
)

// Verdict : la dernière ligne de la source pour une adresse.
type Verdict struct {
	Found     bool
	Verdict   string
	Confirmed bool
	CheckedAt time.Time
}

// Source lit le verdict d'une adresse. Found=false si la source n'en a aucun ; une erreur si elle est illisible.
type Source interface {
	Lookup(ctx context.Context, email string) (Verdict, error)
}

// Config : réglages de la porte, lus dans l'environnement (valeurs du chart).
type Config struct {
	Enabled    bool
	AllSpaces  bool
	Workspaces map[string]bool
	Prefixes   []string // « vgessai* » : tout espace dont l'id commence par vgessai (espaces jetables du staging)
	MaxAge     time.Duration
	CHURL      string
	CHUser     string
	CHPassword string
	CHTable    string
}

const (
	envMode       = "VERIDIAN_VERIFICATION_GATE"         // on | off (défaut off)
	envWorkspaces = "VERIDIAN_VERIFICATION_WORKSPACES"   // ids séparés par des virgules, ou *
	envMaxAge     = "VERIDIAN_VERIFICATION_MAX_AGE_DAYS" // copie de max_age_days (verification_gate.json)
	envCHURL      = "VERIDIAN_VERIFICATION_CH_URL"       // http://hôte:port de ClickHouse ODH
	envCHUser     = "VERIDIAN_VERIFICATION_CH_USER"      // compte de lecture seule
	envCHPassword = "VERIDIAN_VERIFICATION_CH_PASSWORD"  // Secret
	envCHTable    = "VERIDIAN_VERIFICATION_CH_TABLE"     // défaut odh.address_verifications_current
	// Vue d'envoi d'ODH (migration 0214, 25/12/2026) : le dernier verdict CONFIRMÉ de moins de 30 jours par adresse,
	// adresses en minuscules, sans colonne confirmed. Compte adresses_ro (SELECT sur cette seule vue), commun avec la
	// porte de Prospection. La vue brute (rawTable, une ligne par adresse avec confirmed) reste lisible par le réglage
	// VERIDIAN_VERIFICATION_CH_TABLE : c'est elle que l'essai du staging alimente (fiche 117).
	defaultTable  = "odh.address_verifications_envoi_30j"
	rawTable      = "odh.address_verifications_current"
	defaultMaxAge = 30
)

// ConfigFromEnv lit la configuration. Une valeur illisible rend une erreur : l'appelant ferme la porte (rien ne part).
func ConfigFromEnv(get func(string) string) (Config, error) {
	if get == nil {
		get = os.Getenv
	}
	c := Config{Workspaces: map[string]bool{}, CHTable: defaultTable}
	switch strings.ToLower(strings.TrimSpace(get(envMode))) {
	case "", "off":
		return c, nil
	case "on":
		c.Enabled = true
	default:
		return c, fmt.Errorf("%s illisible : %q (on ou off)", envMode, get(envMode))
	}
	for _, id := range strings.Split(get(envWorkspaces), ",") {
		id = strings.TrimSpace(id)
		if id == "*" {
			c.AllSpaces = true
		} else if strings.HasSuffix(id, "*") {
			c.Prefixes = append(c.Prefixes, strings.TrimSuffix(id, "*"))
		} else if id != "" {
			c.Workspaces[id] = true
		}
	}
	days := defaultMaxAge
	if raw := strings.TrimSpace(get(envMaxAge)); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return c, fmt.Errorf("%s illisible : %q", envMaxAge, raw)
		}
		days = n
	}
	c.MaxAge = time.Duration(days) * 24 * time.Hour
	c.CHURL = strings.TrimRight(strings.TrimSpace(get(envCHURL)), "/")
	c.CHUser = strings.TrimSpace(get(envCHUser))
	c.CHPassword = get(envCHPassword)
	if t := strings.TrimSpace(get(envCHTable)); t != "" {
		c.CHTable = t
	}
	if !tableRx.MatchString(c.CHTable) {
		return c, fmt.Errorf("%s mal formée : %q", envCHTable, c.CHTable)
	}
	if c.CHURL == "" || c.CHUser == "" {
		return c, fmt.Errorf("%s ou %s absent", envCHURL, envCHUser)
	}
	return c, nil
}

// Checker applique la règle. Il implémente queue.VeridianVerificationChecker.
type Checker struct {
	Cfg    Config
	Source Source
	Now    func() time.Time
	TTL    time.Duration // durée de vie d'un verdict lu (défaut 5 min) ; une erreur n'est jamais gardée

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	v  Verdict
	at time.Time
}

var _ queue.VeridianVerificationChecker = (*Checker)(nil)

// Applies : la porte est-elle en service pour cet espace ?
func (c *Checker) Applies(workspaceID string) bool {
	if c == nil || !c.Cfg.Enabled || workspaceID == "" {
		return false
	}
	if c.Cfg.AllSpaces || c.Cfg.Workspaces[workspaceID] {
		return true
	}
	for _, p := range c.Cfg.Prefixes {
		if strings.HasPrefix(workspaceID, p) {
			return true
		}
	}
	return false
}

// Admit rend le verdict de la règle pour l'adresse (déjà normalisée par la porte).
func (c *Checker) Admit(ctx context.Context, email string) (queue.VeridianVerificationDecision, error) {
	if c.Source == nil {
		return queue.VeridianVerificationDecision{}, fmt.Errorf("source de vérification non configurée")
	}
	v, err := c.lookup(ctx, email)
	if err != nil {
		return queue.VeridianVerificationDecision{}, err
	}
	return Decide(v, c.now(), c.Cfg.MaxAge), nil
}

// Decide : la règle seule, sans I/O. Verdict `existe`, confirmé, daté de moins de maxAge (et pas dans le futur
// au-delà d'une minute de dérive d'horloge).
func Decide(v Verdict, now time.Time, maxAge time.Duration) queue.VeridianVerificationDecision {
	if !v.Found {
		return queue.VeridianVerificationDecision{Reason: domain.VeridianReasonVerificationMissing,
			Detail: "aucun verdict de vérification pour cette adresse (ODH)"}
	}
	day := v.CheckedAt.UTC().Format("2006-01-02")
	if v.CheckedAt.Before(now.Add(-maxAge)) {
		return queue.VeridianVerificationDecision{Reason: domain.VeridianReasonVerificationStale,
			Detail: fmt.Sprintf("verdict %s du %s, plus vieux que %d jours", v.Verdict, day, int(maxAge.Hours()/24))}
	}
	if v.CheckedAt.After(now.Add(time.Minute)) {
		return queue.VeridianVerificationDecision{Reason: domain.VeridianReasonVerificationRefused,
			Detail: "verdict daté dans le futur (" + day + ") : illisible"}
	}
	if v.Verdict != "existe" {
		return queue.VeridianVerificationDecision{Reason: domain.VeridianReasonVerificationRefused,
			Detail: fmt.Sprintf("verdict %q du %s : seul « existe » est admis", v.Verdict, day)}
	}
	if !v.Confirmed {
		return queue.VeridianVerificationDecision{Reason: domain.VeridianReasonVerificationRefused,
			Detail: "verdict « existe » du " + day + " non confirmé (une seule sonde)"}
	}
	return queue.VeridianVerificationDecision{Admitted: true}
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Checker) lookup(ctx context.Context, email string) (Verdict, error) {
	ttl := c.TTL
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	now := c.now()
	c.mu.Lock()
	if e, ok := c.cache[email]; ok && now.Sub(e.at) < ttl {
		c.mu.Unlock()
		return e.v, nil
	}
	c.mu.Unlock()

	v, err := c.Source.Lookup(ctx, email)
	if err != nil {
		return Verdict{}, err
	}
	c.mu.Lock()
	if c.cache == nil || len(c.cache) > 50000 {
		c.cache = map[string]cached{}
	}
	c.cache[email] = cached{v: v, at: now}
	c.mu.Unlock()
	return v, nil
}

// brokenSource : porte en service mais configuration illisible. Chaque lecture échoue : rien ne part.
type brokenSource struct{ err error }

func (b brokenSource) Lookup(context.Context, string) (Verdict, error) { return Verdict{}, b.err }
