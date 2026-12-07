package api

import (
	"encoding/json"
	"net/http"

	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
)

func (a *API) handleGetAIGatewayPolicy(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleViewer)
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
	p, err := a.cfg.AIGateway.GetPolicy(r.Context(), k.UpstreamID)
	if err != nil {
		return aiGatewayError(err)
	}
	writeJSON(w, http.StatusOK, policyFromAdapter(p))
	return nil
}

// handlePutAIGatewayPolicy writes the policy to the gateway — the authority
// for enforcement. The hub keeps no copy: what the screen shows is what the
// gateway holds.
func (a *API) handlePutAIGatewayPolicy(w http.ResponseWriter, r *http.Request) error {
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
	var p aiPolicyDTO
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&p); err != nil {
		return decodeJSONError(err)
	}
	if err := p.validate(); err != nil {
		return err
	}
	if err := a.cfg.AIGateway.SetPolicy(r.Context(), k.UpstreamID, policyToAdapter(p)); err != nil {
		return aiGatewayError(err)
	}
	writeJSON(w, http.StatusOK, policyFromAdapter(policyToAdapter(p)))
	return nil
}

type aiKeyUsageDTO struct {
	KeyID     string   `json:"keyId"`
	Name      string   `json:"name"`
	SpentUSD  float64  `json:"spentUsd"`
	BudgetUSD *float64 `json:"budgetUsd,omitempty"`
	// Error is set when the gateway could not answer for this key; the row is
	// still listed so an outage never looks like zero spend.
	Error string `json:"error,omitempty"`
}

type aiWorkloadUsageResponse struct {
	Keys []aiKeyUsageDTO `json:"keys"`
	// Source names whose number this is: the gateway's own accounting, not
	// the estimate the Usage tab computes from declared rates.
	Source string `json:"source"`
}

func (a *API) handleAIWorkloadUsage(w http.ResponseWriter, r *http.Request) error {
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
	out := make([]aiKeyUsageDTO, 0, len(keys))
	for _, k := range keys {
		if k.State != storage.AIGatewayKeyActive {
			continue
		}
		row := aiKeyUsageDTO{KeyID: k.ID, Name: k.Name}
		u, err := a.cfg.AIGateway.Usage(r.Context(), k.UpstreamID)
		if err != nil {
			row.Error = aiGatewayError(err).Error()
		} else {
			row.SpentUSD, row.BudgetUSD = u.SpentUSD, u.BudgetUSD
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, aiWorkloadUsageResponse{Keys: out, Source: "gateway"})
	return nil
}
