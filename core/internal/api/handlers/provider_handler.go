package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/go-chi/chi/v5"
)

// ProviderHandler exposes the registered proxy providers. They live in code,
// not the database, so there is no service or repository layer.
type ProviderHandler struct {
	logger *logger.Logger
}

// NewProviderHandler creates a new ProviderHandler
func NewProviderHandler(log *logger.Logger) *ProviderHandler {
	return &ProviderHandler{logger: log}
}

// List returns every provider with its config fields, sponsors first.
//
//	@Summary		List proxy providers
//	@Description	Providers that can back a proxy source, with the config fields the source form needs. Sponsors first.
//	@Tags			sources
//	@Produce		json
//	@Success		200	{object}	map[string]interface{}	"{providers: [...]}"
//	@Security		BearerAuth
//	@Router			/providers [get]
func (h *ProviderHandler) List(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"providers": providers.List()})
}

// Logo serves a provider's embedded SVG logo. Public so <img> works without a token.
//
//	@Summary		Provider logo
//	@Tags			sources
//	@Produce		image/svg+xml
//	@Param			id	path	string	true	"Provider ID"
//	@Success		200
//	@Failure		404
//	@Router			/providers/{id}/logo [get]
func (h *ProviderHandler) Logo(w http.ResponseWriter, r *http.Request) {
	svg, ok := providers.Logo(chi.URLParam(r, "id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	// Embedded files are trusted, but keep any script in an SVG from running.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	_, _ = w.Write(svg)
}

// Preview shows what a provider would dial for a target, before the source
// is saved. The password is always masked.
//
//	@Summary		Preview a target
//	@Description	Renders the upstream address, username and password a provider would use for a target (e.g. country-us-session-abc123-ttl-30m). Only for providers with the preview capability. The password is masked.
//	@Tags			sources
//	@Accept			json
//	@Produce		json
//	@Param			id		path	string	true	"Provider ID"
//	@Param			body	body	object	true	"{config: {...}, target: \"country-us-session-abc123\"}"
//	@Success		200	{object}	map[string]string	"{address, username, password}"
//	@Failure		400
//	@Failure		404
//	@Security		BearerAuth
//	@Router			/providers/{id}/preview [post]
func (h *ProviderHandler) Preview(w http.ResponseWriter, r *http.Request) {
	p, err := providers.Get(chi.URLParam(r, "id"))
	pv, isPreviewer := p.(providers.Previewer)
	tp, isTargeter := p.(providers.Targeter)
	if err != nil || !isPreviewer || !isTargeter {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Config json.RawMessage `json:"config"`
		Target string          `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if err := p.Validate(req.Config); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	_, target, err := providers.ParseTargetUsername("x-" + req.Target)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	tg, err := tp.Targeting(req.Config)
	if err != nil || tg == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "this config uses no target placeholders"})
		return
	}
	if missing := tg.Supports(target); len(missing) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "this config doesn't support: " + strings.Join(missing, ", ")})
		return
	}
	up, err := pv.PreviewUpstream(req.Config)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	up.Password = "********"
	out, err := tg.Apply(up, target)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"address": out.Address, "username": out.Username, "password": out.Password})
}
