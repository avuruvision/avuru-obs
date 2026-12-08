package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
)

// The AI gateway management surface (design/2026-09-22-ai-gateway.md). Every
// route here is PROJECT-scoped: reads at Viewer through project()/
// projectTenants(), writes at project Admin through project(r, RoleAdmin) —
// a grant on that project, never the global admin.

type aiGatewayStatusResponse struct {
	Kind         string `json:"kind"`
	Reachable    bool   `json:"reachable"`
	Version      string `json:"version,omitempty"`
	Message      string `json:"message,omitempty"`
	InferenceURL string `json:"inferenceUrl"`
	// SingleReplica is always true in v1 and is stated rather than implied.
	SingleReplica bool `json:"singleReplica"`
	// ContentLogging is always false in v1 (both upstream controls off).
	ContentLogging bool `json:"contentLogging"`
}

// handleAIGatewayStatus reports the gateway as it is — an unreachable gateway
// is a 200 with reachable=false, because the screen must say so, not error.
func (a *API) handleAIGatewayStatus(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.project(r, auth.RoleViewer); err != nil {
		return err
	}
	st, _ := a.cfg.AIGateway.Status(r.Context())
	writeJSON(w, http.StatusOK, aiGatewayStatusResponse{
		Kind: a.cfg.AIGateway.Kind(), Reachable: st.Reachable, Version: st.Version, Message: st.Message,
		InferenceURL: a.cfg.AIGatewayInferenceURL, SingleReplica: true, ContentLogging: false,
	})
	return nil
}

// aiGatewayError maps adapter failures: reported, never hidden. A refused
// connection or a non-2xx from the gateway is a 502 carrying the gateway's own
// words; an unknown upstream key is a 404.
func aiGatewayError(err error) error {
	var ue *aigateway.UpstreamError
	switch {
	case errors.Is(err, aigateway.ErrNotFound):
		return notFound("the gateway does not know this key")
	case errors.Is(err, aigateway.ErrUnavailable):
		return &apiError{status: http.StatusBadGateway, message: "AI gateway unreachable: " + err.Error()}
	case errors.As(err, &ue):
		return &apiError{status: http.StatusBadGateway, message: fmt.Sprintf("AI gateway refused the operation (%d): %s", ue.Status, ue.Body)}
	}
	return err
}

// revokeUpstream revokes a key at the gateway. A key the gateway does not
// know cannot authenticate anything, so ErrNotFound is success — never a 404
// that leaves the hub's row active for good.
func (a *API) revokeUpstream(ctx context.Context, upstreamID string) error {
	if err := a.cfg.AIGateway.RevokeKey(ctx, upstreamID); err != nil && !errors.Is(err, aigateway.ErrNotFound) {
		return err
	}
	return nil
}

// newAIGatewayID is a 12-byte random hex id for workloads and keys.
func newAIGatewayID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// aiGatewayUpstreamName is the deterministic name the upstream key is created
// under — what the reconcile matches a pending row against.
func aiGatewayUpstreamName(project, workloadID, keyID string) string {
	return fmt.Sprintf("avuru:%s:%s:%s", project, workloadID, keyID)
}

// Bounds (no unbounded query, no unbounded response). Creating past a cap
// answers 409; the lists read at most this much. The caps are soft under
// concurrent creates (two may both pass the check), which the list limits
// absorb: a live-key overshoot still sits inside maxAIGatewayKeysListed.
const (
	maxAIWorkloadsPerProject = 500
	maxLiveAIGatewayKeys     = 20  // active + pending, per workload
	maxAIGatewayKeysListed   = 100 // live keys first, then the newest revoked
)

// aiGatewayPendingGrace is how long a pending key row is left alone. A
// younger one may be a create still in flight (pending row written, upstream
// key being minted); reconciling it would revoke a key that create is about
// to hand out. An interrupted create's row is older than this.
const aiGatewayPendingGrace = 60 * time.Second

// now is the hub's clock for the key lifecycle (Config.Clock in tests).
func (a *API) now() time.Time {
	if a.cfg.Clock != nil {
		return a.cfg.Clock()
	}
	return time.Now()
}

// bump returns a time strictly after prev: ReplacingMergeTree keeps the row
// with the greatest UpdatedAt, and two writes inside one millisecond would
// otherwise tie.
func bump(prev time.Time) time.Time {
	now := time.Now()
	if !now.After(prev) {
		return prev.Add(time.Millisecond)
	}
	return now
}

// liveKeyCount counts keys that would still resolve or still be minted.
func liveKeyCount(keys []storage.AIGatewayKey) int {
	n := 0
	for _, k := range keys {
		if k.State == storage.AIGatewayKeyActive || k.State == storage.AIGatewayKeyPending {
			n++
		}
	}
	return n
}
