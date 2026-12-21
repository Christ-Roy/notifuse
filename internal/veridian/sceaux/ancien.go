package sceaux

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
)

// Base rend la base d'un espace existant ; une erreur si l'espace n'existe pas.
type Base func(ctx context.Context, workspaceID string) (*sql.DB, error)

// requeteAncien : le message existe dans l'espace et une version de son modèle (contenu ou traductions) porte un lien
// vers l'hôte, borné (« //hote » suivi d'une fin d'URL : « //veridian.s » ne couvre pas « //veridian.site »).
const requeteAncien = `SELECT EXISTS (
  SELECT 1 FROM message_history m
  JOIN templates t ON t.id = m.template_id
  WHERE m.id = $1
    AND (COALESCE(t.email::text, '') || COALESCE(t.translations::text, '')) ~* $2
)`

// MotifHote : expression régulière (POSIX ARE de PostgreSQL) qui reconnaît un lien vers exactement cet hôte.
func MotifHote(host string) string {
	return `//` + regexp.QuoteMeta(host) + `([/?#:"'\\ <>&]|$)`
}

// AncienSQL : la tolérance des liens déjà envoyés, lue dans la base de l'espace.
func AncienSQL(base Base) Ancien {
	return func(ctx context.Context, workspaceID, messageID, host string) (bool, error) {
		if base == nil || host == "" || messageID == "" {
			return false, errors.New("lecture impossible")
		}
		db, err := base(ctx, workspaceID)
		if err != nil {
			return false, err
		}
		var ok bool
		if err := db.QueryRowContext(ctx, requeteAncien, messageID, MotifHote(host)).Scan(&ok); err != nil {
			return false, err
		}
		return ok, nil
	}
}
