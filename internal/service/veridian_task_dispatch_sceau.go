package service

import (
	"net/http"
	"time"

	"github.com/Notifuse/notifuse/pkg/sceau"
)

// veridianSignerDispatch signe l'appel du planificateur à /api/tasks.execute (fiche 113) : la route n'est plus publique,
// la garde internal/veridian/sceaux refuse en 401 tout appel sans cette signature. La route signée est la route
// logique, quel que soit l'hôte d'appel (INTERNAL_API_ENDPOINT ou API_ENDPOINT).
func veridianSignerDispatch(req *http.Request, body []byte) {
	if v := sceau.SignerTache(req.Method, "/api/tasks.execute", body, time.Now()); v != "" {
		req.Header.Set(sceau.EnTeteTache, v)
	}
}
