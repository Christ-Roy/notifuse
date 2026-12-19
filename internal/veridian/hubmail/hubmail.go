// Package hubmail : le client du Mail Gateway du Hub pour les profils « Gmail (Hub) » (19/12/2026, VER-289,
// fiche 112, CONTRAT-MAIL du Hub).
//
//	GET  <hub>/api/mail/gmail/comptes?hub_user_id=…  les Gmail reliés d'une personne et la limite de son plan
//	POST <hub>/api/mail/gmail/deconnecter             révoque le jeton Google d'un compte (VER-297)
//	POST <hub>/api/mail/gmail/envoyer                 le MIME complet de Notifuse (un destinataire), envoyé par l'API Gmail du Hub
//
// Authentification : jeton `mcps_` du compte de service de Mail (portée mail:envoi), obtenu par
// client_credentials et gardé en cache jusqu'à une minute de son expiration ; un 401 en reprend un neuf, une fois.
// Le jeton Google ne quitte jamais le Hub.
package hubmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Notifuse/notifuse/internal/domain"
)

const userAgent = "veridian-notifuse-hubmail/1.0" // Cloudflare refuse les clients sans nom (403 1010)

type Client struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
	HTTP         *http.Client
	Now          func() time.Time

	mu     sync.Mutex
	jeton  string
	expire time.Time
}

// New rend nil si la configuration manque : le type gmail_hub reste alors refusé, rien d'autre ne change.
func New(baseURL, clientID, clientSecret string) *Client {
	if strings.TrimSpace(baseURL) == "" || clientID == "" || clientSecret == "" {
		return nil
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), ClientID: clientID, ClientSecret: clientSecret,
		HTTP: &http.Client{Timeout: 30 * time.Second}, Now: time.Now}
}

func (c *Client) token(ctx context.Context, neuf bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !neuf && c.jeton != "" && c.Now().Before(c.expire) {
		return c.jeton, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.ClientID}, "client_secret": {c.ClientSecret}, "scope": {"mail:envoi"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w : jeton du Hub injoignable", domain.ErrHubMailUnavailable)
	}
	defer res.Body.Close()
	var t struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&t) != nil || t.AccessToken == "" {
		return "", fmt.Errorf("%w : jeton du compte de service refusé (HTTP %d)", domain.ErrHubMailUnavailable, res.StatusCode)
	}
	if t.ExpiresIn <= 0 {
		t.ExpiresIn = 600
	}
	c.jeton, c.expire = t.AccessToken, c.Now().Add(time.Duration(t.ExpiresIn)*time.Second-time.Minute)
	return c.jeton, nil
}

// do appelle le Hub avec le jeton ; un 401 jette le jeton en cache et réessaie une fois avec un neuf.
func (c *Client) do(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	for essai := 0; essai < 2; essai++ {
		tok, err := c.token(ctx, essai > 0)
		if err != nil {
			return 0, nil, err
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rd)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("User-Agent", userAgent)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := c.HTTP.Do(req)
		if err != nil {
			return 0, nil, fmt.Errorf("%w : Hub injoignable", domain.ErrHubMailUnavailable)
		}
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized && essai == 0 {
			continue
		}
		return res.StatusCode, raw, nil
	}
	return 0, nil, fmt.Errorf("%w : jeton refusé deux fois", domain.ErrHubMailUnavailable)
}

func (c *Client) Comptes(ctx context.Context, hubUserID string) (*domain.VeridianHubGmailAccounts, error) {
	st, raw, err := c.do(ctx, http.MethodGet, "/api/mail/gmail/comptes?hub_user_id="+url.QueryEscape(hubUserID), nil)
	if err != nil {
		return nil, err
	}
	switch st {
	case http.StatusOK:
		var a domain.VeridianHubGmailAccounts
		if json.Unmarshal(raw, &a) != nil {
			return nil, fmt.Errorf("%w : réponse du Hub illisible", domain.ErrHubMailUnavailable)
		}
		ok := a.Comptes[:0]
		for _, x := range a.Comptes {
			if x.Email != "" && x.AccountID != "" {
				ok = append(ok, x)
			}
		}
		a.Comptes = ok
		return &a, nil
	case http.StatusNotFound:
		return &domain.VeridianHubGmailAccounts{}, nil
	default:
		return nil, fmt.Errorf("%w : HTTP %d", domain.ErrHubMailUnavailable, st)
	}
}

func (c *Client) Deconnecter(ctx context.Context, hubUserID, accountID string) error {
	body, _ := json.Marshal(map[string]string{"hub_user_id": hubUserID, "account_id": accountID})
	st, _, err := c.do(ctx, http.MethodPost, "/api/mail/gmail/deconnecter", body)
	if err != nil {
		return err
	}
	if st == http.StatusOK || st == http.StatusNoContent || st == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("%w : déconnexion refusée (HTTP %d)", domain.ErrHubMailUnavailable, st)
}

func (c *Client) Send(ctx context.Context, hubUserID, accountID string, mime []byte, idempotencyKey string) error {
	body, _ := json.Marshal(map[string]any{
		"hub_user_id": hubUserID, "account_id": accountID, "raw_mime_base64": base64.StdEncoding.EncodeToString(mime),
		"idempotency_key": IdempotencyUUID(idempotencyKey), "app_source": "notifuse",
	})
	st, raw, err := c.do(ctx, http.MethodPost, "/api/mail/gmail/envoyer", body)
	if err != nil {
		return err
	}
	if st == http.StatusOK {
		return nil
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	switch {
	case st == http.StatusPreconditionFailed || e.Error == "needs_reauth":
		return domain.ErrHubGmailNeedsReauth
	case st == http.StatusTooManyRequests:
		return domain.ErrHubGmailQuota
	case e.Error == "provider_not_linked":
		return domain.ErrHubGmailNotLinked
	case e.Error == "from_mismatch":
		return domain.ErrHubGmailFromMismatch
	case e.Error == "un_seul_destinataire":
		return domain.ErrHubGmailOneRecipient
	}
	return fmt.Errorf("%w : HTTP %d %s", domain.ErrHubMailUnavailable, st, e.Error)
}

var _ domain.VeridianHubMail = (*Client)(nil)

// IdempotencyUUID : la clé d'idempotence que le Hub exige est un UUID (mesuré en prod le 19/12 : 400 invalid_payload
// pour « robertbrunon_<uuid> »). L'UUID nu de l'envoi s'il y en a un, sinon un UUID stable dérivé de l'id : une
// relance du même envoi garde la même clé, deux envois n'ont jamais la même.
func IdempotencyUUID(messageID string) string {
	if u, err := uuid.Parse(domain.VeridianBareMessageUUID(messageID)); err == nil {
		return u.String()
	}
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("notifuse-message:"+messageID)).String()
}
