package dbpool

import (
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestTailleSysteme(t *testing.T) {
	cas := map[int]int{
		50:  10, // la prod du 23/12 : 10, pas les 5 de l'amont
		45:  10,
		80:  10,
		150: 15,
		300: 20, // plafond haut
		16:  8,  // jamais plus de la moitié du plafond
		1:   1,
		0:   0,
		-3:  0,
	}
	for plafond, attendu := range cas {
		if got := TailleSysteme(plafond); got != attendu {
			t.Errorf("TailleSysteme(%d) = %d, attendu %d", plafond, got, attendu)
		}
	}
}

func TestAppliquerPoseLaTailleSurLePool(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(5) // ce que pose l'amont avec un plafond de 50
	if n := Appliquer(db, 50); n != 10 {
		t.Fatalf("Appliquer(50) = %d, attendu 10", n)
	}
	if got := db.Stats().MaxOpenConnections; got != 10 {
		t.Fatalf("MaxOpenConnections = %d, attendu 10", got)
	}
	if Appliquer((*sql.DB)(nil), 50) != 0 {
		t.Fatal("un pool absent ne se règle pas")
	}
}
