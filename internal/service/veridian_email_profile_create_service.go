package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/pkg/logger"
	"github.com/google/uuid"
)

// Veridian fork — lot 3 « page Profils d'envoi » (08/10/2026).
//
// emailProfiles.create : un profil SMTP et, si demandée, sa boîte IMAP liée,
// écrits dans UN SEUL workspaceRepo.Update. Tout est validé (et les secrets
// chiffrés) en mémoire avant l'écriture : une erreur ne laisse rien derrière
// elle. Propriétaire, ou membre avec l'écriture sur le workspace (fiche 79).
// Le profil naît hors rotation, non vérifié ; le secret n'est jamais renvoyé.

type veridianEmailProfileCreateService struct {
	repo        domain.WorkspaceRepository
	authService domain.AuthService
	secretKey   string
	logger      logger.Logger
	hubMail     domain.VeridianHubMail // profil « Gmail (Hub) » ; nil : type refusé (fiche 112)
	// hubUserOf lit le hub_user_id de la personne en base (l'utilisateur de la session ne le porte pas toujours :
	// mesuré en prod le 19/12, 400 « compte non relié » pour Robert connecté par le Hub).
	hubUserOf func(ctx context.Context, userID string) (string, error)
}

// SetHubUserResolver branche la lecture du hub_user_id en base (câblage).
func (s *veridianEmailProfileCreateService) SetHubUserResolver(f func(ctx context.Context, userID string) (string, error)) {
	s.hubUserOf = f
}

func NewVeridianEmailProfileCreateService(
	repo domain.WorkspaceRepository,
	auth domain.AuthService,
	secretKey string,
	log logger.Logger,
	hubMail ...domain.VeridianHubMail, // le client du Hub pour le type gmail_hub (fiche 112)
) domain.VeridianEmailProfileCreateService {
	s := &veridianEmailProfileCreateService{repo: repo, authService: auth, secretKey: secretKey, logger: log}
	if len(hubMail) > 0 {
		s.hubMail = hubMail[0]
	}
	return s
}

var _ domain.VeridianHubGmailService = (*veridianEmailProfileCreateService)(nil)

func (s *veridianEmailProfileCreateService) CreateEmailProfile(ctx context.Context, req domain.VeridianCreateEmailProfileRequest) (*domain.VeridianCreateEmailProfileResult, error) {
	if err := req.Validate(); err != nil {
		return nil, domain.NewValidationError(err.Error())
	}
	ctx, user, _, err := s.authService.AuthenticateUserForWorkspace(ctx, req.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("failed to authenticate user: %w", err)
	}
	userWorkspace, err := s.repo.GetUserWorkspace(ctx, user.ID, req.WorkspaceID)
	if err != nil {
		return nil, err
	}
	// Fiche 79 : proprietaire, ou membre (cle API comprise) avec l'ecriture sur le workspace.
	// Le profil cree est un transport SMTP + une boite IMAP, les deux types ouverts.
	if err := veridianIntegrationWriteAllowed(userWorkspace, domain.IntegrationTypeEmail); err != nil {
		return nil, err
	}
	workspace, err := s.repo.GetByID(ctx, req.WorkspaceID)
	if err != nil {
		return nil, err
	}

	if req.Type == domain.VeridianCreateProfileTypeGmailHub {
		return s.createHubGmailProfiles(ctx, user, workspace, req)
	}

	provider, imap, err := veridianBuildProfileFromRequest(req)
	if err != nil {
		return nil, domain.NewValidationError(err.Error())
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(req.SenderEmail)
	}
	now := time.Now().UTC()
	result := &domain.VeridianCreateEmailProfileResult{IntegrationID: uuid.New().String()}

	if imap != nil {
		result.IMAPIntegrationID = uuid.New().String()
		inbox := domain.Integration{
			ID: result.IMAPIntegrationID, Name: name + " (IMAP)", Type: domain.IntegrationTypeIMAP,
			IMAPSettings: imap, CreatedAt: now, UpdatedAt: now,
		}
		if err := inbox.Validate(s.secretKey); err != nil {
			return nil, domain.NewValidationError(err.Error())
		}
		workspace.AddIntegration(inbox)
		provider.VeridianReturnIMAPIntegrationID = result.IMAPIntegrationID
	}

	integration := domain.Integration{
		ID: result.IntegrationID, Name: name, Type: domain.IntegrationTypeEmail,
		EmailProvider: *provider, CreatedAt: now, UpdatedAt: now,
	}
	if err := integration.Validate(s.secretKey); err != nil {
		return nil, domain.NewValidationError(err.Error())
	}
	if err := workspace.ValidateVeridianReturnIMAPLink(&integration.EmailProvider); err != nil {
		return nil, err
	}
	workspace.AddIntegration(integration)

	if err := s.repo.Update(ctx, workspace); err != nil {
		s.logger.WithField("workspace_id", req.WorkspaceID).WithField("error", err.Error()).Error("Failed to save new email profile")
		return nil, err
	}
	return result, nil
}

