package hubmail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Notifuse/notifuse/internal/domain"
)

type fauxHub struct {
	jetons int
	refuse int // nombre de 401 à rendre avant d'accepter
	envoi  map[string]any
	statut int
	erreur string
	compte int
	deco   []string
	decoSt int
}

func (f *fauxHub) serve(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/oauth/token":
			require.NoError(t, r.ParseForm())
			assert.Equal(t, "client_credentials", r.Form.Get("grant_type"))
			assert.Equal(t, "mail:envoi", r.Form.Get("scope"))
			f.jetons++
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "mcps_" + string(rune('a'+f.jetons)), "expires_in": 600})
		case "/api/mail/gmail/deconnecter":
			raw, _ := io.ReadAll(r.Body)
			f.deco = append(f.deco, string(raw))
			if f.decoSt != 0 {
				w.WriteHeader(f.decoSt)
			}
		case "/api/mail/gmail/comptes":
			if f.refuse > 0 {
				f.refuse--
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if f.compte == http.StatusNotFound {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			cinq := 5
			_ = json.NewEncoder(w).Encode(domain.VeridianHubGmailAccounts{Limite: &cinq, Comptes: []domain.VeridianHubGmailAccount{
				{Email: "r@gmail.com", Type: "gratuit", AccountID: "acc1", PlafondJour: 450},
				{Email: "v@veridian.site", Type: "workspace", AccountID: "acc2", PlafondJour: 1800},
				{Email: "", AccountID: "incomplet"}}})
		case "/api/mail/gmail/envoyer":
			assert.True(t, strings.HasPrefix(r.Header.Get("Authorization"), "Bearer mcps_"))
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &f.envoi)
			if f.statut != 0 {
				w.WriteHeader(f.statut)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": f.erreur})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"message_id": "g1"})
		}
	}))
}

func TestCompte_JetonEnCacheEt401ReprendUnJetonNeuf(t *testing.T) {
	f := &fauxHub{}
	srv := f.serve(t)
	defer srv.Close()
	c := New(srv.URL, "id", "secret")
	a, err := c.Comptes(context.Background(), "u1")
	require.NoError(t, err)
	require.Len(t, a.Comptes, 2, "un compte incomplet est écarté")
	assert.Equal(t, 5, *a.Limite)
	assert.Equal(t, "personal", a.Comptes[0].VeridianGmailAccountTypeFromHub())
	assert.Equal(t, "workspace", a.Comptes[1].VeridianGmailAccountTypeFromHub())
	_, err = c.Comptes(context.Background(), "u1")
	require.NoError(t, err)
	assert.Equal(t, 1, f.jetons, "le jeton est gardé en cache")
	f.refuse = 1
	_, err = c.Comptes(context.Background(), "u1")
	require.NoError(t, err)
	assert.Equal(t, 2, f.jetons, "un 401 reprend un jeton neuf, une fois")
}

func TestCompte_AucunGmailRelie(t *testing.T) {
	f := &fauxHub{compte: http.StatusNotFound}
	srv := f.serve(t)
	defer srv.Close()
	a, err := New(srv.URL, "id", "secret").Comptes(context.Background(), "u1")
	require.NoError(t, err)
	assert.Empty(t, a.Comptes)
}

func TestDeconnecter_RevoqueEtCompteDejaPartiAccepte(t *testing.T) {
	f := &fauxHub{}
	srv := f.serve(t)
	defer srv.Close()
	c := New(srv.URL, "id", "secret")
	require.NoError(t, c.Deconnecter(context.Background(), "u1", "acc2"))
	assert.JSONEq(t, `{"hub_user_id":"u1","account_id":"acc2"}`, f.deco[0])
	f.decoSt = http.StatusNotFound
	assert.NoError(t, c.Deconnecter(context.Background(), "u1", "acc2"), "déjà parti : pas une erreur")
	f.decoSt = http.StatusInternalServerError
	assert.ErrorIs(t, c.Deconnecter(context.Background(), "u1", "acc2"), domain.ErrHubMailUnavailable)
}

func TestSend_RemetLeMIMEEtLIdempotence(t *testing.T) {
	f := &fauxHub{}
	srv := f.serve(t)
	defer srv.Close()
	mime := []byte("From: r@gmail.com\r\nSubject: s\r\n\r\ncorps")
	require.NoError(t, New(srv.URL, "id", "secret").Send(context.Background(), "u1", "acc1", mime, "msg-1"))
	got, _ := base64.StdEncoding.DecodeString(f.envoi["raw_mime_base64"].(string))
	assert.Equal(t, mime, got)
	assert.Equal(t, IdempotencyUUID("msg-1"), f.envoi["idempotency_key"])
	assert.Equal(t, "acc1", f.envoi["account_id"])
	assert.Equal(t, "notifuse", f.envoi["app_source"])
}

func TestSend_RefusDuHubTraduits(t *testing.T) {
	cas := []struct {
		statut  int
		erreur  string
		attendu error
	}{
		{http.StatusPreconditionFailed, "needs_reauth", domain.ErrHubGmailNeedsReauth},
		{http.StatusTooManyRequests, "quota_gmail_journalier", domain.ErrHubGmailQuota},
		{http.StatusUnprocessableEntity, "provider_not_linked", domain.ErrHubGmailNotLinked},
		{http.StatusUnprocessableEntity, "from_mismatch", domain.ErrHubGmailFromMismatch},
		{http.StatusUnprocessableEntity, "un_seul_destinataire", domain.ErrHubGmailOneRecipient},
		{http.StatusInternalServerError, "internal_error", domain.ErrHubMailUnavailable},
	}
	for _, k := range cas {
		f := &fauxHub{statut: k.statut, erreur: k.erreur}
		srv := f.serve(t)
		err := New(srv.URL, "id", "secret").Send(context.Background(), "u1", "acc1", []byte("x"), "k")
		srv.Close()
		assert.True(t, errors.Is(err, k.attendu), "%d %s : %v", k.statut, k.erreur, err)
	}
}

func TestNew_SansConfigurationRendNil(t *testing.T) {
	assert.Nil(t, New("", "id", "s"))
	assert.Nil(t, New("https://hub", "", "s"))
	assert.Nil(t, New("https://hub", "id", ""))
}

// Prod, 19/12 : le Hub refusait (400 invalid_payload) la clé « robertbrunon_<uuid> » ; il exige un UUID.
func TestIdempotencyUUID(t *testing.T) {
	assert.Equal(t, "6ad55bba-00e4-41a0-be73-f8f9542207e7", IdempotencyUUID("robertbrunon_6ad55bba-00e4-41a0-be73-f8f9542207e7"))
	assert.Equal(t, "6ad55bba-00e4-41a0-be73-f8f9542207e7", IdempotencyUUID("6ad55bba-00e4-41a0-be73-f8f9542207e7"))
	a, b := IdempotencyUUID("message-123"), IdempotencyUUID("message-123")
	assert.Equal(t, a, b, "une relance garde la même clé")
	assert.NotEqual(t, a, IdempotencyUUID("message-124"))
	_, err := uuid.Parse(a)
	assert.NoError(t, err)
}

func TestSend_CleIdempotenceToujoursUnUUID(t *testing.T) {
	f := &fauxHub{}
	srv := f.serve(t)
	defer srv.Close()
	require.NoError(t, New(srv.URL, "id", "secret").Send(context.Background(), "u1", "acc1", []byte("x"), "robertbrunon_6ad55bba-00e4-41a0-be73-f8f9542207e7"))
	assert.Equal(t, "6ad55bba-00e4-41a0-be73-f8f9542207e7", f.envoi["idempotency_key"])
}
