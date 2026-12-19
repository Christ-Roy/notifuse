package domain

import (
	"context"
	"errors"
	"strings"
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
