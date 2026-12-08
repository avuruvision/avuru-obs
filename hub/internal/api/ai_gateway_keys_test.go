package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/storage"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

func seedWorkload(fake *storagetest.Fake, project, id string) {
	_ = fake.SaveAIWorkload(context.Background(), storage.AIWorkload{ID: id, Project: project, Name: id, Kind: "agent", CreatedAt: time.Now(), UpdatedAt: time.Now()})
}

type keyResp struct {
	ID, Key, Prefix, Name, State, WorkloadID string
	ExpiresAt                                *time.Time
	Policy                                   struct {
		AllowedModels    []string `json:"allowedModels"`
		MonthlyBudgetUSD *float64 `json:"monthlyBudgetUsd"`
	}
}

func TestAIGatewayKeyCreateRevealsSecretOnce(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")

	if w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["pviewer"], "payments", `{"name":"prod"}`); w.Code != 403 {
		t.Fatalf("viewer: %d", w.Code)
	}
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments",
		`{"name":"prod","expiresInDays":30,"policy":{"allowedModels":["gpt-4o-mini"],"monthlyBudgetUsd":25}}`)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var created keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if !strings.HasPrefix(created.Key, "sk-bf-fake-") || created.State != "active" || created.Prefix == "" || created.ExpiresAt == nil {
		t.Fatalf("created = %+v", created)
	}
	if created.Policy.AllowedModels[0] != "gpt-4o-mini" || *created.Policy.MonthlyBudgetUSD != 25 {
		t.Errorf("policy echo = %+v", created.Policy)
	}
	// Upstream was created under the deterministic name.
	up := gw.Keys["vk-1"]
	if up == nil || up.Name != "avuru:payments:wl1:"+created.ID {
		t.Fatalf("upstream = %+v", gw.Keys)
	}
	// Stored row: active, upstream id, prefix, NO secret anywhere.
	row := fake.AIGatewayKeys[created.ID]
	if row.State != storage.AIGatewayKeyActive || row.UpstreamID != "vk-1" || row.Prefix != created.Key[:12] {
		t.Fatalf("row = %+v", row)
	}
	for _, r := range fake.AIGatewayKeys {
		if strings.Contains(r.Prefix, created.Key) || r.UpstreamName == created.Key {
			t.Fatal("secret persisted")
		}
	}
	// The list never carries it.
	w = aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/keys", c["pviewer"], "payments", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), created.Key) || !strings.Contains(w.Body.String(), `"prefix":"`+created.Prefix+`"`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
}

func TestAIGatewayKeyUpstreamFailureIs502AndLeavesPending(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	gw.Err = &aigateway.UpstreamError{Status: 500, Body: "disk full"}
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")

	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod"}`)
	if w.Code != 502 || !strings.Contains(w.Body.String(), "disk full") {
		t.Fatalf("upstream failure: %d %s", w.Code, w.Body)
	}
	var pending int
	for _, r := range fake.AIGatewayKeys {
		if r.State == storage.AIGatewayKeyPending {
			pending++
		}
	}
	if pending != 1 {
		t.Fatalf("pending rows = %d, want 1 (reconciled on the next create, never re-minted blind)", pending)
	}
	// Viewers never see pending rows.
	if w := aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/keys", c["pviewer"], "payments", ""); strings.Contains(w.Body.String(), "pending") {
		t.Fatalf("pending leaked to the list: %s", w.Body)
	}
}

