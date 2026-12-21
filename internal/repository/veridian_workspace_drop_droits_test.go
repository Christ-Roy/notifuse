package repository

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/Notifuse/notifuse/config"
	"github.com/Notifuse/notifuse/internal/veridian/testpg"
	"github.com/stretchr/testify/require"
)

// Incident du 21/12/2026 : supprimer la base d'un espace retirait à l'application ses droits sur les tables de la base
// SYSTÈME. Invisible avec un superutilisateur : le test se connecte avec un rôle ordinaire, comme en prod.
func TestDeleteDatabase_LaisseLesDroitsDeLaBaseSysteme(t *testing.T) {
	dsn := testpg.DSN(t)
	role := fmt.Sprintf("veridian_app_%d", time.Now().UnixNano())
	var system string
	admin := testpg.System(t, func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT current_database()`).Scan(&system); err != nil {
			return err
		}
		if _, err := db.Exec(fmt.Sprintf(`CREATE ROLE %s LOGIN CREATEDB PASSWORD 'jetable'`, role)); err != nil {
			return err
		}
		_, err := db.Exec(fmt.Sprintf(`ALTER DATABASE %q OWNER TO %s`, system, role))
		return err
	})
	t.Cleanup(func() { // joué avant la fermeture de la base : la base part ensuite avec testpg
		_, _ = admin.Exec(fmt.Sprintf(`REASSIGN OWNED BY %s TO CURRENT_USER`, role))
		_, _ = admin.Exec(fmt.Sprintf(`DROP OWNED BY %s`, role))
		_, _ = admin.Exec(fmt.Sprintf(`DROP ROLE IF EXISTS %s`, role))
	})

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.User, u.Path = url.UserPassword(role, "jetable"), "/"+system
	app, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	defer func() { _ = app.Close() }()
	_, err = app.Exec(`CREATE TABLE workspaces (id SERIAL PRIMARY KEY, name TEXT)`)
	require.NoError(t, err)

	prefix := fmt.Sprintf("vt%d", time.Now().UnixNano())
	_, err = app.Exec(fmt.Sprintf(`CREATE DATABASE %s_ws_jetable`, prefix))
	require.NoError(t, err)
	repo := NewWorkspaceRepository(app, &config.DatabaseConfig{User: role, Prefix: prefix}, "secret-key", newMockConnectionManager(app)).(*workspaceRepository)
	require.NoError(t, repo.DeleteDatabase(context.Background(), "jetable"))

	_, err = app.Exec(`INSERT INTO workspaces (name) VALUES ('encore lisible et modifiable')`)
	require.NoError(t, err, "l'application garde ses droits sur les tables et séquences système")
	exists, err := repo.VeridianWorkspaceDBExists(context.Background(), "jetable")
	require.NoError(t, err)
	require.False(t, exists)
}
