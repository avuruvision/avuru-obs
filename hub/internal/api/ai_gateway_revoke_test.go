package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/storage"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

// A key the gateway no longer knows cannot authenticate anything: revoking
// it is done, not a 404 that leaves the row "active" forever.
func TestAIGatewayKeyRevokeOfAKeyTheGatewayLostMarksItRevoked(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod"}`)
	var k keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &k)
	delete(gw.Keys, "vk-1") // the gateway lost it (store restored from an older backup, say)

	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/wl1/keys/"+k.ID, c["padmin"], "payments", ""); w.Code != 204 {
		t.Fatalf("revoke a lost key: %d %s, want 204", w.Code, w.Body)
	}
	if r := fake.AIGatewayKeys[k.ID]; r.State != storage.AIGatewayKeyRevoked || r.UpstreamID != "vk-1" {
		t.Errorf("row = %+v, want revoked, keeping its upstream id", r)
	}
}

func TestAIGatewayKeyRotateWhoseOldKeyTheGatewayLostReportsItRevoked(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod"}`)
	var first keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &first)
	// Gone between the policy read and the revoke.
	gw.RevokeErr = map[string]error{"vk-1": aigateway.ErrNotFound}

	w = aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys/"+first.ID+"/rotate", c["padmin"], "payments", "")
	if w.Code != 201 || !strings.Contains(w.Body.String(), `"oldKeyRevoked":true`) || strings.Contains(w.Body.String(), "warning") {
		t.Fatalf("rotate: %d %s, want 201, oldKeyRevoked true, no warning", w.Code, w.Body)
	}
	if r := fake.AIGatewayKeys[first.ID]; r.State != storage.AIGatewayKeyRevoked {
		t.Errorf("old row = %+v, want revoked", r)
	}
}

func TestAIGatewayKeyReconcileTwinThatVanishedIsDone(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	then := time.Now().Add(-2 * time.Minute)
	fake.AIGatewayKeys = map[string]storage.AIGatewayKey{
		"p-lost": {ID: "p-lost", Project: "payments", WorkloadID: "wl1", Name: "lost", UpstreamName: "avuru:payments:wl1:p-lost", State: storage.AIGatewayKeyPending, CreatedAt: then, UpdatedAt: then},
	}
	gw.Seed("vk-lost", "avuru:payments:wl1:p-lost", true)
	gw.RevokeErr = map[string]error{"vk-lost": aigateway.ErrNotFound}

	if w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"new"}`); w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if r := fake.AIGatewayKeys["p-lost"]; r.State != storage.AIGatewayKeyRevoked {
		t.Errorf("p-lost = %+v, want revoked", r)
	}
}