func TestAIGatewayKeyReconcilePendingRows(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	now := time.Now().Add(-2 * time.Minute) // interrupted creates, well past the grace
	// p-lost: pending, upstream twin EXISTS (secret never delivered) → twin revoked, row revoked.
	// p-gone: pending, no twin → tombstoned (revoked), never minted.
	fake.AIGatewayKeys = map[string]storage.AIGatewayKey{
		"p-lost": {ID: "p-lost", Project: "payments", WorkloadID: "wl1", Name: "lost", UpstreamName: "avuru:payments:wl1:p-lost", State: storage.AIGatewayKeyPending, CreatedAt: now, UpdatedAt: now},
		"p-gone": {ID: "p-gone", Project: "payments", WorkloadID: "wl1", Name: "gone", UpstreamName: "avuru:payments:wl1:p-gone", State: storage.AIGatewayKeyPending, CreatedAt: now, UpdatedAt: now},
	}
	gw.Seed("vk-lost", "avuru:payments:wl1:p-lost", true)

	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"new"}`)
	if w.Code != 201 {
		t.Fatalf("create after reconcile: %d %s", w.Code, w.Body)
	}
	if r := fake.AIGatewayKeys["p-lost"]; r.State != storage.AIGatewayKeyRevoked || r.UpstreamID != "vk-lost" {
		t.Errorf("p-lost = %+v, want revoked, keeping vk-lost", r)
	}
	if gw.Keys["vk-lost"].Active {
		t.Error("twin of p-lost must be revoked upstream")
	}
	var fresh int
	for _, k := range gw.Keys {
		if k.Active {
			fresh++
		}
	}
	if fresh != 1 {
		t.Errorf("active upstream keys = %d, want 1 (the fresh mint)", fresh)
	}
	if r := fake.AIGatewayKeys["p-gone"]; r.State != storage.AIGatewayKeyRevoked {
		t.Errorf("p-gone = %+v, want revoked", r)
	}
	if len(gw.Keys) != 2 {
		t.Errorf("upstream keys = %d, want 2 (seeded + new): a pending row must never be minted twice", len(gw.Keys))
	}
	// A reconcile that cannot list upstream refuses to create.
	gw.Err = aigateway.ErrUnavailable
	fake.AIGatewayKeys["p-2"] = storage.AIGatewayKey{ID: "p-2", Project: "payments", WorkloadID: "wl1", UpstreamName: "avuru:payments:wl1:p-2", State: storage.AIGatewayKeyPending, CreatedAt: now, UpdatedAt: now}
	if w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"x"}`); w.Code != 502 {
		t.Errorf("create with an unreconcilable pending row: %d, want 502", w.Code)
	}
}

func TestAIGatewayKeyRevokeAndRotate(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	seedWorkload(fake, "staging", "wl-s")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod","policy":{"allowedModels":["gpt-4o"]}}`)
	var first keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &first)

	// Rotate: a new secret, the old policy, the old key revoked upstream and here.
	w = aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys/"+first.ID+"/rotate", c["padmin"], "payments", "")
	if w.Code != 201 {
		t.Fatalf("rotate: %d %s", w.Code, w.Body)
	}
	var second keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &second)
	if second.ID == first.ID || second.Key == first.Key || second.Policy.AllowedModels[0] != "gpt-4o" {
		t.Fatalf("rotated = %+v", second)
	}
	if gw.Keys["vk-1"].Active || !gw.Keys["vk-2"].Active {
		t.Errorf("upstream after rotate: %+v", gw.Keys)
	}
	if fake.AIGatewayKeys[first.ID].State != storage.AIGatewayKeyRevoked || fake.AIGatewayKeys[first.ID].UpstreamID != "vk-1" {
		t.Errorf("old row must stay, revoked, with its upstream id (attribution): %+v", fake.AIGatewayKeys[first.ID])
	}

	// Revoke the new one; an admin of ANOTHER project cannot see it (404, not 403).
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/wl1/keys/"+second.ID, c["sadmin"], "staging", ""); w.Code != 404 {
		t.Fatalf("cross-project revoke: %d, want 404", w.Code)
	}
	if !gw.Keys["vk-2"].Active || fake.AIGatewayKeys[second.ID].State != storage.AIGatewayKeyActive {
		t.Fatal("cross-project revoke touched the key")
	}
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/wl1/keys/"+second.ID, c["padmin"], "payments", ""); w.Code != 204 {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	if gw.Keys["vk-2"].Active {
		t.Error("upstream not revoked")
	}
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/wl1/keys/"+second.ID, c["padmin"], "payments", ""); w.Code != 409 {
		t.Fatalf("revoke twice: %d, want 409", w.Code)
	}
	// Both rows listed with their state; neither carries a secret.
	w = aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/keys", c["pviewer"], "payments", "")
	// NOTE (task-4 deviation): the brief checked strings.Contains(body, "sk-bf-fake"),
	// but the Fake adapter's secret format "sk-bf-fake-N-name" means the FIRST
	// 12 chars (the stored Prefix, by design, per TestAIGatewayKeyCreateRevealsSecretOnce)
	// always contain that literal substring -- the two checks are mutually
	// exclusive given fake.go's existing secret format (out of scope here). The
	// semantic this line protects -- "neither carries a secret" -- is checked
	// precisely instead: the FULL secret must never appear in the list.
	if strings.Count(w.Body.String(), `"state":"revoked"`) != 2 || strings.Contains(w.Body.String(), first.Key) || strings.Contains(w.Body.String(), second.Key) {
		t.Fatalf("list after revoke: %s", w.Body)
	}
}

