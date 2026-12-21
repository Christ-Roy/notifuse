package notifuse_mjml

// veridianSceller ajoute le sceau serveur d'un lien de suivi (fiche 113). Sans clé posée (tests, outils), le lien sort
// tel que l'amont le produisait.
func veridianSceller(lien, sep, sceauLien string) string {
	if sceauLien == "" {
		return lien
	}
	return lien + sep + "s=" + sceauLien
}
