package aiattribution

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/processor/processorhelper"
	"go.opentelemetry.io/collector/processor/processortest"
)

func newTestProc(t *testing.T, hubURL string) (*proc, map[string]int) {
	t.Helper()
	cfg := createDefaultConfig().(*Config)
	cfg.HubResolveURL = hubURL
	cfg.InternalToken = "tok"
	p, err := newProc(cfg, processortest.NewNopSettings(typeStr))
	if err != nil {
		t.Fatal(err)
	}
	drops := map[string]int{}
	p.dropped = func(_ context.Context, reason string, n int) { drops[reason] += n }
	return p, drops
}

// input: one resource claiming avuru.tenant=attacker, one scope, five spans:
// two for payments, one for staging, one without a key, one unknown.
func input() ptrace.Traces {
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	rs.Resource().Attributes().PutStr("service.name", "ai-gateway")
	rs.Resource().Attributes().PutStr("avuru.tenant", "attacker")
	ss := rs.ScopeSpans().AppendEmpty()
	ss.Scope().SetName("bifrost")
	for i, key := range []string{"k-pay", "k-stg", "k-pay", "", "k-unknown"} {
		sp := ss.Spans().AppendEmpty()
		sp.SetName("gen_ai.chat")
		sp.Attributes().PutInt("i", int64(i))
		if key != "" {
			sp.Attributes().PutStr("bifrost.virtual_key.id", key)
		}
	}
	return td
}

func TestProcessorSplitsStampsAndDrops(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	hub := fakeHub(t, &calls, &fail)
	defer hub.Close()
	p, drops := newTestProc(t, hub.URL)

	out, err := p.processTraces(context.Background(), input())
	if err != nil {
		t.Fatal(err)
	}
	if out.ResourceSpans().Len() != 2 {
		t.Fatalf("resource groups = %d, want 2 (one per project)", out.ResourceSpans().Len())
	}
	byTenant := map[string]ptrace.ResourceSpans{}
	for i := 0; i < out.ResourceSpans().Len(); i++ {
		rs := out.ResourceSpans().At(i)
		tenant, _ := rs.Resource().Attributes().Get("avuru.tenant")
		byTenant[tenant.Str()] = rs
		if managed, _ := rs.Resource().Attributes().Get("avuru.ai.managed"); managed.Str() != "true" {
			t.Errorf("%s: avuru.ai.managed = %q", tenant.Str(), managed.Str())
		}
		if svc, _ := rs.Resource().Attributes().Get("service.name"); svc.Str() != "ai-gateway" {
			t.Errorf("%s: original resource attributes must be kept", tenant.Str())
		}
	}
	if _, ok := byTenant["attacker"]; ok {
		t.Fatal("the caller-claimed tenant survived")
	}
	pay := byTenant["payments"]
	if pay.ScopeSpans().Len() != 1 || pay.ScopeSpans().At(0).Spans().Len() != 2 {
		t.Fatalf("payments spans = %d, want 2", pay.ScopeSpans().At(0).Spans().Len())
	}
	if scope := pay.ScopeSpans().At(0).Scope().Name(); scope != "bifrost" {
		t.Errorf("scope name = %q, want kept", scope)
	}
	for k := 0; k < 2; k++ {
		sp := pay.ScopeSpans().At(0).Spans().At(k)
		wl, _ := sp.Attributes().Get("avuru.ai.workload")
		key, _ := sp.Attributes().Get("avuru.ai.key")
		if wl.Str() != "wl-a" || key.Str() != "key-1" {
			t.Errorf("payments span %d: workload=%q key=%q", k, wl.Str(), key.Str())
		}
	}
	stg := byTenant["staging"]
	if stg.ScopeSpans().At(0).Spans().Len() != 1 {
		t.Errorf("staging spans = %d, want 1", stg.ScopeSpans().At(0).Spans().Len())
	}
	if drops[reasonMissing] != 1 || drops[reasonUnknown] != 1 {
		t.Errorf("drops = %v, want missing:1 unknown:1", drops)
	}
	if out.SpanCount() != 3 {
		t.Errorf("span count = %d, want 3", out.SpanCount())
	}
}

func TestProcessorSkipsWhenNothingSurvives(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	hub := fakeHub(t, &calls, &fail)
	defer hub.Close()
	p, drops := newTestProc(t, hub.URL)

	td := ptrace.NewTraces()
	sp := td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	sp.Attributes().PutStr("bifrost.virtual_key.id", "k-unknown")
	_, err := p.processTraces(context.Background(), td)
	if !errors.Is(err, processorhelper.ErrSkipProcessingData) {
		t.Fatalf("err = %v, want ErrSkipProcessingData", err)
	}
	if drops[reasonUnknown] != 1 {
		t.Errorf("drops = %v", drops)
	}
}

func TestProcessorDropsUnavailableDuringOutageWithNothingCached(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	hub := fakeHub(t, &calls, &fail)
	defer hub.Close()
	p, drops := newTestProc(t, hub.URL)
	fail.Store(true)
	_, err := p.processTraces(context.Background(), input())
	if !errors.Is(err, processorhelper.ErrSkipProcessingData) {
		t.Fatalf("err = %v", err)
	}
	if drops[reasonUnavailable] != 4 || drops[reasonMissing] != 1 {
		t.Errorf("drops = %v, want unavailable:4 missing:1", drops)
	}
}

func TestFactoryTypeAndDefaults(t *testing.T) {
	f := NewFactory()
	if f.Type().String() != "aiattribution" {
		t.Fatalf("type = %s", f.Type())
	}
	cfg := f.CreateDefaultConfig().(*Config)
	if cfg.KeyAttribute != "bifrost.virtual_key.id" {
		t.Errorf("default key_attribute = %q", cfg.KeyAttribute)
	}
}