// veridianBuildProfileFromRequest assemble le transport et la boîte de retour.
// Fonction pure, testée sans base. Gmail : hôtes et ports imposés, plafond 30
// par défaut, cadence technique 1 par minute. SMTP : 60 par minute.
func veridianBuildProfileFromRequest(req domain.VeridianCreateEmailProfileRequest) (*domain.EmailProvider, *domain.IMAPSettings, error) {
	email := strings.ToLower(strings.TrimSpace(req.SenderEmail))
	sender := domain.EmailSender{ID: uuid.New().String(), Email: email, Name: strings.TrimSpace(req.SenderName), IsDefault: true}

	switch req.Type {
	case domain.VeridianCreateProfileTypeGmailHub:
		// Aucun mot de passe ni réglage SMTP : l'hôte réservé aiguille l'envoi vers le Hub. Plafond de départ 30
		// (chauffe) comme tout profil Gmail, plafond maximal selon le type du compte (450 gratuit, 1 800 Workspace).
		cap := req.ProfileDailyCap
		if cap <= 0 {
			cap = domain.VeridianGmailDefaultDailyCap
		}
		if req.HubUserID == "" || req.HubMailAccountID == "" {
			return nil, nil, fmt.Errorf("compte Gmail du Hub non résolu")
		}
		if sender.Name == "" {
			sender.Name = email
		}
		return &domain.EmailProvider{
			Kind: domain.EmailProviderKindSMTP,
			SMTP: &domain.SMTPSettings{Host: domain.VeridianHubGmailHost, Port: 443, UseTLS: true, AuthType: "basic", Username: email,
				VeridianHubUserID: req.HubUserID, VeridianHubMailAccountID: req.HubMailAccountID},
			Senders:                  []domain.EmailSender{sender},
			RateLimitPerMinute:       domain.VeridianCreateProfileGmailRatePerMinute,
			VeridianProfileDailyCap:  cap,
			VeridianGmailAccountType: req.GmailAccountType,
		}, nil, nil
	case domain.VeridianCreateProfileTypeGmailAppPassword:
		password := strings.ReplaceAll(req.AppPassword, " ", "")
		cap := req.ProfileDailyCap
		if cap <= 0 {
			cap = domain.VeridianGmailDefaultDailyCap
		}
		provider := &domain.EmailProvider{
			Kind: domain.EmailProviderKindSMTP,
			SMTP: &domain.SMTPSettings{
				Host: domain.VeridianGmailSMTPHost, Port: domain.VeridianGmailSMTPPort, UseTLS: true,
				AuthType: "basic", Username: email, Password: password,
			},
			Senders:                  []domain.EmailSender{sender},
			RateLimitPerMinute:       domain.VeridianCreateProfileGmailRatePerMinute,
			VeridianProfileDailyCap:  cap,
			VeridianGmailAccountType: req.GmailAccountType,
		}
		imap := &domain.IMAPSettings{
			Host: domain.VeridianGmailIMAPHost, Port: domain.VeridianGmailIMAPPort, UseTLS: true,
			Username: email, Password: password, Folder: domain.DefaultIMAPFolder,
		}
		return provider, imap, nil
	case domain.VeridianCreateProfileTypeSMTPIMAP:
		provider := &domain.EmailProvider{
			Kind: domain.EmailProviderKindSMTP,
			SMTP: &domain.SMTPSettings{
				Host: strings.TrimSpace(req.SMTP.Host), Port: req.SMTP.Port, UseTLS: req.SMTP.UseTLS,
				AuthType: "basic", Username: strings.TrimSpace(req.SMTP.Username), Password: req.SMTP.Password,
			},
			Senders:                 []domain.EmailSender{sender},
			RateLimitPerMinute:      domain.VeridianCreateProfileDefaultRatePerMinute,
			VeridianProfileDailyCap: req.ProfileDailyCap,
		}
		if req.IMAP == nil {
			return provider, nil, nil
		}
		folder := strings.TrimSpace(req.IMAP.Folder)
		if folder == "" {
			folder = domain.DefaultIMAPFolder
		}
		imap := &domain.IMAPSettings{
			Host: strings.TrimSpace(req.IMAP.Host), Port: req.IMAP.Port, UseTLS: req.IMAP.UseTLS,
			Username: strings.TrimSpace(req.IMAP.Username), Password: req.IMAP.Password, Folder: folder,
		}
		return provider, imap, nil
	}
	return nil, nil, fmt.Errorf("unsupported profile type: %q", req.Type)
}

