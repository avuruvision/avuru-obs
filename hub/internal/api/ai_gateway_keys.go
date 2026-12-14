package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
)

const (
	maxAIGatewayKeyNameLen = 200
	maxAIGatewayKeyExpiry  = 3650
	aiGatewayPrefixLen     = 12
)

type aiPolicyDTO struct {
	AllowedModels     []string `json:"allowedModels"`
	MonthlyBudgetUSD  *float64 `json:"monthlyBudgetUsd,omitempty"`
	RequestsPerMinute *int     `json:"requestsPerMinute,omitempty"`
	TokensPerMinute   *int     `json:"tokensPerMinute,omitempty"`
}

func (p *aiPolicyDTO) validate() error {
	clean := p.AllowedModels[:0]
	for _, m := range p.AllowedModels {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if m == "*" {
			return badRequest(`"*" is not a model name; use [] for any model`)
		}
		if len(m) > 200 {
			return badRequest("model names must be 200 characters or fewer")
		}
		clean = append(clean, m)
	}
	p.AllowedModels = clean
	if p.MonthlyBudgetUSD != nil && *p.MonthlyBudgetUSD <= 0 {
		return badRequest("monthlyBudgetUsd must be positive")
	}
	if p.RequestsPerMinute != nil && *p.RequestsPerMinute <= 0 {
		return badRequest("requestsPerMinute must be positive")
	}
	if p.TokensPerMinute != nil && *p.TokensPerMinute <= 0 {
		return badRequest("tokensPerMinute must be positive")
	}
	return nil
}

func policyToAdapter(p aiPolicyDTO) aigateway.Policy {
	return aigateway.Policy{AllowedModels: p.AllowedModels, MonthlyBudgetUSD: p.MonthlyBudgetUSD,
		RequestsPerMinute: p.RequestsPerMinute, TokensPerMinute: p.TokensPerMinute}
}

func policyFromAdapter(p aigateway.Policy) aiPolicyDTO {
	models := p.AllowedModels
	if models == nil {
		models = []string{}
	}
	return aiPolicyDTO{AllowedModels: models, MonthlyBudgetUSD: p.MonthlyBudgetUSD,
		RequestsPerMinute: p.RequestsPerMinute, TokensPerMinute: p.TokensPerMinute}
}

