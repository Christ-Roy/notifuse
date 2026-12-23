// Package dbpool règle la taille du pool de la base système de Notifuse (23/12/2026).
//
// L'amont donne au pool système max(5, DB_MAX_CONNECTIONS/10), plafonné à 20 : 5 connexions avec
// notre plafond de 50. Chaque provisionnement retient une de ces connexions pendant toute sa durée
// (verrou consultatif en transaction, attente jusqu'à 30 s) ; quelques provisionnements simultanés
// vidaient donc le pool et toutes les requêtes de l'app attendaient (emailProfiles.overview à
// p95 8,4 s le 23/12). Le pool système se prend DANS le plafond : le gestionnaire de connexions
// compte ses connexions ouvertes avec celles des espaces, le total par exemplaire reste à
// DB_MAX_CONNECTIONS.
package dbpool

import "database/sql"

const (
	minSysteme = 10
	maxSysteme = 20
)

// TailleSysteme rend la taille du pool système pour un plafond total par exemplaire : un dixième du
// plafond, entre 10 et 20, sans jamais dépasser la moitié du plafond (les espaces gardent leur part).
// Un plafond nul ou négatif rend 0 : rien à régler.
func TailleSysteme(plafond int) int {
	if plafond <= 0 {
		return 0
	}
	n := plafond / 10
	if n < minSysteme {
		n = minSysteme
	}
	if n > maxSysteme {
		n = maxSysteme
	}
	if n > plafond/2 {
		n = plafond / 2
	}
	if n < 1 {
		n = 1
	}
	return n
}

// Appliquer pose la taille sur le pool système déjà ouvert (database/sql l'accepte à chaud) et la rend.
func Appliquer(db *sql.DB, plafond int) int {
	n := TailleSysteme(plafond)
	if db == nil || n == 0 {
		return 0
	}
	db.SetMaxOpenConns(n)
	db.SetMaxIdleConns(n / 2)
	return n
}
