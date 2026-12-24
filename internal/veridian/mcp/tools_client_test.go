package mcp

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Les outils client (tools_client.go, fiche 111) : aucun ne laisse l'IA choisir l'espace ni signer au nom d'un autre.
// L'espace est forcé par le serveur, l'identité vient du jeton du Hub : un argument de ce nom serait une usurpation.
func TestClientTools_AucunChampDIdentite(t *testing.T) {
	identite := regexp.MustCompile(`^(workspace_id|tenant_id|hub_user_id|user_id|actor\w*|owner\w*|operator\w*|created_by|api_key)$`)
	require.True(t, identite.MatchString("actor_hub_user_id"), "le garde-fou voit bien un champ d'identité")
	require.NotEmpty(t, clientTools)
	for _, tl := range clientTools {
		for k := range tl.Props {
			assert.False(t, identite.MatchString(k), "%s expose %s", tl.Name, k)
		}
	}
}

func TestClientTools_ChacunDecritRouteEtMethode(t *testing.T) {
	vus := map[string]bool{}
	for _, tl := range clientTools {
		assert.NotEmpty(t, strings.TrimSpace(tl.Description), tl.Name)
		assert.True(t, strings.HasPrefix(tl.Path, "/api/"), tl.Name)
		assert.Contains(t, []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete}, tl.Method, tl.Name)
		assert.False(t, vus[tl.Path], "deux outils pour %s", tl.Path)
		vus[tl.Path] = true
		_, ok := findTool(tl.Name)
		assert.True(t, ok, "%s absent du catalogue servi", tl.Name)
	}
}

// Un outil d'envoi réel le dit en tête de description : une IA ne doit jamais croire faire un essai.
func TestClientTools_EnvoiAnnonce(t *testing.T) {
	for _, tl := range clientTools {
		low := strings.ToLower(tl.Path)
		if strings.HasSuffix(low, ".testtemplate") {
			assert.True(t, strings.HasPrefix(tl.Description, "ENVOIE un vrai mail."), tl.Name)
			assert.True(t, tl.Destructive, tl.Name)
		}
	}
}

// Fiche 116 : la pause par MX est pilotable par le client ; lever ou poser une pause écrit, lever est destructif.
func TestClientTools_MXPause(t *testing.T) {
	byName := map[string]tool{}
	for _, tl := range clientTools {
		byName[tl.Name] = tl
	}
	require.Contains(t, byName, "mx_pause_list")
	require.Contains(t, byName, "mx_pause_set")
	require.Contains(t, byName, "mx_pause_delete")
	require.False(t, byName["mx_pause_list"].Write)
	require.True(t, byName["mx_pause_set"].Write)
	require.True(t, byName["mx_pause_delete"].Write && byName["mx_pause_delete"].Destructive)
	require.Equal(t, "/api/veridian/mxPause.set", byName["mx_pause_set"].Path)
}
