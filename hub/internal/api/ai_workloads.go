package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
)

const (
	maxAIWorkloadNameLen = 200
	maxAIWorkloadTextLen = 200
)

var aiWorkloadKinds = map[string]bool{"application": true, "agent": true, "runner": true}

type aiWorkloadDTO struct {
	ID          string    `json:"id"`
	Project     string    `json:"project"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	Owner       string    `json:"owner,omitempty"`
	Environment string    `json:"environment,omitempty"`
	CreatedBy   string    `json:"createdBy,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type aiWorkloadsResponse struct {
	Workloads []aiWorkloadDTO `json:"workloads"`
}

type aiWorkloadRequest struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Owner       string `json:"owner"`
	Environment string `json:"environment"`
}

func toAIWorkloadDTO(w storage.AIWorkload) aiWorkloadDTO {
	return aiWorkloadDTO{ID: w.ID, Project: w.Project, Name: w.Name, Kind: w.Kind, Owner: w.Owner,
		Environment: w.Environment, CreatedBy: w.CreatedBy, CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt}
}

func (req *aiWorkloadRequest) validate() error {
	req.Name = strings.TrimSpace(req.Name)
	req.Owner = strings.TrimSpace(req.Owner)
	req.Environment = strings.TrimSpace(req.Environment)
	if req.Name == "" {
		return badRequest("name is required")
	}
	if len(req.Name) > maxAIWorkloadNameLen {
		return badRequest("name must be %d characters or fewer", maxAIWorkloadNameLen)
	}
	if !aiWorkloadKinds[req.Kind] {
		return badRequest("kind must be application, agent or runner")
	}
	if len(req.Owner) > maxAIWorkloadTextLen || len(req.Environment) > maxAIWorkloadTextLen {
		return badRequest("owner and environment must be %d characters or fewer", maxAIWorkloadTextLen)
	}
	return nil
}

// handleListAIWorkloads: Viewer; an aggregate project lists its members'.
func (a *API) handleListAIWorkloads(w http.ResponseWriter, r *http.Request) error {
	_, tenants, err := a.projectTenants(r, auth.RoleViewer)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	list, err := st.ListAIWorkloads(r.Context(), tenants, maxAIWorkloadsPerProject*len(tenants))
	if err != nil {
		return err
	}
	out := make([]aiWorkloadDTO, 0, len(list))
	for _, wl := range list {
		out = append(out, toAIWorkloadDTO(wl))
	}
	writeJSON(w, http.StatusOK, aiWorkloadsResponse{Workloads: out})
	return nil
}

// handleCreateAIWorkload: project Admin. An aggregate cannot own a workload —
// its keys would stamp telemetry no member could read. At most
// maxAIWorkloadsPerProject per project (409 past it).
func (a *API) handleCreateAIWorkload(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleAdmin)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	var req aiWorkloadRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		return decodeJSONError(err)
	}
	if err := req.validate(); err != nil {
		return err
	}
	agg, err := a.isAggregate(r.Context(), project)
	if err != nil {
		return err
	}
	if agg {
		return aggregateWriteConflict(project, "register the workload on the member project that runs it")
	}
	existing, err := st.ListAIWorkloads(r.Context(), []string{project}, maxAIWorkloadsPerProject)
	if err != nil {
		return err
	}
	if len(existing) >= maxAIWorkloadsPerProject {
		return &apiError{status: http.StatusConflict, message: fmt.Sprintf("this project already has %d workloads, the most one project can register; delete one first", maxAIWorkloadsPerProject)}
	}
	now := time.Now()
	wl := storage.AIWorkload{ID: newAIGatewayID(), Project: project, Name: req.Name, Kind: req.Kind, Owner: req.Owner,
		Environment: req.Environment, CreatedBy: identityUserID(r.Context()), CreatedAt: now, UpdatedAt: now}
	if err := st.SaveAIWorkload(r.Context(), wl); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, toAIWorkloadDTO(wl))
	return nil
}

// handleUpdateAIWorkload: project Admin; the id and project never change.
func (a *API) handleUpdateAIWorkload(w http.ResponseWriter, r *http.Request) error {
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
	var req aiWorkloadRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		return decodeJSONError(err)
	}
	if err := req.validate(); err != nil {
		return err
	}
	wl.Name, wl.Kind, wl.Owner, wl.Environment = req.Name, req.Kind, req.Owner, req.Environment
	wl.UpdatedAt = bump(wl.UpdatedAt)
	if err := st.SaveAIWorkload(r.Context(), wl); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, toAIWorkloadDTO(wl))
	return nil
}

// handleDeleteAIWorkload: project Admin. Refused while a key is live — revoke
// first, so a deletion can never orphan an enforceable credential.
func (a *API) handleDeleteAIWorkload(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleAdmin)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	if _, err := st.GetAIWorkload(r.Context(), project, id); err != nil {
		return err
	}
	keys, err := st.ListAIGatewayKeys(r.Context(), project, id, maxAIGatewayKeysListed)
	if err != nil {
		return err
	}
	if n := liveKeyCount(keys); n > 0 {
		return &apiError{status: http.StatusConflict, message: "this workload still has live keys; revoke them first"}
	}
	if err := st.DeleteAIWorkload(r.Context(), project, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