// Profils « Gmail (Hub) » (VER-289, VER-297, fiche 112). La personne est celle qui est authentifiée ; ses comptes sont
// lus au Hub, jamais crus de la requête. Un appel crée un profil par Gmail relié qui n'en a pas encore dans l'espace :
// rejouable, et un retour de consentement manqué se rattrape au clic suivant.
func (s *veridianEmailProfileCreateService) hubUser(ctx context.Context, user *domain.User) (string, error) {
	if s.hubMail == nil {
		return "", domain.NewValidationError("profil Gmail par le Hub indisponible sur ce serveur")
	}
	if user != nil && user.HubUserID != nil && strings.TrimSpace(*user.HubUserID) != "" {
		return *user.HubUserID, nil
	}
	if user != nil && s.hubUserOf != nil {
		if id, err := s.hubUserOf(ctx, user.ID); err == nil && strings.TrimSpace(id) != "" {
			return id, nil
		}
	}
	return "", domain.NewValidationError("compte non relié au Hub : se connecter par Veridian")
}

func veridianHubProfilesByAccount(ws *domain.Workspace) map[string]string {
	out := map[string]string{}
	for _, in := range ws.Integrations {
		if in.Type == domain.IntegrationTypeEmail && in.EmailProvider.VeridianIsHubGmailProfile() && in.EmailProvider.VeridianHubAccount() != "" {
			out[in.EmailProvider.VeridianHubAccount()] = in.ID
		}
	}
	return out
}

func (s *veridianEmailProfileCreateService) createHubGmailProfiles(ctx context.Context, user *domain.User, workspace *domain.Workspace, req domain.VeridianCreateEmailProfileRequest) (*domain.VeridianCreateEmailProfileResult, error) {
	hubUserID, err := s.hubUser(ctx, user)
	if err != nil {
		return nil, err
	}
	accts, err := s.hubMail.Comptes(ctx, hubUserID)
	if err != nil {
		return nil, domain.NewValidationError(err.Error())
	}
	if len(accts.Comptes) == 0 {
		return nil, domain.NewValidationError(domain.ErrHubGmailNotLinked.Error())
	}
	existing := veridianHubProfilesByAccount(workspace)
	result := &domain.VeridianCreateEmailProfileResult{}
	now := time.Now().UTC()
	for _, a := range accts.Comptes {
		if id := existing[a.AccountID]; id != "" {
			if result.IntegrationID == "" {
				result.IntegrationID = id
			}
			continue
		}
		if a.NeedsReauth {
			continue
		}
		r := req
		r.SenderEmail, r.GmailAccountType = a.Email, a.VeridianGmailAccountTypeFromHub()
		r.HubUserID, r.HubMailAccountID = hubUserID, a.AccountID
		r.Name = "Gmail " + a.Email
		provider, _, err := veridianBuildProfileFromRequest(r)
		if err != nil {
			return nil, domain.NewValidationError(err.Error())
		}
		integration := domain.Integration{ID: uuid.New().String(), Name: r.Name, Type: domain.IntegrationTypeEmail,
			EmailProvider: *provider, CreatedAt: now, UpdatedAt: now}
		if err := integration.Validate(s.secretKey); err != nil {
			return nil, domain.NewValidationError(err.Error())
		}
		workspace.AddIntegration(integration)
		veridianJoinMarketingPool(workspace, integration.ID)
		result.IntegrationIDs = append(result.IntegrationIDs, integration.ID)
		if len(result.IntegrationIDs) == 1 {
			result.IntegrationID = integration.ID // le premier profil créé
		}
	}
	if len(result.IntegrationIDs) == 0 {
		if result.IntegrationID != "" {
			return result, nil // tout est déjà là : rejeu
		}
		return nil, domain.NewValidationError(domain.ErrHubGmailNeedsReauth.Error())
	}
	if err := s.repo.Update(ctx, workspace); err != nil {
		s.logger.WithField("workspace_id", req.WorkspaceID).WithField("error", err.Error()).Error("Failed to save Gmail (Hub) profiles")
		return nil, err
	}
	return result, nil
}

