package api

import (
	"encoding/json"
	"errors"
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

// The new secret exists once. When the gateway revoked the old key but the
// hub could not record that, the rotation still answers 201 with the secret
// and says what is left to do — the same rule as a refused revoke.
func TestAIGatewayKeyRotateDeliversTheSecretWhenTheOldRowCannotBeSaved(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod"}`)
	var first keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &first)
	fake.SaveAIGatewayKeyErr = func(k storage.AIGatewayKey) error {
		if k.ID == first.ID && k.State == storage.AIGatewayKeyRevoked {
			return errors.New("clickhouse: too many parts")
		}
		return nil
	}

	w = aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys/"+first.ID+"/rotate", c["padmin"], "payments", "")
	var out struct {
		keyResp
		OldKeyRevoked *bool  `json:"oldKeyRevoked"`
		Warning       string `json:"warning"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 201 || out.Key == "" || out.OldKeyRevoked == nil || !*out.OldKeyRevoked || !strings.Contains(out.Warning, "could not record") {
		t.Fatalf("rotate: %d %s, want 201 with the new key, oldKeyRevoked true and a warning", w.Code, w.Body)
	}
	if strings.Contains(out.Warning, "too many parts") {
		t.Errorf("warning %q carries the storage error; it belongs in the log, not the screen", out.Warning)
	}
	if gw.Keys["vk-1"].Active {
		t.Error("the old key must be revoked at the gateway")
	}
	if fake.AIGatewayKeys[first.ID].State != storage.AIGatewayKeyActive {
		t.Errorf("old row = %+v: the failed save leaves it as it was", fake.AIGatewayKeys[first.ID])
	}
}
