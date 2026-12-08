package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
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
// for enforcement — then reads it BACK and answers with that. The hub keeps
// no copy: what the screen shows is what the gateway holds. A gateway that
// holds something other than what was sent (Bifrost keeps a field the write
// left out) is reported as a 502 naming what it holds, never a 200 echo.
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
	// PUT replaces the whole policy: an absent field must not silently widen a
	// restricted key to "any model".
	if p.AllowedModels == nil {
		return badRequest("allowedModels is required; [] means any model")
	}
	if err := p.validate(); err != nil {
		return err
	}
	sent := policyToAdapter(p)
	if err := a.cfg.AIGateway.SetPolicy(r.Context(), k.UpstreamID, sent); err != nil {
		return aiGatewayError(err)
	}
	held, err := a.cfg.AIGateway.GetPolicy(r.Context(), k.UpstreamID)
	if err != nil {
		return &apiError{status: http.StatusBadGateway, message: "AI gateway accepted the policy but could not be read back: " + aiGatewayError(err).Error()}
	}
	if !samePolicy(sent, held) {
		return &apiError{status: http.StatusBadGateway, message: "AI gateway did not apply the policy as sent; it holds " + describePolicy(held)}
	}
	writeJSON(w, http.StatusOK, policyFromAdapter(held))
	return nil
}

// samePolicy compares what was sent with what the gateway holds: models as a
// set (a gateway may reorder or de-duplicate them), limits by value.
func samePolicy(a, b aigateway.Policy) bool {
	set := func(ms []string) map[string]bool {
		out := map[string]bool{}
		for _, m := range ms {
			out[m] = true
		}
		return out
	}
	am, bm := set(a.AllowedModels), set(b.AllowedModels)
	if len(am) != len(bm) {
		return false
	}
	for m := range am {
		if !bm[m] {
			return false
		}
	}
	eqF := func(x, y *float64) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	eqI := func(x, y *int) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	return eqF(a.MonthlyBudgetUSD, b.MonthlyBudgetUSD) && eqI(a.RequestsPerMinute, b.RequestsPerMinute) && eqI(a.TokensPerMinute, b.TokensPerMinute)
}

func describePolicy(p aigateway.Policy) string {
	models := "any model"
	if len(p.AllowedModels) > 0 {
		models = "models " + strings.Join(p.AllowedModels, ", ")
	}
	budget := "no budget"
	if p.MonthlyBudgetUSD != nil {
		budget = fmt.Sprintf("a budget of %g USD a month", *p.MonthlyBudgetUSD)
	}
	limit := func(v *int, unit string) string {
		if v == nil {
			return "no " + unit + " limit"
		}
		return fmt.Sprintf("%d %ss a minute", *v, unit)
	}
	return fmt.Sprintf("%s, %s, %s, %s", models, budget, limit(p.RequestsPerMinute, "request"), limit(p.TokensPerMinute, "token"))
}

type aiKeyUsageDTO struct {
	KeyID     string   `json:"keyId"`
	Name      string   `json:"name"`
	SpentUSD  float64  `json:"spentUsd"`
	BudgetUSD *float64 `json:"budgetUsd,omitempty"`
	// Expired: the key is past its expiry (see aiGatewayKeyDTO.Expired).
	Expired bool `json:"expired,omitempty"`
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
	keys, err := st.ListAIGatewayKeys(r.Context(), project, r.PathValue("id"), maxAIGatewayKeysListed)
	if err != nil {
		return err
	}
	out := make([]aiKeyUsageDTO, 0, len(keys))
	for _, k := range keys {
		if k.State != storage.AIGatewayKeyActive {
			continue
		}
		row := aiKeyUsageDTO{KeyID: k.ID, Name: k.Name, Expired: keyExpired(k, a.now())}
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
