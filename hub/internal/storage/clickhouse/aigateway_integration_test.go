//go:build integration

package clickhouse

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/storage"
)

func TestAIGatewayKeysResolveIncludingRevoked(t *testing.T) {
	s := startClickHouse(t)
	ctx := context.Background()
	now := time.Now()

	if err := s.SaveAIWorkload(ctx, storage.AIWorkload{ID: "wl-a", Project: "payments", Name: "checkout-agent", Kind: "agent", CreatedBy: "u1", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	pending := storage.AIGatewayKey{ID: "k1", Project: "payments", WorkloadID: "wl-a", Name: "prod", UpstreamName: "avuru:payments:wl-a:k1", State: storage.AIGatewayKeyPending, CreatedBy: "u1", CreatedAt: now, UpdatedAt: now}
	if err := s.SaveAIGatewayKey(ctx, pending); err != nil {
		t.Fatal(err)
	}
	// A pending row has no upstream id yet: nothing to resolve.
	got, err := s.ResolveAIGatewayKeys(ctx, []string{"vk-1"})
	if err != nil || len(got) != 0 {
		t.Fatalf("pending resolves to %v (err %v), want nothing", got, err)
	}

	active := pending
	active.State = storage.AIGatewayKeyActive
	active.UpstreamID = "vk-1"
	active.Prefix = "sk-bf-abcd"
	active.UpdatedAt = now.Add(time.Second)
	if err := s.SaveAIGatewayKey(ctx, active); err != nil {
		t.Fatal(err)
	}
	got, err = s.ResolveAIGatewayKeys(ctx, []string{"vk-1", "vk-nope"})
	if err != nil {
		t.Fatal(err)
	}
	if o := got["vk-1"]; o.Project != "payments" || o.Workload != "wl-a" || o.Key != "k1" {
		t.Fatalf("resolve = %+v", got)
	}
	if _, ok := got["vk-nope"]; ok {
		t.Fatal("unknown id must be absent, not empty")
	}

	revoked := active
	revoked.State = storage.AIGatewayKeyRevoked
	revoked.UpdatedAt = now.Add(2 * time.Second)
	if err := s.SaveAIGatewayKey(ctx, revoked); err != nil {
		t.Fatal(err)
	}
	got, err = s.ResolveAIGatewayKeys(ctx, []string{"vk-1"})
	if err != nil || got["vk-1"].Workload != "wl-a" {
		t.Fatalf("a revoked key must still resolve: %v (err %v)", got, err)
	}

	// Empty input → empty map, no query error.
	if got, err := s.ResolveAIGatewayKeys(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty input: %v %v", got, err)
	}
}

func TestAIWorkloadsAndKeysCRUD(t *testing.T) {
	s := startClickHouse(t)
	ctx := context.Background()
	now := time.Now()
	for _, w := range []storage.AIWorkload{
		{ID: "w1", Project: "payments", Name: "checkout", Kind: "application", CreatedAt: now, UpdatedAt: now},
		{ID: "w2", Project: "payments", Name: "agent", Kind: "agent", CreatedAt: now, UpdatedAt: now},
		{ID: "w3", Project: "staging", Name: "runner", Kind: "runner", CreatedAt: now, UpdatedAt: now},
	} {
		if err := s.SaveAIWorkload(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.ListAIWorkloads(ctx, []string{"payments"}, 100)
	if err != nil || len(list) != 2 || list[0].Name != "agent" || list[1].Name != "checkout" {
		t.Fatalf("payments workloads = %+v (err %v)", list, err)
	}
	list, _ = s.ListAIWorkloads(ctx, []string{"payments", "staging"}, 100)
	if len(list) != 3 {
		t.Fatalf("aggregate read = %d, want 3", len(list))
	}
	if _, err := s.GetAIWorkload(ctx, "staging", "w1"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("cross-project get must be ErrNotFound, got %v", err)
	}
	w, err := s.GetAIWorkload(ctx, "payments", "w1")
	if err != nil || w.Name != "checkout" {
		t.Fatal(err)
	}

	// Rename = newer row.
	w.Name = "checkout-v2"
	w.UpdatedAt = now.Add(time.Second)
	if err := s.SaveAIWorkload(ctx, w); err != nil {
		t.Fatal(err)
	}
	if w, _ := s.GetAIWorkload(ctx, "payments", "w1"); w.Name != "checkout-v2" {
		t.Fatalf("rename lost: %+v", w)
	}

	// Keys under w1, in three states.
	for _, k := range []storage.AIGatewayKey{
		{ID: "k1", Project: "payments", WorkloadID: "w1", Name: "old", UpstreamName: "avuru:payments:w1:k1", UpstreamID: "vk-1", State: storage.AIGatewayKeyRevoked, CreatedAt: now, UpdatedAt: now},
		{ID: "k2", Project: "payments", WorkloadID: "w1", Name: "live", UpstreamName: "avuru:payments:w1:k2", UpstreamID: "vk-2", State: storage.AIGatewayKeyActive, CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second)},
		{ID: "k3", Project: "payments", WorkloadID: "w1", Name: "half", UpstreamName: "avuru:payments:w1:k3", State: storage.AIGatewayKeyPending, CreatedAt: now.Add(2 * time.Second), UpdatedAt: now.Add(2 * time.Second)},
		{ID: "k4", Project: "payments", WorkloadID: "w2", Name: "other", UpstreamName: "avuru:payments:w2:k4", UpstreamID: "vk-4", State: storage.AIGatewayKeyActive, CreatedAt: now, UpdatedAt: now},
	} {
		if err := s.SaveAIGatewayKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := s.ListAIGatewayKeys(ctx, "payments", "w1", 100)
	if err != nil || len(keys) != 3 || keys[0].ID != "k3" || keys[2].ID != "k1" {
		t.Fatalf("keys = %+v (err %v), want k3,k2,k1 newest first", keys, err)
	}
	if k, err := s.GetAIGatewayKey(ctx, "payments", "k2"); err != nil || k.UpstreamID != "vk-2" {
		t.Fatalf("get k2: %+v %v", k, err)
	}
	if _, err := s.GetAIGatewayKey(ctx, "staging", "k2"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("cross-project key get must be ErrNotFound, got %v", err)
	}

	if err := s.DeleteAIWorkload(ctx, "payments", "w2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAIWorkload(ctx, "payments", "w2"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("deleted workload still readable: %v", err)
	}
	if err := s.DeleteAIWorkload(ctx, "payments", "w2"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("second delete: %v, want ErrNotFound", err)
	}
	if list, _ := s.ListAIWorkloads(ctx, []string{"payments"}, 100); len(list) != 1 {
		t.Fatalf("after delete: %d workloads, want 1", len(list))
	}
}

// Both lists carry a LIMIT, and the key list puts live keys first: a long
// rotation history (revoked rows accumulate) must never push a live key out
// of the bounded page the API's guards read.
func TestAIGatewayListsAreBoundedAndLiveKeysComeFirst(t *testing.T) {
	s := startClickHouse(t)
	ctx := context.Background()
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 7; i++ {
		id := fmt.Sprintf("w%d", i)
		if err := s.SaveAIWorkload(ctx, storage.AIWorkload{ID: id, Project: "payments", Name: id, Kind: "agent", CreatedAt: base, UpdatedAt: base}); err != nil {
			t.Fatal(err)
		}
	}
	if list, err := s.ListAIWorkloads(ctx, []string{"payments"}, 5); err != nil || len(list) != 5 || list[0].ID != "w0" {
		t.Fatalf("workloads limit 5 = %d (err %v)", len(list), err)
	}
	// The live key is the OLDEST row; ten revoked ones are newer.
	live := storage.AIGatewayKey{ID: "live", Project: "payments", WorkloadID: "w0", Name: "live", UpstreamName: "avuru:payments:w0:live", UpstreamID: "vk-live", State: storage.AIGatewayKeyActive, CreatedAt: base, UpdatedAt: base}
	if err := s.SaveAIGatewayKey(ctx, live); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		ts := base.Add(time.Duration(i+1) * time.Minute)
		k := storage.AIGatewayKey{ID: fmt.Sprintf("r%02d", i), Project: "payments", WorkloadID: "w0", Name: "old", UpstreamName: fmt.Sprintf("avuru:payments:w0:r%02d", i), UpstreamID: fmt.Sprintf("vk-r%02d", i), State: storage.AIGatewayKeyRevoked, CreatedAt: ts, UpdatedAt: ts}
		if err := s.SaveAIGatewayKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := s.ListAIGatewayKeys(ctx, "payments", "w0", 3)
	if err != nil || len(keys) != 3 {
		t.Fatalf("keys limit 3 = %d (err %v)", len(keys), err)
	}
	if keys[0].ID != "live" || keys[1].ID != "r09" || keys[2].ID != "r08" {
		t.Fatalf("order = %s,%s,%s — want the live key, then the newest revoked", keys[0].ID, keys[1].ID, keys[2].ID)
	}
	if _, err := s.ListAIGatewayKeys(ctx, "payments", "w0", 0); err == nil {
		t.Fatal("a zero limit must be refused, never read as 'everything'")
	}
}