// authorize : la personne authentifiée, membre avec l'écriture des profils d'envoi, et l'espace.
func (s *veridianEmailProfileCreateService) authorize(ctx context.Context, workspaceID string) (context.Context, *domain.User, *domain.Workspace, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return ctx, nil, nil, domain.NewValidationError("workspace_id is required")
	}
	ctx, user, _, err := s.authService.AuthenticateUserForWorkspace(ctx, workspaceID)
	if err != nil {
		return ctx, nil, nil, fmt.Errorf("failed to authenticate user: %w", err)
	}
	uw, err := s.repo.GetUserWorkspace(ctx, user.ID, workspaceID)
	if err != nil {
		return ctx, nil, nil, err
	}
	if err := veridianIntegrationWriteAllowed(uw, domain.IntegrationTypeEmail); err != nil {
		return ctx, nil, nil, err
	}
	ws, err := s.repo.GetByID(ctx, workspaceID)
	if err != nil {
		return ctx, nil, nil, err
	}
	return ctx, user, ws, nil
}

// GmailAccounts : les Gmail reliés de la personne, la limite de son plan et le profil de l'espace qui emploie chacun.
func (s *veridianEmailProfileCreateService) GmailAccounts(ctx context.Context, req domain.VeridianGmailAccountsRequest) (*domain.VeridianGmailAccountsResult, error) {
	ctx, user, ws, err := s.authorize(ctx, req.WorkspaceID)
	if err != nil {
		return nil, err
	}
	hubUserID, err := s.hubUser(ctx, user)
	if err != nil {
		return nil, err
	}
	accts, err := s.hubMail.Comptes(ctx, hubUserID)
	if err != nil {
		return nil, domain.NewValidationError(err.Error())
	}
	byAcct := veridianHubProfilesByAccount(ws)
	out := &domain.VeridianGmailAccountsResult{Limite: accts.Limite, Comptes: []domain.VeridianGmailAccountView{}}
	for _, a := range accts.Comptes {
		out.Comptes = append(out.Comptes, domain.VeridianGmailAccountView{VeridianHubGmailAccount: a, IntegrationID: byAcct[a.AccountID]})
	}
	return out, nil
}

// DisconnectGmail révoque au Hub le jeton Google d'un profil « Gmail (Hub) » de l'espace. Seul le propriétaire du
// compte Google le révoque (il peut servir dans ses autres espaces) ; la console supprime ensuite le profil
// (workspaces.deleteIntegration). Un compte déjà parti au Hub n'est pas une erreur.
func (s *veridianEmailProfileCreateService) DisconnectGmail(ctx context.Context, req domain.VeridianDisconnectGmailRequest) error {
	ctx, user, ws, err := s.authorize(ctx, req.WorkspaceID)
	if err != nil {
		return err
	}
	hubUserID, err := s.hubUser(ctx, user)
	if err != nil {
		return err
	}
	for _, in := range ws.Integrations {
		if in.ID != req.IntegrationID {
			continue
		}
		p := in.EmailProvider
		if in.Type != domain.IntegrationTypeEmail || !p.VeridianIsHubGmailProfile() {
			return domain.NewValidationError("ce profil n'est pas un Gmail relié au Hub")
		}
		if p.VeridianHubUser() != hubUserID {
			return domain.NewValidationError("seule la personne qui a relié ce Gmail peut le déconnecter ; le profil peut être supprimé")
		}
		if err := s.hubMail.Deconnecter(ctx, hubUserID, p.VeridianHubAccount()); err != nil {
			return domain.NewValidationError(err.Error())
		}
		return nil
	}
	return domain.NewValidationError("profil introuvable")
}

// veridianJoinMarketingPool met un Gmail relié dans le pool commercial (VER-297) : une campagne se répartit aussitôt
// entre les boîtes reliées, chacune sous son plafond (départ 30/jour). Un pool implicite (le seul profil commercial
// désigné) est repris tel quel avant l'ajout.
func veridianJoinMarketingPool(ws *domain.Workspace, id string) {
	ids := ws.Settings.VeridianMarketingEmailProviderIDs
	if len(ids) == 0 && strings.TrimSpace(ws.Settings.MarketingEmailProviderID) != "" {
		ids = []string{ws.Settings.MarketingEmailProviderID}
	}
	for _, x := range ids {
		if x == id {
			return
		}
	}
	ws.Settings.VeridianMarketingEmailProviderIDs = append(append([]string{}, ids...), id)
}
