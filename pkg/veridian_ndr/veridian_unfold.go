package veridian_ndr

import (
	"regexp"
	"strings"
)

// Champ Diagnostic-Code REPLIÉ (24/12/2026, fiche 17). RFC 3464 suit le pliage de RFC 5322 : une ligne trop longue
// continue sur les lignes suivantes qui commencent par une espace ou une tabulation. Postfix replie vers 78
// caractères ; avec une adresse longue, « 554 5.7.1 <adresse>: Relay access denied » arrivait coupé en
// « … : Relay access », et le refus (adresse morte, VER-220) restait classé en refus de politique.
// Relevé sur blogsanimauxj0 (robertbrunon) : 8 rejets sur 15 rangés en politique pour cette seule raison.

var diagnosticStartRe = regexp.MustCompile(`(?im)^diagnostic-code:[ \t]*`)

// diagnosticField rend la valeur ENTIÈRE du premier champ Diagnostic-Code (lignes de continuation jointes par une
// espace), ou "" s'il n'y en a pas.
func diagnosticField(text string) string {
	loc := diagnosticStartRe.FindStringIndex(text)
	if loc == nil {
		return ""
	}
	rest := text[loc[1]:]
	var parts []string
	for i, line := range strings.Split(rest, "\n") {
		line = strings.TrimRight(line, "\r")
		if i > 0 {
			if line == "" || (line[0] != ' ' && line[0] != '\t') {
				break
			}
		}
		if t := strings.TrimSpace(line); t != "" {
			parts = append(parts, t)
		}
		if i >= 20 { // borne : un diagnostic n'a pas vingt lignes
			break
		}
	}
	return strings.Join(parts, " ")
}
