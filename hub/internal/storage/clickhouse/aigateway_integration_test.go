//go:build integration

package clickhouse

import (
	"context"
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
