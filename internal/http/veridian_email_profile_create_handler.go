package http

import (
	"encoding/json"
	"errors"
	"io"
	nethttp "net/http"

	"github.com/Notifuse/notifuse/internal/domain"
	"github.com/Notifuse/notifuse/internal/http/middleware"
	"github.com/Notifuse/notifuse/pkg/logger"
)

// VeridianEmailProfileCreateHandler sert POST /api/veridian/emailProfiles.create
// (lot 3, page Profils d'envoi). Réservé au propriétaire (vérifié par le
// service). La réponse ne contient que des identifiants : jamais de secret, et
// le corps de la requête n'est jamais journalisé.
type VeridianEmailProfileCreateHandler struct {
	service      domain.VeridianEmailProfileCreateService
	getJWTSecret func() ([]byte, error)
	logger       logger.Logger
}

func NewVeridianEmailProfileCreateHandler(service domain.VeridianEmailProfileCreateService, getJWTSecret func() ([]byte, error), log logger.Logger) *VeridianEmailProfileCreateHandler {
	return &VeridianEmailProfileCreateHandler{service: service, getJWTSecret: getJWTSecret, logger: log}
}

func (h *VeridianEmailProfileCreateHandler) RegisterRoutes(mux *nethttp.ServeMux) {
	requireAuth := middleware.NewAuthMiddleware(h.getJWTSecret).RequireAuth()
	mux.Handle("POST /api/veridian/emailProfiles.create", requireAuth(nethttp.HandlerFunc(h.handle)))
	// Fiche 112 (VER-297) : les Gmail reliés au Hub de la personne, la limite de son plan, et leur déconnexion.
	if _, ok := h.service.(domain.VeridianHubGmailService); ok {
		mux.Handle("GET /api/veridian/emailProfiles.gmailAccounts", requireAuth(nethttp.HandlerFunc(h.handleGmailAccounts)))
		mux.Handle("POST /api/veridian/emailProfiles.disconnectGmail", requireAuth(nethttp.HandlerFunc(h.handleDisconnectGmail)))
	}
}

func (h *VeridianEmailProfileCreateHandler) handleGmailAccounts(w nethttp.ResponseWriter, r *nethttp.Request) {
	g := h.service.(domain.VeridianHubGmailService)
	workspaceID := r.URL.Query().Get("workspace_id")
	res, err := g.GmailAccounts(r.Context(), domain.VeridianGmailAccountsRequest{WorkspaceID: workspaceID})
	h.respond(w, r, res, err, nethttp.StatusOK)
}

func (h *VeridianEmailProfileCreateHandler) handleDisconnectGmail(w nethttp.ResponseWriter, r *nethttp.Request) {
	g := h.service.(domain.VeridianHubGmailService)
	var req domain.VeridianDisconnectGmailRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		WriteJSONError(w, "invalid JSON body", nethttp.StatusBadRequest)
		return
	}
	err := g.DisconnectGmail(r.Context(), req)
	h.respond(w, r, map[string]bool{"disconnected": err == nil}, err, nethttp.StatusOK)
}

func (h *VeridianEmailProfileCreateHandler) respond(w nethttp.ResponseWriter, r *nethttp.Request, res any, err error, ok int) {
	if err != nil {
		var validationErr domain.ValidationError
		if errors.As(err, &validationErr) {
			WriteJSONError(w, validationErr.Message, nethttp.StatusBadRequest)
			return
		}
		h.logger.WithField("path", r.URL.Path).WithField("error", err.Error()).Error("Gmail (Hub) request failed")
		WriteAuthAwareError(w, err, "Gmail (Hub) request failed", nethttp.StatusInternalServerError)
		return
	}
	writeJSON(w, ok, res)
}

func (h *VeridianEmailProfileCreateHandler) handle(w nethttp.ResponseWriter, r *nethttp.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		WriteJSONError(w, "invalid body", nethttp.StatusBadRequest)
		return
	}
	var req domain.VeridianCreateEmailProfileRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		WriteJSONError(w, "invalid JSON body", nethttp.StatusBadRequest)
		return
	}
	result, err := h.service.CreateEmailProfile(r.Context(), req)
	if err != nil {
		var validationErr domain.ValidationError
		if errors.As(err, &validationErr) {
			WriteJSONError(w, validationErr.Message, nethttp.StatusBadRequest)
			return
		}
		h.logger.WithField("workspace_id", req.WorkspaceID).WithField("error", err.Error()).Error("Failed to create email profile")
		WriteAuthAwareError(w, err, "Failed to create email profile", nethttp.StatusInternalServerError)
		return
	}
	writeJSON(w, nethttp.StatusCreated, result)
}