// aiGatewayKeyDTO is metadata only — never the secret.
type aiGatewayKeyDTO struct {
	ID         string     `json:"id"`
	WorkloadID string     `json:"workloadId"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	State      string     `json:"state"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	// Expired: past ExpiresAt. The hub state stays "active" (the gateway
	// enforces expiry; the key can still be revoked or rotated), so the
	// screen is told in so many words instead of drawing it as live.
	Expired   bool      `json:"expired,omitempty"`
	CreatedBy string    `json:"createdBy,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func keyExpired(k storage.AIGatewayKey, now time.Time) bool {
	return k.ExpiresAt != nil && !k.ExpiresAt.After(now)
}

func toAIGatewayKeyDTO(k storage.AIGatewayKey, now time.Time) aiGatewayKeyDTO {
	return aiGatewayKeyDTO{ID: k.ID, WorkloadID: k.WorkloadID, Name: k.Name, Prefix: k.Prefix, State: k.State,
		ExpiresAt: k.ExpiresAt, Expired: keyExpired(k, now), CreatedBy: k.CreatedBy, CreatedAt: k.CreatedAt, UpdatedAt: k.UpdatedAt}
}

type aiGatewayKeysResponse struct {
	Keys []aiGatewayKeyDTO `json:"keys"`
}

type createAIGatewayKeyRequest struct {
	Name          string      `json:"name"`
	ExpiresInDays *int        `json:"expiresInDays,omitempty"`
	Policy        aiPolicyDTO `json:"policy"`
}

// createdAIGatewayKeyResponse is the ONE time the raw key is returned.
type createdAIGatewayKeyResponse struct {
	aiGatewayKeyDTO
	Key    string      `json:"key"`
	Policy aiPolicyDTO `json:"policy"`
	// Rotate only: whether the previous key was revoked. When false, Warning
	// carries the gateway's message and the old key stays active.
	OldKeyRevoked *bool  `json:"oldKeyRevoked,omitempty"`
	Warning       string `json:"warning,omitempty"`
}

func (a *API) handleListAIGatewayKeys(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleViewer)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	if _, err := st.GetAIWorkload(r.Context(), project, r.PathValue("id")); err != nil {
		return err
	}
	keys, err := st.ListAIGatewayKeys(r.Context(), project, r.PathValue("id"), maxAIGatewayKeysListed)
	if err != nil {
		return err
	}
	out := make([]aiGatewayKeyDTO, 0, len(keys))
	for _, k := range keys {
		if k.State == storage.AIGatewayKeyPending {
			continue // an interrupted create is the reconcile's business, not the viewer's
		}
		out = append(out, toAIGatewayKeyDTO(k, a.now()))
	}
	writeJSON(w, http.StatusOK, aiGatewayKeysResponse{Keys: out})
	return nil
}

func (a *API) handleCreateAIGatewayKey(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleAdmin)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	wl, err := st.GetAIWorkload(r.Context(), project, r.PathValue("id"))
	if err != nil {
		return err
	}
	var req createAIGatewayKeyRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		return decodeJSONError(err)
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return badRequest("name is required")
	}
	if len(req.Name) > maxAIGatewayKeyNameLen {
		return badRequest("name must be %d characters or fewer", maxAIGatewayKeyNameLen)
	}
	var expiresAt *time.Time
	if req.ExpiresInDays != nil {
		if *req.ExpiresInDays <= 0 || *req.ExpiresInDays > maxAIGatewayKeyExpiry {
			return badRequest("expiresInDays must be between 1 and %d", maxAIGatewayKeyExpiry)
		}
		t := a.now().Add(time.Duration(*req.ExpiresInDays) * 24 * time.Hour).UTC()
		expiresAt = &t
	}
	if err := req.Policy.validate(); err != nil {
		return err
	}
	k, secret, err := a.mintAIGatewayKey(r.Context(), st, project, wl, req.Name, expiresAt, policyToAdapter(req.Policy), identityUserID(r.Context()), true)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, createdAIGatewayKeyResponse{aiGatewayKeyDTO: toAIGatewayKeyDTO(k, a.now()), Key: secret, Policy: policyFromAdapter(policyToAdapter(req.Policy))})
	return nil
}

// loadActiveKey is the shared guard of revoke/rotate/policy: the key must be
// this project's, this workload's, and active.
func (a *API) loadActiveKey(r *http.Request, st storage.Store, project string) (storage.AIGatewayKey, error) {
	k, err := st.GetAIGatewayKey(r.Context(), project, r.PathValue("keyId"))
	if err != nil {
		return storage.AIGatewayKey{}, err
	}
	if k.WorkloadID != r.PathValue("id") {
		return storage.AIGatewayKey{}, notFound("no such key under this workload")
	}
	if k.State != storage.AIGatewayKeyActive {
		return storage.AIGatewayKey{}, &apiError{status: http.StatusConflict, message: "this key is " + k.State}
	}
	return k, nil
}

// handleRevokeAIGatewayKey revokes upstream FIRST (enforcement is the
// gateway's), then marks the row revoked — the row stays for attribution. A
// key the gateway no longer knows counts as revoked (revokeUpstream).
func (a *API) handleRevokeAIGatewayKey(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleAdmin)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	k, err := a.loadActiveKey(r, st, project)
	if err != nil {
		return err
	}
	if err := a.revokeUpstream(r.Context(), k.UpstreamID); err != nil {
		return aiGatewayError(err)
	}
	k.State = storage.AIGatewayKeyRevoked
	k.UpdatedAt = bump(k.UpdatedAt)
	if err := st.SaveAIGatewayKey(r.Context(), k); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
