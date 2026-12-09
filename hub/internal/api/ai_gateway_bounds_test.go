package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/storage"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

// Every list is bounded (no unbounded query, no unbounded response) and the
// writes that grow them are capped: past a cap, creating answers 409. The
// key cap also bounds how many keys one admin session can mint.

func TestAIWorkloadCreateBeyondTheCapIs409(t *testing.T) {
	fake := &storagetest.Fake{}
	mux, c := aiGatewayMux(t, fake, aigateway.NewFake())
	for i := 0; i < maxAIWorkloadsPerProject; i++ {
		seedWorkload(fake, "payments", fmt.Sprintf("wl-%03d", i))
	}
	w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["padmin"], "payments", `{"name":"one-too-many","kind":"agent"}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), fmt.Sprint(maxAIWorkloadsPerProject)) {
		t.Fatalf("workload %d: %d %s, want 409 naming the cap", maxAIWorkloadsPerProject+1, w.Code, w.Body)
	}
	// Another project has its own allowance.
	if w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["sadmin"], "staging", `{"name":"fine","kind":"agent"}`); w.Code != 201 {
		t.Fatalf("staging: %d %s", w.Code, w.Body)
	}
}

func TestAIWorkloadListIsBounded(t *testing.T) {
	fake := &storagetest.Fake{}
	mux, c := aiGatewayMux(t, fake, aigateway.NewFake())
	for i := 0; i < maxAIWorkloadsPerProject+50; i++ { // more than the API would allow, written directly
		seedWorkload(fake, "payments", fmt.Sprintf("wl-%03d", i))
	}
	var resp struct {
		Workloads []json.RawMessage `json:"workloads"`
	}
	w := aiDo(mux, "GET", "/api/v1/ai/workloads", c["pviewer"], "payments", "")
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if w.Code != 200 || len(resp.Workloads) != maxAIWorkloadsPerProject {
		t.Fatalf("list: %d, %d workloads, want %d", w.Code, len(resp.Workloads), maxAIWorkloadsPerProject)
	}
}

func seedKeys(fake *storagetest.Fake, n int, state string, at time.Time) {
	if fake.AIGatewayKeys == nil {
		fake.AIGatewayKeys = map[string]storage.AIGatewayKey{}
	}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%s-%03d", state, i)
		ts := at.Add(time.Duration(i) * time.Second)
		fake.AIGatewayKeys[id] = storage.AIGatewayKey{ID: id, Project: "payments", WorkloadID: "wl1", Name: id,
			UpstreamName: "avuru:payments:wl1:" + id, UpstreamID: "vk-" + id, State: state, CreatedAt: ts, UpdatedAt: ts}
	}
}

func TestAIGatewayKeyCreateBeyondTheLiveCapIs409(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	seedKeys(fake, maxLiveAIGatewayKeys, storage.AIGatewayKeyActive, time.Now().Add(-time.Hour))
	seedKeys(fake, 5, storage.AIGatewayKeyRevoked, time.Now().Add(-time.Hour)) // revoked keys do not count

	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"one-too-many"}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), fmt.Sprint(maxLiveAIGatewayKeys)) {
		t.Fatalf("key %d: %d %s, want 409 naming the cap", maxLiveAIGatewayKeys+1, w.Code, w.Body)
	}
	if len(gw.Keys) != 0 {
		t.Fatalf("a refused create reached the gateway: %d keys", len(gw.Keys))
	}
	// Rotation replaces a key, so it is not refused at the cap.
	gw.Seed("vk-active-000", "avuru:payments:wl1:active-000", true)
	if w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys/active-000/rotate", c["padmin"], "payments", ""); w.Code != 201 {
		t.Fatalf("rotate at the cap: %d %s", w.Code, w.Body)
	}
	// Revoking one frees a slot.
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/wl1/keys/active-001", c["padmin"], "payments", ""); w.Code != 204 {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	if w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"fits-now"}`); w.Code != 201 {
		t.Fatalf("after a revoke: %d %s", w.Code, w.Body)
	}
}

// The key list is capped, and live keys come first: rotation history can
// never push a live key out of the bounded read the guards depend on.
func TestAIGatewayKeyListIsBoundedAndKeepsLiveKeys(t *testing.T) {
	fake := &storagetest.Fake{}
	mux, c := aiGatewayMux(t, fake, aigateway.NewFake())
	seedWorkload(fake, "payments", "wl1")
	seedKeys(fake, 1, storage.AIGatewayKeyActive, time.Now().Add(-48*time.Hour)) // the oldest row
	seedKeys(fake, maxAIGatewayKeysListed+50, storage.AIGatewayKeyRevoked, time.Now().Add(-time.Hour))

	var resp struct {
		Keys []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"keys"`
	}
	w := aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/keys", c["pviewer"], "payments", "")
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if w.Code != 200 || len(resp.Keys) != maxAIGatewayKeysListed || resp.Keys[0].ID != "active-000" {
		t.Fatalf("list: %d, %d keys, first %+v — want %d with the live key first", w.Code, len(resp.Keys), resp.Keys[:1], maxAIGatewayKeysListed)
	}
	// The delete guard sees the live key behind all that history.
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/wl1", c["padmin"], "payments", ""); w.Code != 409 {
		t.Fatalf("delete with a live key behind %d revoked ones: %d, want 409", maxAIGatewayKeysListed+50, w.Code)
	}
}
