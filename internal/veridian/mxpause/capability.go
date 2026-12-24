package mxpause

import (
	"fmt"

	"github.com/Notifuse/notifuse/internal/service/queue"
	"github.com/Notifuse/notifuse/internal/veridian/platform"
)

func init() {
	platform.Register(platform.Capability{Name: "mxpause", Wire: wire})
}

func wire(h platform.Host) error {
	ws := h.WorkspaceRepository()
	auth := h.AuthService()
	if ws == nil || auth == nil {
		if h.DB() == nil {
			h.Logger().Warn("mxpause: capacité inactive, application assemblée sans base ni services")
			return nil
		}
		return fmt.Errorf("mxpause: dépôt de workspaces ou service d'authentification absent")
	}
	store := Store{WS: ws}
	checker := NewChecker(store)
	queue.SetVeridianMXPauseChecker(checker)
	NewHandler(NewService(auth, store, checker), h.JWTSecret(), h.Logger()).RegisterRoutes(h.Mux())
	return nil
}
