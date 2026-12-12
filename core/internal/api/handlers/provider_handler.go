package handlers

import (
	"net/http"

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
