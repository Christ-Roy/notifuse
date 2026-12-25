package service

import "sync"

// Veridian fork (25/12/2026, fiche 101) : l'ordonnanceur des automatisations suit l'élection du chef, comme l'envoi.
// Avant, il tournait sur chaque copie : à deux copies (depuis le 27/11), le même mail entrait deux fois dans la file
// (271 doublons en attente et 231 partis deux fois, mesurés le 25/12). Le chef se lit à chaque tour : une relève reprend
// au tour suivant, et la copie qui perd l'élection s'arrête d'elle-même. La règle en base (V101) tient le reste.

// automationSchedulerLeaders : la fonction « mène-t-il ? » de chaque ordonnanceur (fichier upstream sans champ Veridian).
var automationSchedulerLeaders sync.Map // *AutomationScheduler -> func() bool

// VeridianFollowLeader branche l'ordonnanceur sur l'élection (internal/app/veridian_leader.go).
func (s *AutomationScheduler) VeridianFollowLeader(leads func() bool) {
	if leads == nil {
		automationSchedulerLeaders.Delete(s)
		return
	}
	automationSchedulerLeaders.Store(s, leads)
}

// veridianLeads : vrai si cette copie peut ordonnancer. Sans élection branchée (une copie, essais), il ordonnance.
func (s *AutomationScheduler) veridianLeads() bool {
	if f, ok := automationSchedulerLeaders.Load(s); ok {
		return f.(func() bool)()
	}
	return true
}

// VeridianFollowsLeader : vrai si une élection est branchée sur cet ordonnanceur (lu par l'essai du câblage).
func (s *AutomationScheduler) VeridianFollowsLeader() bool {
	_, ok := automationSchedulerLeaders.Load(s)
	return ok
}
