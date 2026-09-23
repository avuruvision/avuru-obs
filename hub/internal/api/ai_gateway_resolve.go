package api

import (
	"encoding/json"
	"net/http"
)

// maxResolveIDs bounds one resolve call. The collector asks per batch; a batch
// with more distinct keys than this is not a batch, it is a bug.
const maxResolveIDs = 500

type resolveAIGatewayKeysRequest struct {
	IDs []string `json:"ids"`
}

type aiGatewayKeyOwnerDTO struct {
	Project  string `json:"project"`
	Workload string `json:"workload"`
	Key      string `json:"key"`
}

// resolveAIGatewayKeysResponse omits unknown ids rather than answering with
// empties: to the processor, absence IS the negative verdict.
type resolveAIGatewayKeysResponse struct {
	Keys map[string]aiGatewayKeyOwnerDTO `json:"keys"`
}

// handleResolveAIGatewayKeys answers the collector's attribution processor: who
// owns telemetry carrying these gateway key ids. Authenticated with the shared
// internal token (the CALLER is the collector), never a session. Revoked keys
// resolve — a span emitted while the key was live is still that workload's.
// The hub is never in the telemetry byte-path; this is a control-plane lookup.
func (a *API) handleResolveAIGatewayKeys(w http.ResponseWriter, r *http.Request) error {
	if !a.validInternalToken(r) {
		return unauthorized()
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	var req resolveAIGatewayKeysRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		return decodeJSONError(err)
	}
	if len(req.IDs) > maxResolveIDs {
		return badRequest("at most %d ids per call", maxResolveIDs)
	}
	resp := resolveAIGatewayKeysResponse{Keys: map[string]aiGatewayKeyOwnerDTO{}}
	if len(req.IDs) == 0 {
		writeJSON(w, http.StatusOK, resp)
		return nil
	}
	owners, err := st.ResolveAIGatewayKeys(r.Context(), req.IDs)
	if err != nil {
		return err
	}
	for id, o := range owners {
		resp.Keys[id] = aiGatewayKeyOwnerDTO{Project: o.Project, Workload: o.Workload, Key: o.Key}
	}
	writeJSON(w, http.StatusOK, resp)
	return nil
}
