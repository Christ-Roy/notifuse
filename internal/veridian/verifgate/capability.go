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
		return &Checker{Cfg: Config{Enabled: true, AllSpaces: true}, Source: brokenSource{err: cfgErr}}
	}
	if !cfg.Enabled {
		return nil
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
