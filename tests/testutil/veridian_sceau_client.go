package testutil

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Notifuse/notifuse/internal/veridian/sceaux"
	"github.com/Notifuse/notifuse/pkg/sceau"
)

// veridianSignerTache signe un appel de l'APIClient aux routes du planificateur (/api/tasks.execute, /api/cron,
// /api/cron.status), fermées sans signature depuis le 21/12/2026 (fiche 113).
func veridianSignerTache(req *http.Request, body interface{}) {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	SignerRequeteTache(req, raw)
}

// SignerRequeteTache signe une requête brute vers une route du planificateur, comme le planificateur de Mail. Le
// serveur de test partage le processus, donc la clé posée par WireVeridian. Sans effet sur les autres routes.
func SignerRequeteTache(req *http.Request, body []byte) {
	if !sceaux.RoutesTaches[req.URL.Path] {
		return
	}
	if v := sceau.SignerTache(req.Method, req.URL.Path, body, time.Now()); v != "" {
		req.Header.Set(sceau.EnTeteTache, v)
	}
}

// GetSigne : http.Get signé (routes du planificateur).
func GetSigne(url string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	SignerRequeteTache(req, nil)
	return http.DefaultClient.Do(req)
}

// SignerVisit ajoute le sceau serveur à une URL /visit ou /r/ de test, comme Mail le pose à l'envoi (fiche 113).
// Une URL /visit sans mid ni wid reste sans sceau : l'amont n'en produit jamais, la garde la refuse.
func SignerVisit(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	var s string
	switch {
	case u.Path == "/visit" && q.Get("mid") != "" && q.Get("wid") != "":
		s = sceau.SignerLien(sceau.CanonVisit(q.Get("mid"), q.Get("wid"), q.Get("ts"), q.Get("url")))
	case strings.HasPrefix(u.Path, "/r/"):
		s = sceau.SignerLien(strings.TrimPrefix(u.Path, "/r/"))
	}
	if s == "" {
		return raw
	}
	q.Set(sceau.ParamLien, s)
	u.RawQuery = q.Encode()
	return u.String()
}
