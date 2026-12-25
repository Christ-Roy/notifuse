package veridian

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// V100 : deux index partiels, idempotents, servis au dépilage par séquence (fiche 119).
func TestV100_FileParSequence(t *testing.T) {
	var spec *Spec
	for _, s := range Default.List() {
		if s.Number == 100 {
			s := s
			spec = &s
		}
	}
	require.NotNil(t, spec, "V100 enregistrée")
	require.Len(t, spec.Workspace, 2)
	for _, s := range spec.Workspace {
		assert.True(t, strings.HasPrefix(s, "CREATE INDEX IF NOT EXISTS idx_email_queue_source_"), s)
		assert.Contains(t, s, "WHERE status = 'pending'")
	}
}
