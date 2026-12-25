package autopause

import (
	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/service/queue"
	"github.com/Notifuse/notifuse/internal/veridian/platform"
)

// automationsHost : le dépôt des séquences, que platform.Host n'expose pas encore.
type automationsHost interface {
	AutomationRepository() domain.AutomationRepository
}

// FromHost assemble le fusible, ou nil (éteint, ou assemblage de test sans dépôts).
func FromHost(h platform.Host, cfg Config) *Breaker {
	ah, ok := h.(automationsHost)
	if !cfg.Enabled || !ok || ah.AutomationRepository() == nil || h.WorkspaceRepository() == nil || h.EmailQueueRepository() == nil {
		return nil
	}
	return &Breaker{Cfg: cfg, WS: h.WorkspaceRepository(), Automations: ah.AutomationRepository(), Queue: h.EmailQueueRepository()}
}

func init() {
	platform.Register(platform.Capability{Name: "autopause", Wire: func(h platform.Host) error {
		cfg, err := ConfigFromEnv(nil)
		if err != nil {
			if lg := h.Logger(); lg != nil {
				lg.WithField("error", err.Error()).Error("Arrêt automatique des séquences : configuration illisible, fusible éteint")
			}
			queue.SetVeridianAutoPauseChecker(nil)
			return nil
		}
		b := FromHost(h, cfg)
		if b == nil {
			queue.SetVeridianAutoPauseChecker(nil)
			return nil
		}
		queue.SetVeridianAutoPauseChecker(b)
		if lg := h.Logger(); lg != nil {
			lg.WithFields(map[string]interface{}{"min_sent": cfg.MinSent, "max_rate_pct": 100 * cfg.MaxRate, "workspaces": cfg.Scope()}).
				Info("Arrêt automatique des séquences commerciales en service")
		}
		return nil
	}})
}
