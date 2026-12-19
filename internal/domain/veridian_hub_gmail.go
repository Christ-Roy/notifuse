package domain

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
)

// Veridian fork — profil « Gmail (Hub) » (19/12/2026, VER-289, fiche 112, CONTRAT-MAIL du Hub).
//
// La personne relie son Gmail AU HUB (bouton « Connecter Gmail » : consentement Google, scope gmail.send seul).
// Le jeton Google ne quitte jamais le Hub. Notifuse construit le MIME comme pour tout envoi (List-Unsubscribe,
// Message-ID, relances dans le fil) et le remet au Hub, qui l'envoie par l'API Gmail et tient le plafond de
// Google. Notifuse applique aussi ses propres plafonds par profil (défense en profondeur).

// VeridianHubGmailHost est l'hôte SMTP réservé d'un profil « Gmail (Hub) » : jamais résolu, il aiguille
// l'envoi vers le Hub (internal/service/veridian_hub_gmail_transport.go). Un nom en .internal ne sort pas.
const VeridianHubGmailHost = "gmail.hub.veridian.internal"

// VeridianCreateProfileTypeGmailHub : profil créé depuis le compte Gmail relié au Hub de la personne qui clique.
const VeridianCreateProfileTypeGmailHub = "gmail_hub"

// VeridianHubGmailAccount : le compte Gmail relié d'une personne, tel que le Hub le décrit
// (GET /api/mail/gmail/compte). Type : "gratuit" ou "workspace" ; PlafondJour : celui du Hub (90 % de Google).
type VeridianHubGmailAccount struct {
	Email       string `json:"email"`
	Type        string `json:"type"`
	AccountID   string `json:"account_id"`
	NeedsReauth bool   `json:"needs_reauth"`
	PlafondJour int    `json:"plafond_jour"`
}

// VeridianGmailAccountTypeFromHub traduit le type du Hub vers celui des profils Gmail de Notifuse.
func (a VeridianHubGmailAccount) VeridianGmailAccountTypeFromHub() string {
	if strings.EqualFold(a.Type, "workspace") {
		return "workspace"
	}
	return "personal"
}

// VeridianHubGmailAccounts : les Gmail reliés d'une personne (VER-297 : plusieurs, comme lemlist). Limite : le nombre
// de comptes que son plan permet (5 en freemium), nil = illimité ; calculée par le Hub, jamais codée ici.
type VeridianHubGmailAccounts struct {
	Comptes []VeridianHubGmailAccount `json:"comptes"`
	Limite  *int                      `json:"limite"`
}

// VeridianHubMail : ce que Notifuse demande au Hub pour un profil « Gmail (Hub) ».
type VeridianHubMail interface {
	// Comptes rend les Gmail reliés de la personne (liste vide s'il n'y en a pas).
	Comptes(ctx context.Context, hubUserID string) (*VeridianHubGmailAccounts, error)
	// Deconnecter révoque le jeton Google au Hub et oublie le compte ; un compte déjà parti n'est pas une erreur.
	Deconnecter(ctx context.Context, hubUserID, accountID string) error
	// Send remet un message MIME complet ; idempotencyKey : un UUID par envoi (l'id du message Notifuse).
	Send(ctx context.Context, hubUserID, accountID string, mime []byte, idempotencyKey string) error
}

var (
	ErrHubGmailNotLinked    = errors.New("aucun Gmail relié au compte Veridian : cliquer « Connecter Gmail »")
	ErrHubGmailNeedsReauth  = errors.New("Gmail à reconnecter : l'autorisation Google a été retirée (« Connecter Gmail »)")
	ErrHubGmailQuota        = errors.New("plafond journalier de Gmail atteint : l'envoi reprendra dans les 24 h")
	ErrHubGmailFromMismatch = errors.New("l'expéditeur doit être l'adresse du Gmail relié")
	ErrHubMailUnavailable   = errors.New("envoi Gmail par le Hub indisponible")
	ErrHubGmailOneRecipient = errors.New("un envoi Gmail par le Hub ne porte qu'un destinataire (ni copie ni copie cachée)")
)

// VeridianHubUser / VeridianHubAccount : la personne et la boîte reliée d'un profil « Gmail (Hub) » ("" sinon).
func (e *EmailProvider) VeridianHubUser() string {
	if e == nil || e.SMTP == nil {
		return ""
	}
	return e.SMTP.VeridianHubUserID
}

func (e *EmailProvider) VeridianHubAccount() string {
	if e == nil || e.SMTP == nil {
		return ""
	}
	return e.SMTP.VeridianHubMailAccountID
}

// VeridianIsHubGmailProfile dit si le profil envoie par le Gmail relié au Hub.
func (e *EmailProvider) VeridianIsHubGmailProfile() bool {
	return e != nil && e.Kind == EmailProviderKindSMTP && e.SMTP != nil &&
		strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(e.SMTP.Host), "."), VeridianHubGmailHost)
}

// VeridianReplyLocalPart : la partie locale de l'adresse de réponse d'un profil (VER-296, fiche 112), son id sans tirets.
// Un UUID aléatoire : l'adresse ne se devine pas, et elle désigne un seul profil de toute la plateforme.
func VeridianReplyLocalPart(integrationID string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(integrationID), "-", ""))
}

