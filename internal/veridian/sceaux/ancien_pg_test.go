package sceaux

import (
	"context"
	"database/sql"
	"testing"

	"github.com/Notifuse/notifuse/internal/veridian/testpg"
	_ "github.com/lib/pq"
)

// La tolérance des liens déjà envoyés, jouée dans un vrai PostgreSQL : le motif borné en POSIX ARE, la jointure sur
// toutes les versions du modèle, les traductions.
func TestAncienSQL(t *testing.T) {
	db := testpg.System(t, func(db *sql.DB) error {
		_, err := db.Exec(`
CREATE TABLE templates (id VARCHAR(32), version INT, email JSONB, translations JSONB, PRIMARY KEY (id, version));
CREATE TABLE message_history (id VARCHAR(255) PRIMARY KEY, template_id VARCHAR(32) NOT NULL, template_version INT NOT NULL);
INSERT INTO templates VALUES
 ('tpl', 1, '{"html":"<a href=\"https://www.client.fr/offre?x=1\">x</a>"}', NULL),
 ('tpl', 2, '{"visual_editor_tree":{"href":"https://Promo.Client.fr"}}', '{"en":{"html":"<a href=''https://client-en.com/''>en</a>"}}'),
 ('vide', 1, NULL, NULL);
INSERT INTO message_history VALUES ('m1', 'tpl', 1), ('m2', 'vide', 1);`)
		return err
	})
	anc := AncienSQL(func(context.Context, string) (*sql.DB, error) { return db, nil })
	for _, c := range []struct {
		mid, host string
		attendu   bool
	}{
		{"m1", "www.client.fr", true},
		{"m1", "promo.client.fr", true}, // autre version du même modèle, casse ignorée
		{"m1", "client-en.com", true},   // traduction
		{"m1", "client.fr", false},
		{"m1", "www.client.f", false},
		{"m1", "www.client.fr.evil.com", false},
		{"m1", "evil.example", false},
		{"m2", "www.client.fr", false},
		{"inconnu", "www.client.fr", false},
	} {
		ok, err := anc(context.Background(), "ws", c.mid, c.host)
		if err != nil {
			t.Fatalf("%s %s : %v", c.mid, c.host, err)
		}
		if ok != c.attendu {
			t.Errorf("%s %s : %v, attendu %v", c.mid, c.host, ok, c.attendu)
		}
	}
}
