package mxpause

import (
	"encoding/json"
	"errors"
	"io"
	nethttp "net/http"
	"strings"

	httpHandler "github.com/Notifuse/notifuse/internal/http"
	"github.com/Notifuse/notifuse/internal/http/middleware"
	"github.com/Notifuse/notifuse/pkg/logger"
)

// Handler sert les routes du module (voir le commentaire du paquet).
type Handler struct {
	svc          *Service
	getJWTSecret func() ([]byte, error)
	log          logger.Logger
}

// NewHandler crée le handler.
func NewHandler(svc *Service, getJWTSecret func() ([]byte, error), log logger.Logger) *Handler {
	return &Handler{svc: svc, getJWTSecret: getJWTSecret, log: log}
}

// RegisterRoutes monte les routes sur le mux.
func (h *Handler) RegisterRoutes(mux *nethttp.ServeMux) {
	auth := middleware.NewAuthMiddleware(h.getJWTSecret).RequireAuth()
	list := auth(nethttp.HandlerFunc(h.list))
	mux.Handle("GET /api/veridian/mxPause.list", list)
	mux.Handle("POST /api/veridian/mxPause.list", list)
	mux.Handle("POST /api/veridian/mxPause.set", auth(nethttp.HandlerFunc(h.set)))
	mux.Handle("POST /api/veridian/mxPause.delete", auth(nethttp.HandlerFunc(h.delete)))
}

// params lit query string puis corps JSON (1 Mo au plus). false : erreur déjà écrite.
func params(w nethttp.ResponseWriter, r *nethttp.Request) (map[string]string, bool) {
	out := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	if r.Method == nethttp.MethodPost {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			httpHandler.WriteJSONError(w, "corps illisible", nethttp.StatusBadRequest)
			return nil, false
		}
		if strings.TrimSpace(string(raw)) != "" {
			var body map[string]any
			if json.Unmarshal(raw, &body) != nil {
				httpHandler.WriteJSONError(w, "corps JSON invalide", nethttp.StatusBadRequest)
				return nil, false
			}
			for k, v := range body {
				if s, ok := v.(string); ok {
					out[k] = s
				}
			}
		}
	}
	return out, true
}

func (h *Handler) fail(w nethttp.ResponseWriter, err error, what string) {
	var ve *ValidationError
	switch {
	case errors.As(err, &ve):
		httpHandler.WriteJSONError(w, ve.Msg, nethttp.StatusBadRequest)
	case errors.Is(err, ErrNotFound):
		httpHandler.WriteJSONError(w, err.Error(), nethttp.StatusNotFound)
	default:
		h.log.WithField("error", err.Error()).Error(what + ": échec")
		httpHandler.WriteAuthAwareError(w, err, what+": échec", nethttp.StatusInternalServerError)
	}
}

func writeJSON(w nethttp.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(nethttp.StatusOK)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) list(w nethttp.ResponseWriter, r *nethttp.Request) {
	p, ok := params(w, r)
	if !ok {
		return
	}
	ps, err := h.svc.List(r.Context(), p["workspace_id"])
	if err != nil {
		h.fail(w, err, "mxPause.list")
		return
	}
	writeJSON(w, map[string]any{"pauses": ps})
}

func (h *Handler) set(w nethttp.ResponseWriter, r *nethttp.Request) {
	p, ok := params(w, r)
	if !ok {
		return
	}
	got, err := h.svc.Set(r.Context(), p["workspace_id"], p["suffix"], p["reason"])
	if err != nil {
		h.fail(w, err, "mxPause.set")
		return
	}
	writeJSON(w, map[string]any{"pause": got})
}

func (h *Handler) delete(w nethttp.ResponseWriter, r *nethttp.Request) {
	p, ok := params(w, r)
	if !ok {
		return
	}
	if err := h.svc.Delete(r.Context(), p["workspace_id"], p["suffix"]); err != nil {
		h.fail(w, err, "mxPause.delete")
		return
	}
	writeJSON(w, map[string]any{"deleted": true})
}
