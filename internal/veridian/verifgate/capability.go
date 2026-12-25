package verifgate

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Notifuse/notifuse/internal/service/queue"
	"github.com/Notifuse/notifuse/internal/veridian/platform"
)

// Build assemble le vérificateur à partir de la configuration. nil = porte hors service. Configuration illisible avec
// la porte demandée : un vérificateur dont la source échoue toujours (rien ne part dans les espaces visés, ou partout
// si la liste des espaces est elle-même illisible).
func Build(cfg Config, cfgErr error) *Checker {
	if cfgErr != nil {
		if cfg.Enabled && noSpace(cfg) {
			return nil // allumée sans espace : éteinte, même si le reste de la configuration est illisible
		}
		scope := Config{Enabled: true, AllSpaces: true} // mode illisible : la liste des espaces n'a pas été lue
		if cfg.Enabled {
			// Mode lu, liste des espaces lue : seuls les espaces visés sont retenus (aucun espace client par
			// accident quand la porte ne vise que robertbrunon et qu'une autre variable est mal écrite).
			scope = Config{Enabled: true, AllSpaces: cfg.AllSpaces, Workspaces: cfg.Workspaces, Prefixes: cfg.Prefixes}
		}
		return &Checker{Cfg: scope, Source: brokenSource{err: cfgErr}}
	}
	if !cfg.Enabled || noSpace(cfg) {
		return nil // éteinte, ou allumée sans aucun espace : éteinte (comme l'arrêt automatique, fiche 118)
	}
	return &Checker{Cfg: cfg, Source: ClickHouse{URL: cfg.CHURL, User: cfg.CHUser, Password: cfg.CHPassword,
		Table: cfg.CHTable, Client: &http.Client{Timeout: 5 * time.Second}}}
}

func init() {
	platform.Register(platform.Capability{Name: "verifgate", Wire: func(h platform.Host) error {
		cfg, err := ConfigFromEnv(nil)
		c := Build(cfg, err)
		if c == nil {
			queue.SetVeridianVerificationChecker(nil)
			if cfg.Enabled && noSpace(cfg) {
				if lg := h.Logger(); lg != nil {
					lg.Warn("Porte de vérification : VERIDIAN_VERIFICATION_GATE=on sans VERIDIAN_VERIFICATION_WORKSPACES, la porte reste éteinte")
				}
			}
			return nil
		}
		queue.SetVeridianVerificationChecker(c)
		if lg := h.Logger(); lg != nil {
			fields := map[string]interface{}{"table": c.Cfg.CHTable, "max_age_days": int(c.Cfg.MaxAge.Hours() / 24)}
			if err != nil {
				lg.WithFields(map[string]interface{}{"error": err.Error()}).
					Error("Porte de vérification : configuration illisible, aucun premier contact commercial ne part")
				return nil
			}
			fields["workspaces"] = describe(c.Cfg)
			lg.WithFields(fields).Info("Porte de vérification en service (premier contact commercial)")
		}
		return nil
	}})
}

// noSpace : la porte ne vise aucun espace (liste vide, sans « * » ni préfixe).
func noSpace(c Config) bool {
	return !c.AllSpaces && len(c.Workspaces) == 0 && len(c.Prefixes) == 0
}

func describe(c Config) string {
	if c.AllSpaces {
		return "*"
	}
	ids := make([]string, 0, len(c.Workspaces))
	for id := range c.Workspaces {
		ids = append(ids, id)
	}
	for _, p := range c.Prefixes {
		ids = append(ids, p+"*")
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return "(aucun)"
	}
	return strings.Join(ids, ",")
}
