package queue

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

var t0 = time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)

// Cas guilhemjacquet : N entrées de la même classe bloquées au même instant ne se réveillent plus ensemble. La k-ième
// attend le premier jeton plus k pas : un réveil par pas, le débit de la classe.
func TestWakeLadder_SpreadsAHerd(t *testing.T) {
	l := &veridianWakeLadder{horizon: map[string]time.Time{}}
	base, step := 20*time.Second, 30*time.Second
	var got []time.Duration
	for i := 0; i < 5; i++ {
		got = append(got, l.next("p|class_rate|class=google", t0, base, step))
	}
	assert.Equal(t, []time.Duration{20 * time.Second, 50 * time.Second, 80 * time.Second, 110 * time.Second, 140 * time.Second}, got)
}

// Deux attentes distinctes (une autre classe, un autre profil) ont chacune leur échelle.
func TestWakeLadder_KeysAreIndependent(t *testing.T) {
	l := &veridianWakeLadder{horizon: map[string]time.Time{}}
	l.next("p|class_rate|class=google", t0, time.Second, time.Minute)
	assert.Equal(t, time.Second, l.next("p|class_rate|class=orange", t0, time.Second, time.Minute))
	assert.Equal(t, time.Second, l.next("q|class_rate|class=google", t0, time.Second, time.Minute))
}

// Une échelle écoulée repart du prochain jeton ; sans pas ni clé, le délai d'avant ; au-delà de la borne, relue à la
// borne sans réserver de créneau.
func TestWakeLadder_ResetBypassAndCap(t *testing.T) {
	l := &veridianWakeLadder{horizon: map[string]time.Time{}}
	l.next("k", t0, time.Second, time.Minute)
	assert.Equal(t, 5*time.Second, l.next("k", t0.Add(10*time.Minute), 5*time.Second, time.Minute), "échelle écoulée")
	assert.Equal(t, 7*time.Second, l.next("", t0, 7*time.Second, time.Minute))
	assert.Equal(t, 7*time.Second, l.next("k2", t0, 7*time.Second, 0))
	big := &veridianWakeLadder{horizon: map[string]time.Time{}}
	for i := 0; i < 61; i++ {
		big.next("c", t0, time.Minute, time.Minute)
	}
	assert.Equal(t, veridianWakeLadderMax, big.next("c", t0, time.Minute, time.Minute))
	assert.Equal(t, veridianWakeLadderMax, big.next("c", t0, time.Minute, time.Minute), "pleine : rien n'est réservé au-delà")
}

// La clé d'attente : la classe sans la précision, vide si la porte n'est pas une attente de débit.
func TestWaitKey(t *testing.T) {
	v := &veridianGateVerdict{Gate: "class_rate", Detail: "class=google (instant d'envoi dispersé)", Step: 3 * time.Second}
	k, s := veridianWaitKey("int-1", v)
	assert.Equal(t, "int-1|class_rate|class=google", k)
	assert.Equal(t, 3*time.Second, s)
	k2, _ := veridianWaitKey("int-1", &veridianGateVerdict{Gate: "class_rate", Detail: "class=google", Step: 3 * time.Second})
	assert.Equal(t, k, k2, "dispersion et jeton : la même attente")
	k3, _ := veridianWaitKey("int-1", &veridianGateVerdict{Gate: "daily_cap", Detail: "x"})
	assert.Empty(t, k3, "un plafond n'est pas une attente de débit")
}
