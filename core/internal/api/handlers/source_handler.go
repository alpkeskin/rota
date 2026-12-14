package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/internal/services"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/go-chi/chi/v5"
)

// SourceHandler handles proxy source CRUD + manual fetch
type SourceHandler struct {
	sourceRepo *repository.SourceRepository
	sourceSvc  *services.SourceService
	balanceSvc *services.BalanceService
	logger     *logger.Logger
}

// NewSourceHandler creates a new SourceHandler
func NewSourceHandler(
	sourceRepo *repository.SourceRepository,
	sourceSvc *services.SourceService,
	log *logger.Logger,
) *SourceHandler {
	return &SourceHandler{
		sourceRepo: sourceRepo,
		sourceSvc:  sourceSvc,
		logger:     log,
	}
}

// List returns all proxy sources
func (h *SourceHandler) List(w http.ResponseWriter, r *http.Request) {
	sources, err := h.sourceRepo.List(r.Context())
	if err != nil {
		h.logger.Error("failed to list sources", "error", err)
		http.Error(w, `{"error":"failed to list sources"}`, http.StatusInternalServerError)
		return
	}
	for i := range sources {
		redactSource(&sources[i])
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"sources": sources})
}

// Create adds a new proxy source
func (h *SourceHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req models.CreateProxySourceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if req.Provider != "" {
		p, err := providers.Get(req.Provider)
		if err == nil {
			err = p.Validate(req.ProviderConfig)
		}
		if err == nil {
			err = h.checkExclusive(r.Context(), req.Provider, req.ProviderConfig, 0)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		req.URL = ""
	}
	if req.Name == "" || (req.URL == "" && req.Provider == "") || req.Protocol == "" {
		http.Error(w, `{"error":"name, url and protocol are required"}`, http.StatusBadRequest)
		return
	}
	if req.IntervalMinutes <= 0 {
		req.IntervalMinutes = 60
	}
	// cleanup_days bounds
	if req.CleanupDays < 0 {
		req.CleanupDays = 0
	}
	if req.CleanupDays > 365 {
		req.CleanupDays = 365
	}
	if req.CleanupEnabled && req.CleanupDays == 0 {
		req.CleanupDays = 7 // sensible default
	}

	src, err := h.sourceRepo.Create(r.Context(), req)
	if err != nil {
		h.logger.Error("failed to create source", "error", err)
		http.Error(w, `{"error":"failed to create source"}`, http.StatusInternalServerError)
		return
	}
	redactSource(src)
	writeJSON(w, http.StatusCreated, src)
}

// Update modifies an existing source
func (h *SourceHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	var req models.UpdateProxySourceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	// cleanup_days bounds
	if req.CleanupDays < 0 {
		req.CleanupDays = 0
	}
	if req.CleanupDays > 365 {
		req.CleanupDays = 365
	}
	if len(req.ProviderConfig) > 0 {
		cur, err := h.sourceRepo.GetByID(r.Context(), id)
		if err != nil || cur == nil {
			http.Error(w, `{"error":"source not found"}`, http.StatusNotFound)
			return
		}
		if cur.Provider == "" {
			http.Error(w, `{"error":"provider_config is only valid for provider sources"}`, http.StatusBadRequest)
			return
		}
		cfg, err := providers.MergeSecrets(cur.Provider, cur.ProviderConfig, req.ProviderConfig)
		if err == nil {
			var p providers.Provider
			if p, err = providers.Get(cur.Provider); err == nil {
				err = p.Validate(cfg)
			}
		}
		if err == nil {
			err = h.checkExclusive(r.Context(), cur.Provider, cfg, id)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		req.ProviderConfig = cfg
		req.URL = ""
	}
	src, err := h.sourceRepo.Update(r.Context(), id, req)
	if err != nil || src == nil {
		http.Error(w, `{"error":"source not found or update failed"}`, http.StatusNotFound)
		return
	}
	redactSource(src)
	writeJSON(w, http.StatusOK, src)
}

// Delete removes a source
func (h *SourceHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	if err := h.sourceRepo.Delete(r.Context(), id); err != nil {
		http.Error(w, `{"error":"failed to delete source"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// FetchNow triggers an immediate fetch for a given source
func (h *SourceHandler) FetchNow(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	src, count, err := h.sourceSvc.FetchNow(r.Context(), id)
	if err != nil {
		h.logger.Error("fetch now failed", "source_id", id, "error", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	redactSource(src)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"source":   src,
		"imported": count,
	})
}

// SetBalanceService wires the balance refresh endpoint.
func (h *SourceHandler) SetBalanceService(b *services.BalanceService) { h.balanceSvc = b }

// RefreshBalance reads the source's provider balance now.
//
//	@Summary		Refresh a source's balance
//	@Description	Reads the provider balance (credit, traffic left, plan expiry) now. A provider error is stored on the source as balance_error; the last good balance is kept.
//	@Tags			sources
//	@Produce		json
//	@Param			id	path		int	true	"Source ID"
//	@Success		200	{object}	models.ProxySource
//	@Failure		400	"the provider doesn't report a balance"
//	@Failure		404
//	@Security		BearerAuth
//	@Router			/sources/{id}/balance/refresh [post]
func (h *SourceHandler) RefreshBalance(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	src, err := h.balanceSvc.RefreshNow(r.Context(), id)
	switch {
	case errors.Is(err, services.ErrSourceNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	case errors.Is(err, services.ErrNoBalance):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	case err != nil:
		h.logger.Error("balance refresh failed", "source_id", id, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "balance refresh failed"})
		return
	}
	redactSource(src)
	writeJSON(w, http.StatusOK, src)
}

// sourceFromPath reads {id} and checks the source exists; it writes the
// error response and returns false otherwise.
func (h *SourceHandler) sourceFromPath(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return 0, false
	}
	src, err := h.sourceRepo.GetByID(r.Context(), id)
	if err != nil {
		h.logger.Error("failed to load source", "source_id", id, "error", err)
		http.Error(w, `{"error":"failed to load source"}`, http.StatusInternalServerError)
		return 0, false
	}
	if src == nil {
		http.Error(w, `{"error":"source not found"}`, http.StatusNotFound)
		return 0, false
	}
	return id, true
}

// ListAlertRules returns the source's low-balance alert rules.
//
//	@Summary	List a source's low-balance alert rules
//	@Tags		sources
//	@Produce	json
//	@Param		id	path	int	true	"Source ID"
//	@Success	200	{array}	models.SourceAlertRule
//	@Failure	404
//	@Security	BearerAuth
//	@Router		/sources/{id}/alert-rules [get]
func (h *SourceHandler) ListAlertRules(w http.ResponseWriter, r *http.Request) {
	id, ok := h.sourceFromPath(w, r)
	if !ok {
		return
	}
	rules, err := h.sourceRepo.ListAlertRules(r.Context(), id)
	if err != nil {
		h.logger.Error("failed to list alert rules", "source_id", id, "error", err)
		http.Error(w, `{"error":"failed to list alert rules"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

// PutAlertRule creates or replaces the alert rule for one balance meter.
//
//	@Summary		Set a low-balance alert rule
//	@Description	Fires a webhook when the meter drops below "below" (same unit as the meter; days left for date meters). Telegram bot URLs get a sendMessage call.
//	@Tags			sources
//	@Accept			json
//	@Produce		json
//	@Param			id			path	int									true	"Source ID"
//	@Param			meter_key	path	string								true	"Meter key, e.g. credit"
//	@Param			body		body	models.UpsertSourceAlertRuleRequest	true	"Rule"
//	@Success		200	{object}	models.SourceAlertRule
//	@Failure		400
//	@Failure		404
//	@Security		BearerAuth
//	@Router			/sources/{id}/alert-rules/{meter_key} [put]
func (h *SourceHandler) PutAlertRule(w http.ResponseWriter, r *http.Request) {
	id, ok := h.sourceFromPath(w, r)
	if !ok {
		return
	}
	var req models.UpsertSourceAlertRuleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if req.WebhookMethod == "" {
		req.WebhookMethod = http.MethodPost
	}
	if req.CooldownMinutes < 1 {
		req.CooldownMinutes = 60
	}
	u, err := url.Parse(req.WebhookURL)
	switch {
	case req.Below < 0:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "below can't be negative"})
		return
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "webhook_url must be an http or https URL"})
		return
	case req.WebhookMethod != http.MethodPost && req.WebhookMethod != http.MethodGet:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "webhook_method must be POST or GET"})
		return
	}
	rule, err := h.sourceRepo.UpsertAlertRule(r.Context(), id, chi.URLParam(r, "meter_key"), req)
	if err != nil {
		h.logger.Error("failed to save alert rule", "source_id", id, "error", err)
		http.Error(w, `{"error":"failed to save alert rule"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

// DeleteAlertRule removes the alert rule for one balance meter.
//
//	@Summary	Delete a low-balance alert rule
//	@Tags		sources
//	@Param		id			path	int		true	"Source ID"
//	@Param		meter_key	path	string	true	"Meter key"
//	@Success	204
//	@Failure	404
//	@Security	BearerAuth
//	@Router		/sources/{id}/alert-rules/{meter_key} [delete]
func (h *SourceHandler) DeleteAlertRule(w http.ResponseWriter, r *http.Request) {
	id, ok := h.sourceFromPath(w, r)
	if !ok {
		return
	}
	deleted, err := h.sourceRepo.DeleteAlertRule(r.Context(), id, chi.URLParam(r, "meter_key"))
	if err != nil {
		h.logger.Error("failed to delete alert rule", "source_id", id, "error", err)
		http.Error(w, `{"error":"failed to delete alert rule"}`, http.StatusInternalServerError)
		return
	}
	if !deleted {
		http.Error(w, `{"error":"alert rule not found"}`, http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// EnrichGeo queues geo enrichment for all ungeotagged proxies. The geo
// worker processes the queue in the background under the ip-api rate limit.
//
//	@Summary		Enrich geo
//	@Description	Queue geo enrichment for all proxies without geo data. Returns the number of addresses placed in the queue; lookups run in the background.
//	@Tags			sources
//	@Produce		json
//	@Success		200	{object}	map[string]interface{}	"Number of addresses queued"
//	@Failure		500	{string}	string	"Enrichment failed"
//	@Router			/sources/enrich-geo [post]
func (h *SourceHandler) EnrichGeo(w http.ResponseWriter, r *http.Request) {
	count, err := h.sourceSvc.EnrichAll(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"queued": count})
}

// checkExclusive refuses a config that claims a gateway any other provider
// source already imports (see providers.Exclusive). selfID is skipped so a
// source can be saved again.
func (h *SourceHandler) checkExclusive(ctx context.Context, provider string, cfg json.RawMessage, selfID int) error {
	keys := providers.ExclusiveKeysFor(provider, cfg)
	if len(keys) == 0 {
		return nil
	}
	sources, err := h.sourceRepo.List(ctx)
	if err != nil {
		return err
	}
	for _, s := range sources {
		if s.ID == selfID || s.Provider == "" {
			continue
		}
		for _, k := range providers.ExclusiveKeysFor(s.Provider, s.ProviderConfig) {
			if slices.Contains(keys, k) {
				addr, proto, _ := strings.Cut(k, "|")
				return fmt.Errorf("gateway %s (%s) is already imported by source %q; edit that source instead", addr, proto, s.Name)
			}
		}
	}
	return nil
}

// redactSource masks provider credentials before a source leaves the API.
func redactSource(s *models.ProxySource) {
	if s != nil && s.Provider != "" {
		s.ProviderConfig = providers.Redact(s.Provider, s.ProviderConfig)
	}
}

// writeJSON is a helper to encode JSON responses
func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
