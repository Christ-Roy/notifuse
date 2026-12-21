// Package sceau : signatures serveur de Mail (audit du 21/12/2026, fiche 113).
//
// Deux usages, deux clés dérivées du SECRET_KEY de l'instance (jamais le secret brut) :
//   - les liens de suivi des clics (/r/<jeton> et /visit) : sans sceau, n'importe qui fabriquait une redirection vers
//     n'importe quel site depuis notre domaine (le jeton /r/ est chiffré par une clé écrite dans le code public de
//     l'amont, il ne prouve donc rien) ;
//   - les appels internes du planificateur (/api/tasks.execute, /api/cron, /api/cron.status), publics dans l'amont.
//
// Paquet feuille : aucune dépendance interne, importable du rendu des modèles (pkg/notifuse_mjml) comme du service.
// Clé non posée (tests, outils) : Signer* rend "" et Verifier* rend faux, donc une garde câblée refuse.
package sceau

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type cles struct {
	liens  []byte
	taches []byte
}

var courant atomic.Pointer[cles]

// Fenetre : écart toléré entre l'horloge de l'appelant et celle du serveur pour un appel interne signé.
const Fenetre = 5 * time.Minute

// EnTeteTache : en-tête porté par un appel interne signé, « <unix>.<hex> ».
const EnTeteTache = "X-Veridian-Tache"

// ParamLien : paramètre de requête qui porte le sceau d'un lien de suivi.
const ParamLien = "s"

// Poser dérive les deux clés du secret de l'instance. Un secret vide retire les clés.
func Poser(secret string) {
	if strings.TrimSpace(secret) == "" {
		courant.Store(nil)
		return
	}
	courant.Store(&cles{
		liens:  deriver(secret, "veridian/liens-suivi/v1"),
		taches: deriver(secret, "veridian/taches-internes/v1"),
	})
}

// Actif : vrai si une clé est posée.
func Actif() bool { return courant.Load() != nil }

func deriver(secret, usage string) []byte {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(usage))
	return m.Sum(nil)
}

func mac(cle []byte, parts ...string) []byte {
	m := hmac.New(sha256.New, cle)
	for i, p := range parts {
		if i > 0 {
			m.Write([]byte{0})
		}
		m.Write([]byte(p))
	}
	return m.Sum(nil)
}

// SignerLien rend le sceau d'un lien de suivi (128 bits, base64 URL sans remplissage), "" sans clé.
// charge : le jeton /r/ tel qu'il figure dans le chemin, ou la forme canonique d'un /visit (CanonVisit).
func SignerLien(charge string) string {
	c := courant.Load()
	if c == nil || charge == "" {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(mac(c.liens, "lien", charge)[:16])
}

// VerifierLien : vrai si sceau est celui de charge, comparaison à temps constant.
func VerifierLien(charge, sceau string) bool {
	attendu := SignerLien(charge)
	if attendu == "" || sceau == "" {
		return false
	}
	return hmac.Equal([]byte(attendu), []byte(sceau))
}

// CanonVisit : forme signée d'un lien /visit (repli de l'amont quand le jeton /r/ ne peut pas être produit).
func CanonVisit(messageID, workspaceID, ts, destination string) string {
	return "visit\x00" + messageID + "\x00" + workspaceID + "\x00" + ts + "\x00" + destination
}

// SignerTache rend la valeur de l'en-tête EnTeteTache pour un appel interne, "" sans clé.
func SignerTache(method, path string, body []byte, at time.Time) string {
	c := courant.Load()
	if c == nil {
		return ""
	}
	ts := strconv.FormatInt(at.Unix(), 10)
	return ts + "." + hex.EncodeToString(mac(c.taches, method, path, ts, empreinte(body)))
}

// VerifierTache : vrai si valeur signe exactement (method, path, body) et date de moins de Fenetre.
func VerifierTache(valeur, method, path string, body []byte, now time.Time) bool {
	c := courant.Load()
	if c == nil {
		return false
	}
	ts, sig, ok := strings.Cut(strings.TrimSpace(valeur), ".")
	if !ok || ts == "" || sig == "" {
		return false
	}
	unix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	ecart := now.Sub(time.Unix(unix, 0))
	if ecart > Fenetre || ecart < -Fenetre {
		return false
	}
	recu, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	return hmac.Equal(recu, mac(c.taches, method, path, ts, empreinte(body)))
}

func empreinte(body []byte) string {
	s := sha256.Sum256(body)
	return hex.EncodeToString(s[:])
}
