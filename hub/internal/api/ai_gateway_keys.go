package api

import (
	"context"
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
	CreatedBy  string     `json:"createdBy,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

func toAIGatewayKeyDTO(k storage.AIGatewayKey) aiGatewayKeyDTO {
	return aiGatewayKeyDTO{ID: k.ID, WorkloadID: k.WorkloadID, Name: k.Name, Prefix: k.Prefix, State: k.State,
		ExpiresAt: k.ExpiresAt, CreatedBy: k.CreatedBy, CreatedAt: k.CreatedAt, UpdatedAt: k.UpdatedAt}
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
	keys, err := st.ListAIGatewayKeys(r.Context(), project, r.PathValue("id"))
	if err != nil {
		return err
	}
	out := make([]aiGatewayKeyDTO, 0, len(keys))
	for _, k := range keys {
		if k.State == storage.AIGatewayKeyPending {
			continue // an interrupted create is the reconcile's business, not the viewer's
		}
		out = append(out, toAIGatewayKeyDTO(k))
	}
	writeJSON(w, http.StatusOK, aiGatewayKeysResponse{Keys: out})
	return nil
}

// reconcilePendingAIGatewayKeys repairs rows a previous create left behind:
// one whose upstream twin exists had its secret never delivered, so the twin
// is revoked upstream and the row marked revoked (kept, with its UpstreamID,
// for attribution) — a twin is never adopted as active; one without a twin is
// tombstoned. Refuses (502) when the gateway cannot be listed, or when a twin
// cannot be revoked (the row then stays pending) — creating blind would risk
// a second key for the same row.
func (a *API) reconcilePendingAIGatewayKeys(ctx context.Context, st storage.Store, project, workloadID string) error {
	keys, err := st.ListAIGatewayKeys(ctx, project, workloadID)
	if err != nil {
		return err
	}
	var pending []storage.AIGatewayKey
	for _, k := range keys {
		if k.State == storage.AIGatewayKeyPending {
			pending = append(pending, k)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	upstream, err := a.cfg.AIGateway.ListKeys(ctx)
	if err != nil {
		return aiGatewayError(err)
	}
	byName := map[string]aigateway.UpstreamKey{}
	for _, u := range upstream {
		byName[u.Name] = u
	}
	for _, p := range pending {
		if u, ok := byName[p.UpstreamName]; ok {
			if err := a.cfg.AIGateway.RevokeKey(ctx, u.UpstreamID); err != nil {
				return aiGatewayError(err)
			}
			p.UpstreamID = u.UpstreamID
		}
		p.State = storage.AIGatewayKeyRevoked
		p.UpdatedAt = bump(p.UpdatedAt)
		if err := st.SaveAIGatewayKey(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// mintAIGatewayKey is the two-phase create: pending row → upstream key →
// active row. On an upstream failure the pending row STAYS for the reconcile.
func (a *API) mintAIGatewayKey(ctx context.Context, st storage.Store, project string, wl storage.AIWorkload,
	name string, expiresAt *time.Time, policy aigateway.Policy, createdBy string) (storage.AIGatewayKey, string, error) {
	if err := a.reconcilePendingAIGatewayKeys(ctx, st, project, wl.ID); err != nil {
		return storage.AIGatewayKey{}, "", err
	}
	now := time.Now()
	k := storage.AIGatewayKey{ID: newAIGatewayID(), Project: project, WorkloadID: wl.ID, Name: name,
		State: storage.AIGatewayKeyPending, ExpiresAt: expiresAt, CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now}
	k.UpstreamName = aiGatewayUpstreamName(project, wl.ID, k.ID)
	if err := st.SaveAIGatewayKey(ctx, k); err != nil {
		return storage.AIGatewayKey{}, "", err
	}
	created, err := a.cfg.AIGateway.CreateKey(ctx, aigateway.CreateKeyRequest{Name: k.UpstreamName, ExpiresAt: expiresAt, Policy: policy})
	if err != nil {
		return storage.AIGatewayKey{}, "", aiGatewayError(err)
	}
	k.State = storage.AIGatewayKeyActive
	k.UpstreamID = created.UpstreamID
	if len(created.Secret) >= aiGatewayPrefixLen {
		k.Prefix = created.Secret[:aiGatewayPrefixLen]
	} else {
		k.Prefix = created.Secret
	}
	k.UpdatedAt = bump(k.UpdatedAt)
	if err := st.SaveAIGatewayKey(ctx, k); err != nil {
		return storage.AIGatewayKey{}, "", err
	}
	return k, created.Secret, nil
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
		t := time.Now().Add(time.Duration(*req.ExpiresInDays) * 24 * time.Hour).UTC()
		expiresAt = &t
	}
	if err := req.Policy.validate(); err != nil {
		return err
	}
	k, secret, err := a.mintAIGatewayKey(r.Context(), st, project, wl, req.Name, expiresAt, policyToAdapter(req.Policy), identityUserID(r.Context()))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, createdAIGatewayKeyResponse{aiGatewayKeyDTO: toAIGatewayKeyDTO(k), Key: secret, Policy: policyFromAdapter(policyToAdapter(req.Policy))})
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
// gateway's), then marks the row revoked — the row stays for attribution.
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
	if err := a.cfg.AIGateway.RevokeKey(r.Context(), k.UpstreamID); err != nil {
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

// handleRotateAIGatewayKey mints a replacement with the old key's policy and
// expiry, THEN revokes the old one — so the caller holds a working key before
// the previous one stops. A revoke failure after a successful mint still
// answers 201 with the new secret (shown once), oldKeyRevoked=false and a
// warning; the old row stays active so it can be revoked again.
func (a *API) handleRotateAIGatewayKey(w http.ResponseWriter, r *http.Request) error {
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
	old, err := a.loadActiveKey(r, st, project)
	if err != nil {
		return err
	}
	policy, err := a.cfg.AIGateway.GetPolicy(r.Context(), old.UpstreamID)
	if err != nil {
		return aiGatewayError(err)
	}
	k, secret, err := a.mintAIGatewayKey(r.Context(), st, project, wl, old.Name, old.ExpiresAt, policy, identityUserID(r.Context()))
	if err != nil {
		return err
	}
	resp := createdAIGatewayKeyResponse{aiGatewayKeyDTO: toAIGatewayKeyDTO(k), Key: secret, Policy: policyFromAdapter(policy)}
	revoked := true
	if err := a.cfg.AIGateway.RevokeKey(r.Context(), old.UpstreamID); err != nil {
		revoked = false
		resp.Warning = aiGatewayError(err).Error()
	} else {
		old.State = storage.AIGatewayKeyRevoked
		old.UpdatedAt = bump(old.UpdatedAt)
		if err := st.SaveAIGatewayKey(r.Context(), old); err != nil {
			return err
		}
	}
	resp.OldKeyRevoked = &revoked
	writeJSON(w, http.StatusCreated, resp)
	return nil
}
