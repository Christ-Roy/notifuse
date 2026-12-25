package queue

import (
	"strings"
	"sync"
	"time"
)

// Échelle de réveils (25/12/2026, mesure de capacité de l'infra) : une entrée qui attend son tour de DÉBIT (débit de
// la classe du destinataire, étalement du profil) était replanifiée à l'arrivée du prochain jeton. Toutes les entrées
// de la même attente se réveillaient donc ensemble, alors qu'une seule pouvait partir : mesuré en prod le 25/12,
// guilhemjacquet (3 322 entrées en attente de débit) faisait 127 des 210 transactions par seconde des bases d'espace,
// 2,5 millions de reports cumulés, environ 1 100 par entrée.
//
// Chaque entrée bloquée reçoit désormais le créneau SUIVANT de son attente (profil, porte, classe) : le premier au
// prochain jeton, puis un pas nominal (60/débit, ou l'intervalle d'étalement) plus loin pour chacune des suivantes.
// Le débit ne change pas : un créneau par pas, comme le jeton. Une entrée n'est relue qu'à son tour. Borné à
// veridianWakeLadderMax : au-delà, l'entrée est relue à la borne (jamais oubliée).
//
// En mémoire, comme les jetons : seul l'exemplaire leader envoie (fiche 101). Un redémarrage remet l'échelle à zéro ;
// l'effet est un réveil groupé une fois, pas une perte.

const veridianWakeLadderMax = time.Hour

type veridianWakeLadder struct {
	mu      sync.Mutex
	horizon map[string]time.Time
	calls   int
}

// Une échelle par ouvrier (worker.go est gelé : pas de champ ajouté). En prod, un seul ouvrier par exemplaire ; en
// essai, chaque ouvrier a la sienne, aucun créneau ne passe d'un essai à l'autre.
var wakeLadders sync.Map // *EmailQueueWorker -> *veridianWakeLadder

func (w *EmailQueueWorker) veridianWakeLadder() *veridianWakeLadder {
	if l, ok := wakeLadders.Load(w); ok {
		return l.(*veridianWakeLadder)
	}
	l, _ := wakeLadders.LoadOrStore(w, &veridianWakeLadder{horizon: map[string]time.Time{}})
	return l.(*veridianWakeLadder)
}

// next rend le délai de l'entrée : le premier créneau libre de key au plus tôt à now+base, et réserve le créneau.
// step <= 0 ou key vide : base (pas d'échelle, comportement d'avant).
func (l *veridianWakeLadder) next(key string, now time.Time, base, step time.Duration) time.Duration {
	if l == nil || key == "" || step <= 0 {
		return base
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	if l.calls%1000 == 0 { // ménage : les attentes écoulées n'ont plus de créneau à garder
		for k, h := range l.horizon {
			if h.Before(now) {
				delete(l.horizon, k)
			}
		}
	}
	wake := now.Add(base)
	if h, ok := l.horizon[key]; ok && h.After(wake) {
		wake = h
	}
	d := wake.Sub(now)
	if d > veridianWakeLadderMax {
		return veridianWakeLadderMax // l'échelle est pleine : relue à la borne, créneau non réservé
	}
	l.horizon[key] = wake.Add(step)
	return d
}

// veridianWaitKey : l'attente d'une porte de débit, pour l'échelle. Vide si la porte n'est pas une attente de débit.
func veridianWaitKey(profileID string, v *veridianGateVerdict) (string, time.Duration) {
	if v == nil || v.Step <= 0 || profileID == "" {
		return "", 0
	}
	class := v.Detail
	if i := strings.IndexByte(class, ' '); i >= 0 {
		class = class[:i] // « class=google (instant d'envoi dispersé) » et « class=google » : la même attente
	}
	return profileID + "|" + v.Gate + "|" + class, v.Step
}