func TestAIGatewayKeyReconcileTwinRevokeFailureIs502(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	now := time.Now().Add(-2 * time.Minute)
	fake.AIGatewayKeys = map[string]storage.AIGatewayKey{
		"p-lost": {ID: "p-lost", Project: "payments", WorkloadID: "wl1", Name: "lost", UpstreamName: "avuru:payments:wl1:p-lost", State: storage.AIGatewayKeyPending, CreatedAt: now, UpdatedAt: now},
	}
	gw.Seed("vk-lost", "avuru:payments:wl1:p-lost", true)
	gw.RevokeErr = map[string]error{"vk-lost": &aigateway.UpstreamError{Status: 500, Body: "revoke exploded"}}

	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"new"}`)
	if w.Code != 502 || !strings.Contains(w.Body.String(), "revoke exploded") {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if r := fake.AIGatewayKeys["p-lost"]; r.State != storage.AIGatewayKeyPending {
		t.Errorf("p-lost = %+v, want still pending", r)
	}
	if len(gw.Keys) != 1 || len(fake.AIGatewayKeys) != 1 {
		t.Errorf("a key was minted: upstream=%d rows=%d", len(gw.Keys), len(fake.AIGatewayKeys))
	}
}

func TestAIGatewayKeyRotateOldRevokeFailureStillDeliversNewSecret(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod"}`)
	var first keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &first)
	gw.RevokeErr = map[string]error{"vk-1": &aigateway.UpstreamError{Status: 500, Body: "cannot revoke"}}

	w = aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys/"+first.ID+"/rotate", c["padmin"], "payments", "")
	if w.Code != 201 {
		t.Fatalf("rotate: %d %s", w.Code, w.Body)
	}
	var out struct {
		keyResp
		OldKeyRevoked *bool  `json:"oldKeyRevoked"`
		Warning       string `json:"warning"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.Key == "" || out.State != "active" || out.OldKeyRevoked == nil || *out.OldKeyRevoked || !strings.Contains(out.Warning, "cannot revoke") {
		t.Fatalf("rotate body = %s", w.Body)
	}
	if fake.AIGatewayKeys[first.ID].State != storage.AIGatewayKeyActive {
		t.Errorf("old row = %+v, want still active so it can be revoked again", fake.AIGatewayKeys[first.ID])
	}
	// Full success reports oldKeyRevoked true and no warning.
	gw.RevokeErr = nil
	w = aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys/"+first.ID+"/rotate", c["padmin"], "payments", "")
	if w.Code != 201 || !strings.Contains(w.Body.String(), `"oldKeyRevoked":true`) || strings.Contains(w.Body.String(), "warning") {
		t.Fatalf("rotate ok: %d %s", w.Code, w.Body)
	}
}

// A pending row younger than the grace belongs to a create that may still be
// in flight: reconciling it would revoke the key that create just minted and
// is about to hand out. Only rows past the grace are an interrupted create's.
func TestAIGatewayKeyReconcileSparesAPendingRowInsideTheGrace(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	mux, c := aiGatewayMuxAt(t, fake, gw, func() time.Time { return at })
	seedWorkload(fake, "payments", "wl1")
	young, old := at.Add(-59*time.Second), at.Add(-61*time.Second)
	fake.AIGatewayKeys = map[string]storage.AIGatewayKey{
		"p-young": {ID: "p-young", Project: "payments", WorkloadID: "wl1", Name: "young", UpstreamName: "avuru:payments:wl1:p-young", State: storage.AIGatewayKeyPending, CreatedAt: young, UpdatedAt: young},
		"p-old":   {ID: "p-old", Project: "payments", WorkloadID: "wl1", Name: "old", UpstreamName: "avuru:payments:wl1:p-old", State: storage.AIGatewayKeyPending, CreatedAt: old, UpdatedAt: old},
	}
	gw.Seed("vk-young", "avuru:payments:wl1:p-young", true)
	gw.Seed("vk-old", "avuru:payments:wl1:p-old", true)

	if w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"new"}`); w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if r := fake.AIGatewayKeys["p-young"]; r.State != storage.AIGatewayKeyPending || !gw.Keys["vk-young"].Active {
		t.Errorf("59 s old: row %s, upstream active %v — want untouched (a concurrent create's)", r.State, gw.Keys["vk-young"].Active)
	}
	if r := fake.AIGatewayKeys["p-old"]; r.State != storage.AIGatewayKeyRevoked || gw.Keys["vk-old"].Active {
		t.Errorf("61 s old: row %s, upstream active %v — want reconciled (revoked both sides)", r.State, gw.Keys["vk-old"].Active)
	}
	// The new row is stamped with the hub's clock.
	for _, r := range fake.AIGatewayKeys {
		if r.Name == "new" && !r.CreatedAt.Equal(at) {
			t.Errorf("new row CreatedAt = %v, want the injected clock %v", r.CreatedAt, at)
		}
	}
}