// VeridianReplyAddress : l'adresse de réponse d'un profil sur le domaine de réponse reçu par le MX de Notifuse
// (VERIDIAN_REPLY_DOMAIN). Vide si l'un des deux manque.
func VeridianReplyAddress(integrationID, replyDomain string) string {
	l, d := VeridianReplyLocalPart(integrationID), strings.ToLower(strings.TrimSpace(replyDomain))
	if l == "" || d == "" {
		return ""
	}
	return l + "@" + d
}

// VeridianGmailAccountsRequest / VeridianDisconnectGmailRequest : les routes emailProfiles.gmailAccounts et
// emailProfiles.disconnectGmail (fiche 112). La personne est toujours celle qui est authentifiée.
type VeridianGmailAccountsRequest struct {
	WorkspaceID string `json:"workspace_id"`
}

type VeridianDisconnectGmailRequest struct {
	WorkspaceID   string `json:"workspace_id"`
	IntegrationID string `json:"integration_id"`
}

// VeridianGmailAccountView : un Gmail relié, et le profil qui l'emploie dans l'espace (vide s'il n'y en a pas).
type VeridianGmailAccountView struct {
	VeridianHubGmailAccount
	IntegrationID string `json:"integration_id,omitempty"`
}

type VeridianGmailAccountsResult struct {
	Comptes []VeridianGmailAccountView `json:"comptes"`
	Limite  *int                       `json:"limite"`
}

// VeridianHubGmailService : liste et déconnexion des Gmail reliés au Hub (servi par le service de création de profil).
type VeridianHubGmailService interface {
	GmailAccounts(ctx context.Context, req VeridianGmailAccountsRequest) (*VeridianGmailAccountsResult, error)
	DisconnectGmail(ctx context.Context, req VeridianDisconnectGmailRequest) error
}

// Jeton de réponse par envoi (VER-297, 19/12) : Gmail réécrit le Message-ID et le scope gmail.send ne permet pas de
// relire l'en-tête final ; le rattachement d'une réponse à SON envoi passe donc par l'adresse de réponse elle-même :
// <12 premiers caractères du profil>+<UUID nu de l'envoi>@<domaine de réponse> (49 caractères de partie locale, 64 permis).
const VeridianReplyProfilePrefixLen = 12

var veridianReplyTokenRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,48}$`)

// VeridianReplyAddressFor : l'adresse de réponse d'UN envoi. Sans id de message valable, l'adresse du profil seul.
func VeridianReplyAddressFor(integrationID, messageID, replyDomain string) string {
	messageID = VeridianBareMessageUUID(messageID) // l'espace est connu à la réception : l'UUID nu suffit et tient en 64
	l, d := VeridianReplyLocalPart(integrationID), strings.ToLower(strings.TrimSpace(replyDomain))
	if l == "" || d == "" {
		return ""
	}
	if !veridianReplyTokenRE.MatchString(messageID) || len(l) < VeridianReplyProfilePrefixLen {
		return l + "@" + d
	}
	return l[:VeridianReplyProfilePrefixLen] + "+" + messageID + "@" + d
}

// VeridianParseReplyAddress lit une adresse de réponse : le préfixe (ou l'id complet) du profil et l'id de l'envoi
// ("" pour l'ancienne forme sans jeton). ok=false si l'adresse n'est pas sur le domaine de réponse.
func VeridianParseReplyAddress(address, replyDomain string) (profile, messageID string, ok bool) {
	a := strings.ToLower(strings.Trim(strings.TrimSpace(address), "<>"))
	d := strings.ToLower(strings.TrimSpace(replyDomain))
	at := strings.LastIndexByte(a, '@')
	if d == "" || at <= 0 || a[at+1:] != d {
		return "", "", false
	}
	// L'id du message garde sa casse d'origine : on la relit dans l'adresse brute.
	raw := strings.Trim(strings.TrimSpace(address), "<>")
	local := raw[:strings.LastIndexByte(raw, '@')]
	profile, messageID, _ = strings.Cut(local, "+")
	if messageID != "" && !veridianReplyTokenRE.MatchString(messageID) {
		messageID = ""
	}
	return strings.ToLower(profile), messageID, profile != ""
}

// Le domaine de réponse en vigueur (VERIDIAN_REPLY_DOMAIN), source unique pour l'envoi, la détection et l'ingestion.
var (
	veridianReplyDomainMu sync.RWMutex
	veridianReplyDomain   string
)

// SetVeridianReplyDomain pose le domaine de réponse, au câblage ("" = éteint).
func SetVeridianReplyDomain(d string) {
	veridianReplyDomainMu.Lock()
	defer veridianReplyDomainMu.Unlock()
	veridianReplyDomain = strings.ToLower(strings.TrimSpace(d))
}

// VeridianReplyDomain rend le domaine de réponse en vigueur.
func VeridianReplyDomain() string {
	veridianReplyDomainMu.RLock()
	defer veridianReplyDomainMu.RUnlock()
	return veridianReplyDomain
}

// VeridianReplyTokensIn rend les ids d'envoi (UUID nus) portés par des adresses de réponse parmi les destinataires.
func VeridianReplyTokensIn(recipients []string) []string {
	d := VeridianReplyDomain()
	if d == "" {
		return nil
	}
	var out []string
	for _, r := range recipients {
		a := strings.TrimSpace(r)
		if lt := strings.LastIndexByte(a, '<'); lt >= 0 {
			if gt := strings.IndexByte(a[lt:], '>'); gt >= 0 {
				a = a[lt+1 : lt+gt]
			}
		}
		if _, token, ok := VeridianParseReplyAddress(a, d); ok && token != "" {
			out = append(out, token)
		}
	}
	return out
}
