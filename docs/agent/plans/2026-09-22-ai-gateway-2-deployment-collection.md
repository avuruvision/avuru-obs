# AI Gateway — Plan 2: Deployment and Collection

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deploy the qualified Bifrost as an optional single-replica component of the chart, and build the trusted attribution path that lands its spans under the project and workload the gateway-validated key belongs to — never under what the caller claimed.

**Architecture:** A new in-repo collector processor, `aiattribution`, sits on a dedicated authenticated OTLP receiver (`otlp/aigateway`, gRPC 4337 / HTTP 4338, contrib bearer-token auth) **before batch**. It reads Bifrost's `virtual_key_id` span attribute, resolves it in batches through a new hub-internal endpoint (`POST /internal/v1/ai/gateway-keys/resolve`, guarded by the existing ingest internal token, with positive-and-negative caching and stale-grace), regroups spans into one `ResourceSpans` per (resource, project), stamps `avuru.tenant` (overwriting), `avuru.ai.managed` on the resource and `avuru.ai.workload`, `avuru.ai.key` on each span, and drops anything it cannot own, counting the drops. The `ai` module gains its first schema (`ai_workload`, `ai_gateway_key`) in migration `0025`. The chart renders Bifrost (Deployment/PVC/Service/Secret, config **in** the Secret) only under `aiGateway.enabled`, and refuses contradictory combinations.

**Tech Stack:** OTel Collector 0.154.0 line (`processorhelper`, `pdata`, contrib `bearertokenauthextension`), Go 1.25 for gateway modules / Go 1.26 for the hub, ClickHouse `ReplacingMergeTree` + `FINAL`, Helm 3 (`lookup`, `dig`), docker compose overlays.

**Spec:** `design/2026-09-22-ai-gateway.md` — sections "Where it lives", "Deployment", "Collection: a trusted attribution path". Prerequisite: plan 1's gate decision is **proceed**; the digest and recorded shapes come from `docs/runbooks/ai-gateway-qualification.md`.

## Global Constraints

- The gateway is a **feature flag of the `ai` module** (`aiGateway.enabled`, default `false`), not a module. Off = byte-identical render and no new objects.
- Bifrost pinned **by digest**; one replica, `Recreate`; PVC for `/app/data`; in-cluster Service on 8080; the chart's Ingress **never** routes to it.
- Provider credentials are Secret references; the hub stores gateway identifiers, never a provider secret. Bifrost's admin credentials live in a chart-generated Secret.
- Content persistence off at Bifrost's log store **and** OTel plugin, plus our own `transform/genai` stage on the AI pipeline.
- The attribution processor runs **before batch** (batch discards request context); it drops unmapped records with a visible counter, `avuru_ai_attribution_dropped_total{reason}`; the key → (project, workload) mapping is **immutable**.
- Caller-supplied tenant labels on the trusted path are ignored (overwritten).
- A hub blip never drops gateway telemetry (stale grace); a revoked key still attributes spans emitted while live (the resolve read includes revoked rows).
- `deploy/helm/avuruobs/values.yaml` and `templates/_helpers.tpl` are copied into the hub (`make sync-hub-chart`); a drift fails `go test`.
- Every commit signed; no `Co-Authored-By` trailers.

---

## File Structure

| Path | Responsibility |
|---|---|
| `gateway/aiattribution/go.mod`, `config.go`, `factory.go` | Processor module skeleton, config with defaults and validation |
| `gateway/aiattribution/resolver.go`, `resolver_test.go` | Batched hub resolution with TTL cache, negative cache, stale grace |
| `gateway/aiattribution/processor.go`, `processor_test.go` | Split per (resource, project), stamp, drop + count |
| `gateway/ocb-manifest.yaml`, `gateway/Dockerfile`, `Makefile`, `.github/workflows/ci.yml` | Build the processor and contrib `bearertokenauth` into the distro; gate the module |
| `hub/internal/storage/migrations/0025_ai_gateway.sql`, `migrations.go` | The `ai` module's first schema |
| `hub/internal/storage/store.go`, `storagetest/fake.go`, `clickhouse/aigateway.go`, `clickhouse/aigateway_integration_test.go` | Types, `SaveAIWorkload`, `SaveAIGatewayKey`, `ResolveAIGatewayKeys` |
| `hub/internal/api/ai_gateway_resolve.go`, `ai_gateway_resolve_test.go`, `router.go` | `POST /internal/v1/ai/gateway-keys/resolve` |
| `deploy/helm/avuruobs/values.yaml`, `values.schema.json`, `templates/_helpers.tpl`, `templates/component-toggles.yaml` | `aiGateway` values, helpers, guards |
| `deploy/helm/avuruobs/templates/ai-gateway-secret.yaml`, `ai-gateway-pvc.yaml`, `ai-gateway-deploy.yaml`, `ai-gateway-svc.yaml` | The Bifrost component |
| `deploy/helm/avuruobs/templates/gateway-config.yaml`, `gateway-deploy.yaml`, `gateway-svc.yaml` | Receiver, extension, processor, pipeline, env, ports |
| `deploy/helm/template-test.sh`, `deploy/helm/README.md` | Render assertions; operator docs |
| `deploy/compose/gateway/config.aigateway-qual.yaml`, `deploy/compose/aigateway/bifrost.config.attributed.json`, `deploy/compose/docker-compose.aigateway-e2e.yaml`, `Makefile` | Attribution e2e wiring |
| `e2e/aigateway_attribution_test.go` | End-to-end: known key lands under its project, unknown is dropped, forged tenant is overwritten, hub outage tolerated |
| `CHANGELOG.md` | Unreleased entry |

---

### Task 1: `aiattribution` — module, config, resolver

**Files:**
- Create: `gateway/aiattribution/go.mod`
- Create: `gateway/aiattribution/config.go`
- Create: `gateway/aiattribution/resolver.go`
- Test: `gateway/aiattribution/resolver_test.go`

**Interfaces:**
- Produces: `Config{HubResolveURL, InternalToken configopaque.String, KeyAttribute, CacheTTL, StaleGrace, Timeout}` with `Validate()`; `owner{Project, Workload, Key}`; `newResolver(cfg *Config) *resolver`; `(*resolver).resolve(ctx, ids []string) (owners map[string]owner, reasons map[string]string)`; reason constants `reasonMissing = "missing"`, `reasonUnknown = "unknown"`, `reasonUnavailable = "unavailable"`.
- Wire contract with the hub (Task 5): request `{"ids":["…"]}`, response `{"keys":{"<id>":{"project":"…","workload":"…","key":"…"}}}`; ids absent from `keys` are unknown.

- [ ] **Step 1: Write the failing resolver test**

`gateway/aiattribution/resolver_test.go`:

```go
package aiattribution

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// fakeHub answers the resolve call for k-pay and k-stg; fail flips it to 500.
func fakeHub(t *testing.T, calls *int32, fail *atomic.Bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		if fail.Load() {
			w.WriteHeader(500)
			return
		}
		var req resolveRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		resp := resolveResponse{Keys: map[string]owner{}}
		for _, id := range req.IDs {
			switch id {
			case "k-pay":
				resp.Keys[id] = owner{Project: "payments", Workload: "wl-a", Key: "key-1"}
			case "k-stg":
				resp.Keys[id] = owner{Project: "staging", Workload: "wl-b", Key: "key-2"}
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func newTestResolver(url string) (*resolver, *time.Time) {
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	r := newResolver(&Config{HubResolveURL: url, InternalToken: "tok", CacheTTL: 30 * time.Second, StaleGrace: 5 * time.Minute, Timeout: time.Second})
	r.now = func() time.Time { return now }
	return r, &now
}

func TestResolveBatchesAndCachesBothVerdicts(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	hub := fakeHub(t, &calls, &fail)
	defer hub.Close()
	r, now := newTestResolver(hub.URL)

	owners, reasons := r.resolve(context.Background(), []string{"k-pay", "k-stg", "k-unknown"})
	if owners["k-pay"].Project != "payments" || owners["k-stg"].Workload != "wl-b" {
		t.Fatalf("owners = %+v", owners)
	}
	if reasons["k-unknown"] != reasonUnknown {
		t.Fatalf("reasons = %+v", reasons)
	}
	if calls != 1 {
		t.Fatalf("hub calls = %d, want 1 batched call", calls)
	}

	// Within TTL: nothing is asked again — the negative verdict is cached too.
	*now = now.Add(10 * time.Second)
	owners, reasons = r.resolve(context.Background(), []string{"k-pay", "k-unknown"})
	if calls != 1 || owners["k-pay"].Key != "key-1" || reasons["k-unknown"] != reasonUnknown {
		t.Fatalf("cached: calls=%d owners=%+v reasons=%+v", calls, owners, reasons)
	}
}

func TestResolveServesStaleThroughHubOutageThenGivesUp(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	hub := fakeHub(t, &calls, &fail)
	defer hub.Close()
	r, now := newTestResolver(hub.URL)
	r.resolve(context.Background(), []string{"k-pay", "k-unknown"})

	fail.Store(true)
	*now = now.Add(60 * time.Second) // past TTL, within grace
	owners, reasons := r.resolve(context.Background(), []string{"k-pay", "k-unknown", "k-new"})
	if owners["k-pay"].Project != "payments" {
		t.Errorf("stale positive verdict must keep serving: %+v", owners)
	}
	if reasons["k-unknown"] != reasonUnknown {
		t.Errorf("stale negative verdict must keep serving: %+v", reasons)
	}
	if reasons["k-new"] != reasonUnavailable {
		t.Errorf("never-seen id during an outage → unavailable, got %+v", reasons)
	}

	*now = now.Add(10 * time.Minute) // past grace
	owners, reasons = r.resolve(context.Background(), []string{"k-pay"})
	if _, ok := owners["k-pay"]; ok || reasons["k-pay"] != reasonUnavailable {
		t.Errorf("past stale grace the verdict must expire: owners=%+v reasons=%+v", owners, reasons)
	}
}

func TestResolveEmptyInputMakesNoCall(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	hub := fakeHub(t, &calls, &fail)
	defer hub.Close()
	r, _ := newTestResolver(hub.URL)
	owners, reasons := r.resolve(context.Background(), nil)
	if calls != 0 || len(owners) != 0 || len(reasons) != 0 {
		t.Fatalf("calls=%d owners=%v reasons=%v", calls, owners, reasons)
	}
}

func TestConfigValidate(t *testing.T) {
	good := createDefaultConfig().(*Config)
	good.HubResolveURL = "http://hub/internal/v1/ai/gateway-keys/resolve"
	if err := good.Validate(); err != nil {
		t.Fatalf("default + url must validate: %v", err)
	}
	bad := *good
	bad.HubResolveURL = ""
	if bad.Validate() == nil {
		t.Error("empty hub_resolve_url must fail")
	}
	bad = *good
	bad.KeyAttribute = ""
	if bad.Validate() == nil {
		t.Error("empty key_attribute must fail")
	}
	bad = *good
	bad.StaleGrace = time.Second
	if bad.Validate() == nil {
		t.Error("stale_grace below cache_ttl must fail")
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd gateway/aiattribution && go test ./...`
Expected: no `go.mod` / undefined symbols.

- [ ] **Step 3: Module, config, resolver**

`gateway/aiattribution/go.mod`:

```
module github.com/avuru/avuru-obs/gateway/aiattribution

go 1.25.0

require (
	go.opentelemetry.io/collector/component v1.60.0
	go.opentelemetry.io/collector/config/configopaque v1.60.0
	go.opentelemetry.io/collector/consumer v1.60.0
	go.opentelemetry.io/collector/pdata v1.60.0
	go.opentelemetry.io/collector/processor v1.60.0
	go.opentelemetry.io/collector/processor/processorhelper v0.154.0
	go.opentelemetry.io/collector/processor/processortest v0.154.0
	go.opentelemetry.io/otel v1.46.0
	go.opentelemetry.io/otel/metric v1.46.0
	go.uber.org/zap v1.28.0
)
```

(`go mod tidy` in step 4 fills the indirect block; the versions above are the 0.154.0 line the sibling modules pin — see `gateway/tenantfromauth/go.mod`.)

`gateway/aiattribution/config.go`:

```go
package aiattribution

import (
	"errors"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configopaque"
)

// Config is the aiattribution processor configuration.
type Config struct {
	// HubResolveURL is the hub's internal resolve endpoint
	// (e.g. http://hub:8080/internal/v1/ai/gateway-keys/resolve).
	HubResolveURL string `mapstructure:"hub_resolve_url"`
	// InternalToken authenticates the gateway→hub call — the SAME token the
	// ingest-key authenticator uses (AVURUOBS_INGEST_INTERNAL_TOKEN).
	InternalToken configopaque.String `mapstructure:"internal_token"`
	// KeyAttribute is the span attribute carrying the gateway-validated key id
	// (Bifrost: virtual_key_id).
	KeyAttribute string `mapstructure:"key_attribute"`
	// CacheTTL bounds how long a positive OR negative verdict is trusted before
	// re-resolving (default 30s).
	CacheTTL time.Duration `mapstructure:"cache_ttl"`
	// StaleGrace lets a cached verdict keep serving through a hub outage past
	// CacheTTL, up to this age (default 5m) — a hub blip never drops telemetry.
	StaleGrace time.Duration `mapstructure:"stale_grace"`
	// Timeout bounds each hub call (default 5s).
	Timeout time.Duration `mapstructure:"timeout"`
}

func createDefaultConfig() component.Config {
	return &Config{
		KeyAttribute: "virtual_key_id",
		CacheTTL:     30 * time.Second,
		StaleGrace:   5 * time.Minute,
		Timeout:      5 * time.Second,
	}
}

// Validate refuses a processor that could never resolve anything.
func (c *Config) Validate() error {
	if c.HubResolveURL == "" {
		return errors.New("hub_resolve_url is required")
	}
	if c.KeyAttribute == "" {
		return errors.New("key_attribute must not be empty")
	}
	if c.CacheTTL <= 0 {
		return errors.New("cache_ttl must be positive")
	}
	if c.StaleGrace < c.CacheTTL {
		return errors.New("stale_grace must be at least cache_ttl")
	}
	return nil
}
```

`gateway/aiattribution/resolver.go`:

```go
package aiattribution

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// owner is what a gateway key id resolves to. The mapping is immutable on the
// hub side (a key's project and workload are set at creation), which is what
// makes caching it safe.
type owner struct {
	Project  string `json:"project"`
	Workload string `json:"workload"`
	Key      string `json:"key"`
}

type resolveRequest struct {
	IDs []string `json:"ids"`
}

type resolveResponse struct {
	Keys map[string]owner `json:"keys"`
}

// Drop reasons — the `reason` label on avuru_ai_attribution_dropped_total.
const (
	// reasonMissing: the span carried no key attribute at all.
	reasonMissing = "missing"
	// reasonUnknown: the hub does not know this key id.
	reasonUnknown = "unknown"
	// reasonUnavailable: the hub could not be asked and nothing was cached
	// within the stale grace window.
	reasonUnavailable = "unavailable"
)

// verdict is one hub answer plus when it was fetched. known=false is a cached
// NEGATIVE — an unknown id is a normal answer, and caching it keeps a flood of
// bad ids from becoming a hub DDoS.
type verdict struct {
	owner   owner
	known   bool
	fetched time.Time
}

type resolver struct {
	client *http.Client
	url    string
	token  string
	ttl    time.Duration
	grace  time.Duration
	now    func() time.Time

	mu    sync.Mutex
	cache map[string]verdict
}

func newResolver(cfg *Config) *resolver {
	return &resolver{
		client: &http.Client{Timeout: cfg.Timeout},
		url:    cfg.HubResolveURL,
		token:  string(cfg.InternalToken),
		ttl:    cfg.CacheTTL,
		grace:  cfg.StaleGrace,
		now:    time.Now,
		cache:  map[string]verdict{},
	}
}

// resolve answers for every id: owners carries the mapped ones, reasons the
// rest (why each was not mapped). Every id lands in exactly one of the two.
func (r *resolver) resolve(ctx context.Context, ids []string) (owners map[string]owner, reasons map[string]string) {
	owners = map[string]owner{}
	reasons = map[string]string{}
	if len(ids) == 0 {
		return owners, reasons
	}
	now := r.now()

	var fetch []string
	r.mu.Lock()
	for _, id := range ids {
		v, ok := r.cache[id]
		if ok && now.Sub(v.fetched) < r.ttl {
			if v.known {
				owners[id] = v.owner
			} else {
				reasons[id] = reasonUnknown
			}
			continue
		}
		fetch = append(fetch, id)
	}
	r.mu.Unlock()
	if len(fetch) == 0 {
		return owners, reasons
	}

	fresh, err := r.callHub(ctx, fetch)

	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range fetch {
		if err != nil {
			// Stale beats dropping through a hub blip — for both verdicts.
			if v, ok := r.cache[id]; ok && now.Sub(v.fetched) < r.grace {
				if v.known {
					owners[id] = v.owner
				} else {
					reasons[id] = reasonUnknown
				}
				continue
			}
			reasons[id] = reasonUnavailable
			continue
		}
		o, known := fresh[id]
		r.cache[id] = verdict{owner: o, known: known, fetched: now}
		if known {
			owners[id] = o
		} else {
			reasons[id] = reasonUnknown
		}
	}
	return owners, reasons
}

func (r *resolver) callHub(ctx context.Context, ids []string) (map[string]owner, error) {
	body, err := json.Marshal(resolveRequest{IDs: ids})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hub resolve: %s", resp.Status)
	}
	var out resolveResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("hub resolve: decode: %w", err)
	}
	if out.Keys == nil {
		out.Keys = map[string]owner{}
	}
	return out.Keys, nil
}
```

- [ ] **Step 4: Tidy and run**

Run: `cd gateway/aiattribution && go mod tidy && go vet ./... && go test ./...`
Expected: `TestConfigValidate` still fails on `createDefaultConfig` — it is defined; all four tests PASS. (If `go mod tidy` needs network access to resolve the 0.154.0 line, it is the same set the sibling modules already have in the module cache.)

- [ ] **Step 5: Commit**

```bash
git add gateway/aiattribution/go.mod gateway/aiattribution/go.sum gateway/aiattribution/config.go gateway/aiattribution/resolver.go gateway/aiattribution/resolver_test.go
git commit -S -m "feat(gateway): aiattribution resolver — batched key resolution with TTL, negative cache and stale grace"
```

---

### Task 2: `aiattribution` — the processor (split, stamp, drop, count) and factory

**Files:**
- Create: `gateway/aiattribution/processor.go`
- Create: `gateway/aiattribution/factory.go`
- Test: `gateway/aiattribution/processor_test.go`

**Interfaces:**
- Consumes: `resolver`, `owner`, reason constants (Task 1).
- Produces: `NewFactory() processor.Factory` (type `aiattribution`, traces only); output attributes — resource: `avuru.tenant` (overwritten), `avuru.ai.managed = "true"`; span: `avuru.ai.workload`, `avuru.ai.key`; metric `avuru_ai_attribution_dropped_total{reason}`; returns `processorhelper.ErrSkipProcessingData` when nothing survives.

- [ ] **Step 1: Write the failing processor test**

`gateway/aiattribution/processor_test.go`:

```go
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
			sp.Attributes().PutStr("virtual_key_id", key)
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
	sp.Attributes().PutStr("virtual_key_id", "k-unknown")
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
	if cfg.KeyAttribute != "virtual_key_id" {
		t.Errorf("default key_attribute = %q", cfg.KeyAttribute)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd gateway/aiattribution && go test ./...`
Expected: `newProc`, `typeStr`, `NewFactory`, `proc` undefined.

- [ ] **Step 3: Processor and factory**

`gateway/aiattribution/processor.go`:

```go
// Package aiattribution is a custom OpenTelemetry Collector processor for the
// AI gateway's trusted attribution path (design/2026-09-22-ai-gateway.md).
// It reads the gateway-validated key id from each span, resolves it to the
// project and workload that own the key through the hub's internal resolve
// endpoint, regroups spans into one ResourceSpans per (original resource,
// project), stamps the owner, and DROPS what it cannot own — counting the
// drops, never guessing an owner.
//
// IMPORTANT pipeline placement: before batch (batch discards request context,
// and the hub call must complete within the receiver's request), and after
// transform/genai (so content is gone before anything else touches the data).
package aiattribution

import (
	"context"
	"fmt"
	"sort"

	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processorhelper"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"
)

// Attributes this processor writes. tenantAttribute is the platform's
// partition key and is OVERWRITTEN: on this path the credential decides.
const (
	tenantAttribute   = "avuru.tenant"
	managedAttribute  = "avuru.ai.managed"
	workloadAttribute = "avuru.ai.workload"
	keyIDAttribute    = "avuru.ai.key"
)

type proc struct {
	res     *resolver
	keyAttr string
	logger  *zap.Logger
	// dropped records n dropped spans for a reason; the factory binds it to
	// the counter, tests to a map.
	dropped func(ctx context.Context, reason string, n int)
}

func newProc(cfg *Config, set processor.Settings) (*proc, error) {
	p := &proc{
		res:     newResolver(cfg),
		keyAttr: cfg.KeyAttribute,
		logger:  set.Logger,
		dropped: func(context.Context, string, int) {},
	}
	if mp := set.MeterProvider; mp != nil {
		c, err := mp.Meter("github.com/avuru/avuru-obs/gateway/aiattribution").Int64Counter(
			"avuru_ai_attribution_dropped_total",
			metric.WithDescription("AI gateway spans dropped because no project could own them (reason: missing|unknown|unavailable)"),
		)
		if err != nil {
			return nil, fmt.Errorf("create dropped counter: %w", err)
		}
		p.dropped = func(ctx context.Context, reason string, n int) {
			c.Add(ctx, int64(n), metric.WithAttributes(attribute.String("reason", reason)))
		}
	}
	return p, nil
}

func (p *proc) processTraces(ctx context.Context, td ptrace.Traces) (ptrace.Traces, error) {
	// One resolve call per batch: collect every distinct key id first.
	ids := map[string]struct{}{}
	rss := td.ResourceSpans()
	for i := 0; i < rss.Len(); i++ {
		sss := rss.At(i).ScopeSpans()
		for j := 0; j < sss.Len(); j++ {
			spans := sss.At(j).Spans()
			for k := 0; k < spans.Len(); k++ {
				if v, ok := spans.At(k).Attributes().Get(p.keyAttr); ok && v.Str() != "" {
					ids[v.Str()] = struct{}{}
				}
			}
		}
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	sort.Strings(list)
	owners, reasons := p.res.resolve(ctx, list)

	out := ptrace.NewTraces()
	drops := map[string]int{}
	for i := 0; i < rss.Len(); i++ {
		rs := rss.At(i)
		// One output ResourceSpans per (this resource, project).
		byProject := map[string]ptrace.ResourceSpans{}
		sss := rs.ScopeSpans()
		for j := 0; j < sss.Len(); j++ {
			ss := sss.At(j)
			// One output ScopeSpans per (project, this scope).
			scopeFor := map[string]ptrace.ScopeSpans{}
			spans := ss.Spans()
			for k := 0; k < spans.Len(); k++ {
				span := spans.At(k)
				v, ok := span.Attributes().Get(p.keyAttr)
				if !ok || v.Str() == "" {
					drops[reasonMissing]++
					continue
				}
				o, ok := owners[v.Str()]
				if !ok {
					drops[reasons[v.Str()]]++
					continue
				}
				target, ok := byProject[o.Project]
				if !ok {
					target = out.ResourceSpans().AppendEmpty()
					rs.Resource().CopyTo(target.Resource())
					target.SetSchemaUrl(rs.SchemaUrl())
					attrs := target.Resource().Attributes()
					attrs.PutStr(tenantAttribute, o.Project) // the credential wins over any claim
					attrs.PutStr(managedAttribute, "true")
					byProject[o.Project] = target
				}
				scope, ok := scopeFor[o.Project]
				if !ok {
					scope = target.ScopeSpans().AppendEmpty()
					ss.Scope().CopyTo(scope.Scope())
					scope.SetSchemaUrl(ss.SchemaUrl())
					scopeFor[o.Project] = scope
				}
				dst := scope.Spans().AppendEmpty()
				span.CopyTo(dst)
				dst.Attributes().PutStr(workloadAttribute, o.Workload)
				dst.Attributes().PutStr(keyIDAttribute, o.Key)
			}
		}
	}
	for reason, n := range drops {
		p.dropped(ctx, reason, n)
		p.logger.Warn("dropped ai gateway spans no project could own",
			zap.String("reason", reason), zap.Int("spans", n))
	}
	if out.SpanCount() == 0 {
		return out, processorhelper.ErrSkipProcessingData
	}
	return out, nil
}
```

`gateway/aiattribution/factory.go`:

```go
package aiattribution

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processorhelper"
)

var typeStr = component.MustNewType("aiattribution")

// NewFactory builds the aiattribution factory (referenced by the OCB manifest).
// Traces only: the gateway exports spans, and its metrics are switched off.
func NewFactory() processor.Factory {
	return processor.NewFactory(
		typeStr,
		createDefaultConfig,
		processor.WithTraces(createTraces, component.StabilityLevelAlpha),
	)
}

func createTraces(ctx context.Context, set processor.Settings, cfg component.Config, next consumer.Traces) (processor.Traces, error) {
	p, err := newProc(cfg.(*Config), set)
	if err != nil {
		return nil, err
	}
	return processorhelper.NewTraces(ctx, set, cfg, next, p.processTraces,
		processorhelper.WithCapabilities(consumer.Capabilities{MutatesData: true}))
}
```

- [ ] **Step 4: Run**

Run: `cd gateway/aiattribution && go mod tidy && go vet ./... && go test ./...`
Expected: PASS (7 tests).

- [ ] **Step 5: Commit**

```bash
git add gateway/aiattribution
git commit -S -m "feat(gateway): aiattribution processor — split per project, stamp the owner, drop and count the rest"
```

---

### Task 3: Build it into the distro; gate the module

**Files:**
- Modify: `gateway/ocb-manifest.yaml`
- Modify: `gateway/Dockerfile`
- Modify: `Makefile` (`GATEWAY_MODULES`)
- Modify: `.github/workflows/ci.yml` (`gateway-modules` matrix)

- [ ] **Step 1: Manifest**

In `gateway/ocb-manifest.yaml`, under `processors:` after the `tenantfromauth` entry:

```yaml
  # aiattribution: the AI gateway's trusted attribution path
  # (design/2026-09-22-ai-gateway.md). Resolves the gateway-validated key id on
  # each span to its owning project/workload through the hub, splits mixed
  # batches per project and drops what it cannot own. MUST run before batch.
  # In-repo module via the replaces entry below.
  - gomod: github.com/avuru/avuru-obs/gateway/aiattribution v0.1.0
```

Under `extensions:` after `avuruingestauth`:

```yaml
  # bearertokenauth: server authenticator for the dedicated AI-gateway receiver
  # (otlp/aigateway). The bundled gateway and the collector share one
  # chart-generated token; ordinary OTLP clients never reach that receiver.
  - gomod: github.com/open-telemetry/opentelemetry-collector-contrib/extension/bearertokenauthextension v0.154.0
```

Under `replaces:` after the `tenantfromauth` line:

```yaml
  - github.com/avuru/avuru-obs/gateway/aiattribution => ../aiattribution
```

- [ ] **Step 2: Dockerfile**

In `gateway/Dockerfile`, after `COPY gateway/tenantfromauth ./tenantfromauth`:

```dockerfile
COPY gateway/aiattribution ./aiattribution
```

and extend the `EXPOSE` line to `EXPOSE 4317 4318 4319 4337 4338 13133` with its comment updated to `# OTLP gRPC / OTLP HTTP / Sentry ingest / AI-gateway OTLP gRPC+HTTP / healthcheck`.

- [ ] **Step 3: Makefile and CI**

`Makefile`: `GATEWAY_MODULES := sentryreceiver avuruingestauth tenantfromauth aiattribution`.

`.github/workflows/ci.yml`, `gateway-modules` job: `module: [sentryreceiver, avuruingestauth, tenantfromauth, aiattribution]`.

- [ ] **Step 4: Build the image and confirm the components are in**

Run:
```bash
docker build -f gateway/Dockerfile -t avuru-obs-gateway:local . && \
docker run --rm avuru-obs-gateway:local components 2>/dev/null | grep -E 'aiattribution|bearertokenauth'
```
Expected: both names appear under processors / extensions. (The OCB build is the slowest thing in the repo; expect several minutes.)

- [ ] **Step 5: Commit**

```bash
git add gateway/ocb-manifest.yaml gateway/Dockerfile Makefile .github/workflows/ci.yml
git commit -S -m "build(gateway): compile aiattribution and bearertokenauth into the distro"
```

---

### Task 4: The `ai` module's first schema — migration, store types, ClickHouse, fake

**Files:**
- Create: `hub/internal/storage/migrations/0025_ai_gateway.sql`
- Modify: `hub/internal/storage/migrations/migrations.go` (`Ordered`, `ByModule`)
- Modify: `hub/internal/storage/store.go` (types + 3 interface methods)
- Create: `hub/internal/storage/clickhouse/aigateway.go`
- Test: `hub/internal/storage/clickhouse/aigateway_integration_test.go` (build tag `integration`)
- Modify: `hub/internal/storage/storagetest/fake.go`

**Interfaces:**
- Produces:
  ```go
  type AIWorkload struct { ID, Project, Name, Kind, Owner, Environment, CreatedBy string; CreatedAt, UpdatedAt time.Time }
  const ( AIGatewayKeyPending = "pending"; AIGatewayKeyActive = "active"; AIGatewayKeyRevoked = "revoked" )
  type AIGatewayKey struct { ID, Project, WorkloadID, Name, UpstreamName, UpstreamID, Prefix, State, CreatedBy string; ExpiresAt *time.Time; CreatedAt, UpdatedAt time.Time }
  type AIGatewayKeyOwner struct { Project, Workload, Key string }
  SaveAIWorkload(ctx, w AIWorkload) error
  SaveAIGatewayKey(ctx, k AIGatewayKey) error
  ResolveAIGatewayKeys(ctx, upstreamIDs []string) (map[string]AIGatewayKeyOwner, error)
  ```
  Save* are upserts keyed by (Project, ID) — the ReplacingMergeTree row with the newest `UpdatedAt` wins, so callers set `UpdatedAt = time.Now()`. Resolve returns owners for every id with a non-empty `UpstreamId`, **including revoked** keys.
- Plan 3 adds the remaining CRUD (`ListAIWorkloads`, `GetAIWorkload`, `DeleteAIWorkload`, `ListAIGatewayKeys`, `GetAIGatewayKey`) on the same tables.

- [ ] **Step 1: Migration**

`hub/internal/storage/migrations/0025_ai_gateway.sql`:

```sql
-- 0025_ai_gateway.sql  (module: AI)
-- The ai module's first schema: registered workloads and their gateway keys
-- (design/2026-09-22-ai-gateway.md). Same ReplacingMergeTree + FINAL +
-- tombstone idiom as project (0012) and auth_ingest_key (0013) — small,
-- mutable, admin-authored tables. Both carry Project: the enterprise seam.
CREATE TABLE IF NOT EXISTS {db}.ai_workload
(
    `Id`          String,
    `Project`     String,
    `Name`        String,
    `Kind`        LowCardinality(String),
    `Owner`       String,
    `Environment` String,
    `CreatedBy`   String,
    `Deleted`     UInt8 DEFAULT 0,
    `CreatedAt`   DateTime64(3) DEFAULT now64(3),
    `UpdatedAt`   DateTime64(3) DEFAULT now64(3)
)
ENGINE = ReplacingMergeTree(UpdatedAt)
ORDER BY (Project, Id);

-- A key's Project and WorkloadId are IMMUTABLE after insert: telemetry emitted
-- while the key was live must never move. State is pending -> active ->
-- revoked. A revoked row STAYS (no Deleted flag): the resolve read includes it
-- so spans the key emitted while live still find their owner. The raw secret
-- is never stored — Prefix is the first characters for identification, and
-- UpstreamId is the gateway's own id for the key (what its spans carry).
CREATE TABLE IF NOT EXISTS {db}.ai_gateway_key
(
    `Id`           String,
    `Project`      String,
    `WorkloadId`   String,
    `Name`         String,
    `UpstreamName` String,
    `UpstreamId`   String DEFAULT '',
    `Prefix`       String DEFAULT '',
    `State`        LowCardinality(String),
    `ExpiresAt`    Nullable(DateTime64(3)),
    `CreatedBy`    String,
    `CreatedAt`    DateTime64(3) DEFAULT now64(3),
    `UpdatedAt`    DateTime64(3) DEFAULT now64(3)
)
ENGINE = ReplacingMergeTree(UpdatedAt)
ORDER BY (Project, Id);
```

In `migrations.go`: append `"0025_ai_gateway.sql",` to `Ordered`, and to `ByModule`:

```go
	// ai_workload + ai_gateway_key — the ai module's first tables. Tagged AI,
	// not Core: only an install running the module registers workloads, and the
	// gateway component is a flag INSIDE that module (its routes are gated on
	// both). Same split 0014/0022 make between a table and its switch.
	"0025_ai_gateway.sql": {modules.AI},
```

Run: `cd hub && go test ./internal/storage/migrations/...`
Expected: PASS (`TestByModuleCoversOrdered`, `TestNoHardcodedDatabase`).

- [ ] **Step 2: Store types and interface**

In `hub/internal/storage/store.go`, after the `AIServiceSpend` type:

```go
// AIWorkload is one registered application, agent or runner under a project
// (design/2026-09-22-ai-gateway.md). Kind is application|agent|runner.
type AIWorkload struct {
	ID          string
	Project     string
	Name        string
	Kind        string
	Owner       string
	Environment string
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Gateway key states. pending is a row inserted before the upstream key exists
// (two-phase create); active carries the upstream id; revoked stays for
// attribution of telemetry the key emitted while live.
const (
	AIGatewayKeyPending = "pending"
	AIGatewayKeyActive  = "active"
	AIGatewayKeyRevoked = "revoked"
)

// AIGatewayKey is one per-workload gateway credential. Project and WorkloadID
// are immutable after insert. The raw secret is never stored.
type AIGatewayKey struct {
	ID           string
	Project      string
	WorkloadID   string
	Name         string
	UpstreamName string
	UpstreamID   string
	Prefix       string
	State        string
	ExpiresAt    *time.Time
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// AIGatewayKeyOwner is what the collector's attribution processor asks for:
// who owns telemetry carrying this upstream key id.
type AIGatewayKeyOwner struct {
	Project  string
	Workload string
	Key      string
}
```

In the `Store` interface, after `AISpendByService`:

```go
	// AI gateway (module ai, flag aiGateway). Save* upsert by (Project, ID);
	// callers set UpdatedAt so the newest row wins. ResolveAIGatewayKeys maps
	// upstream key ids to their owners and INCLUDES revoked keys — a span
	// emitted while the key was live is still that workload's span.
	SaveAIWorkload(ctx context.Context, w AIWorkload) error
	SaveAIGatewayKey(ctx context.Context, k AIGatewayKey) error
	ResolveAIGatewayKeys(ctx context.Context, upstreamIDs []string) (map[string]AIGatewayKeyOwner, error)
```

- [ ] **Step 3: Write the failing integration test**

`hub/internal/storage/clickhouse/aigateway_integration_test.go`:

```go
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
```

Run: `cd hub && TESTCONTAINERS_RYUK_DISABLED=true go test -tags integration -run TestAIGatewayKeysResolveIncludingRevoked ./internal/storage/clickhouse/`
Expected: compile failure — methods not on `*Store`.

- [ ] **Step 4: ClickHouse implementation**

`hub/internal/storage/clickhouse/aigateway.go`:

```go
package clickhouse

import (
	"context"
	"fmt"

	"github.com/avuru/avuru-obs/hub/internal/storage"
)

// SaveAIWorkload upserts a workload. ReplacingMergeTree keys on (Project, Id)
// and keeps the newest UpdatedAt, which the caller stamps.
func (s *Store) SaveAIWorkload(ctx context.Context, w storage.AIWorkload) error {
	err := s.conn.Exec(ctx, `
INSERT INTO ai_workload (Id, Project, Name, Kind, Owner, Environment, CreatedBy, Deleted, CreatedAt, UpdatedAt)
VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		w.ID, w.Project, w.Name, w.Kind, w.Owner, w.Environment, w.CreatedBy, w.CreatedAt, w.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save ai workload: %w", err)
	}
	return nil
}

// SaveAIGatewayKey upserts a key row (pending → active → revoked are all newer
// rows for the same (Project, Id)). Project and WorkloadID never change.
func (s *Store) SaveAIGatewayKey(ctx context.Context, k storage.AIGatewayKey) error {
	err := s.conn.Exec(ctx, `
INSERT INTO ai_gateway_key (Id, Project, WorkloadId, Name, UpstreamName, UpstreamId, Prefix, State, ExpiresAt, CreatedBy, CreatedAt, UpdatedAt)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.Project, k.WorkloadID, k.Name, k.UpstreamName, k.UpstreamID, k.Prefix, k.State, k.ExpiresAt, k.CreatedBy, k.CreatedAt, k.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save ai gateway key: %w", err)
	}
	return nil
}

// ResolveAIGatewayKeys maps upstream ids to owners. FINAL collapses each key to
// its newest state; revoked keys are deliberately included (attribution of
// what they emitted while live), pending ones cannot match (empty UpstreamId).
func (s *Store) ResolveAIGatewayKeys(ctx context.Context, upstreamIDs []string) (map[string]storage.AIGatewayKeyOwner, error) {
	out := map[string]storage.AIGatewayKeyOwner{}
	if len(upstreamIDs) == 0 {
		return out, nil
	}
	rows, err := s.conn.Query(ctx, `
SELECT UpstreamId, Project, WorkloadId, Id
FROM ai_gateway_key FINAL
WHERE UpstreamId IN (?) AND UpstreamId != ''`, upstreamIDs)
	if err != nil {
		return nil, fmt.Errorf("resolve ai gateway keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var up string
		var o storage.AIGatewayKeyOwner
		if err := rows.Scan(&up, &o.Project, &o.Workload, &o.Key); err != nil {
			return nil, fmt.Errorf("scan ai gateway key: %w", err)
		}
		out[up] = o
	}
	return out, rows.Err()
}
```

- [ ] **Step 5: Fake**

In `hub/internal/storage/storagetest/fake.go`, add fields to `Fake` after the ingest-key fields:

```go
	// AI gateway fakes. Workloads and keys keyed by ID (projects are disjoint
	// in tests, so the id is enough); Save* overwrite, mirroring the
	// ReplacingMergeTree upsert.
	AIWorkloads   map[string]storage.AIWorkload
	AIGatewayKeys map[string]storage.AIGatewayKey
```

and the methods:

```go
// SaveAIWorkload mirrors the ReplacingMergeTree upsert by ID.
func (f *Fake) SaveAIWorkload(_ context.Context, w storage.AIWorkload) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.AIWorkloads == nil {
		f.AIWorkloads = map[string]storage.AIWorkload{}
	}
	f.AIWorkloads[w.ID] = w
	return nil
}

// SaveAIGatewayKey mirrors the upsert; a later state replaces the earlier one.
func (f *Fake) SaveAIGatewayKey(_ context.Context, k storage.AIGatewayKey) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.AIGatewayKeys == nil {
		f.AIGatewayKeys = map[string]storage.AIGatewayKey{}
	}
	f.AIGatewayKeys[k.ID] = k
	return nil
}

// ResolveAIGatewayKeys includes revoked keys and skips pending (empty
// UpstreamID), like the real read.
func (f *Fake) ResolveAIGatewayKeys(_ context.Context, ids []string) (map[string]storage.AIGatewayKeyOwner, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]storage.AIGatewayKeyOwner{}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for _, k := range f.AIGatewayKeys {
		if k.UpstreamID != "" && want[k.UpstreamID] {
			out[k.UpstreamID] = storage.AIGatewayKeyOwner{Project: k.Project, Workload: k.WorkloadID, Key: k.ID}
		}
	}
	return out, nil
}
```

(`f.mu` is the fake's existing `sync.Mutex`; if the fake names it differently, use that name — do not add a second mutex.)

- [ ] **Step 6: Run everything**

Run:
```bash
cd hub && go build ./... && go test ./internal/storage/... ./internal/api/... && \
TESTCONTAINERS_RYUK_DISABLED=true go test -tags integration -run 'TestAIGatewayKeysResolveIncludingRevoked|TestMigrat' ./internal/storage/clickhouse/
```
Expected: builds (the fake satisfies the interface), unit tests PASS, integration test PASS.

- [ ] **Step 7: Commit**

```bash
git add hub/internal/storage/migrations/0025_ai_gateway.sql hub/internal/storage/migrations/migrations.go hub/internal/storage/store.go hub/internal/storage/clickhouse/aigateway.go hub/internal/storage/clickhouse/aigateway_integration_test.go hub/internal/storage/storagetest/fake.go
git commit -S -m "feat(hub): ai_workload and ai_gateway_key tables with the resolve read (module ai)"
```

---

### Task 5: Hub resolve endpoint

**Files:**
- Create: `hub/internal/api/ai_gateway_resolve.go`
- Test: `hub/internal/api/ai_gateway_resolve_test.go`
- Modify: `hub/internal/api/router.go` (inside `if active.Enabled(modules.AI)`)

**Interfaces:**
- Consumes: `a.validInternalToken(r)` (ingest_validate.go), `ResolveAIGatewayKeys` (Task 4).
- Produces: `POST /internal/v1/ai/gateway-keys/resolve` — request `{"ids":[…]}` (≤ 500 ids), response `{"keys":{"<id>":{"project","workload","key"}}}`; 401 without the token; 400 over the limit; registered only when `IngestInternalToken != ""` and the `ai` module is on.

- [ ] **Step 1: Write the failing test**

`hub/internal/api/ai_gateway_resolve_test.go`:

```go
package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/avuru/avuru-obs/hub/internal/modules"
	"github.com/avuru/avuru-obs/hub/internal/storage"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

func resolveMux(t *testing.T, fake *storagetest.Fake, token string, mods modules.Set) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	Register(mux, func() storage.Store { return fake }, Config{IngestInternalToken: token, Modules: mods})
	return mux
}

func postResolve(mux *http.ServeMux, bearer, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/ai/gateway-keys/resolve", strings.NewReader(body))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestResolveAIGatewayKeys(t *testing.T) {
	fake := &storagetest.Fake{AIGatewayKeys: map[string]storage.AIGatewayKey{
		"k1": {ID: "k1", Project: "payments", WorkloadID: "wl-a", UpstreamID: "vk-1", State: storage.AIGatewayKeyActive},
		"k2": {ID: "k2", Project: "staging", WorkloadID: "wl-b", UpstreamID: "vk-2", State: storage.AIGatewayKeyRevoked},
		"k3": {ID: "k3", Project: "payments", WorkloadID: "wl-a", UpstreamID: "", State: storage.AIGatewayKeyPending},
	}}
	mux := resolveMux(t, fake, "tok", nil)

	if w := postResolve(mux, "", `{"ids":["vk-1"]}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := postResolve(mux, "wrong", `{"ids":["vk-1"]}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", w.Code)
	}

	w := postResolve(mux, "tok", `{"ids":["vk-1","vk-2","vk-3"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("resolve: %d %s", w.Code, w.Body)
	}
	var resp struct {
		Keys map[string]struct{ Project, Workload, Key string } `json:"keys"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Keys["vk-1"].Project != "payments" || resp.Keys["vk-1"].Workload != "wl-a" || resp.Keys["vk-1"].Key != "k1" {
		t.Errorf("vk-1 = %+v", resp.Keys["vk-1"])
	}
	if resp.Keys["vk-2"].Project != "staging" {
		t.Errorf("revoked key must still resolve: %+v", resp.Keys)
	}
	if _, ok := resp.Keys["vk-3"]; ok {
		t.Errorf("unknown id must be absent: %+v", resp.Keys)
	}

	if w := postResolve(mux, "tok", `{"ids":[]}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"keys":{}`) {
		t.Errorf("empty ids: %d %s", w.Code, w.Body)
	}
	ids := make([]string, 501)
	for i := range ids {
		ids[i] = `"x"`
	}
	if w := postResolve(mux, "tok", `{"ids":[`+strings.Join(ids, ",")+`]}`); w.Code != http.StatusBadRequest {
		t.Errorf("501 ids: %d", w.Code)
	}
}

func TestResolveAIGatewayKeysRouteGates(t *testing.T) {
	fake := &storagetest.Fake{}
	// No token → route absent (404), like the ingest-key validate route.
	if w := postResolve(resolveMux(t, fake, "", nil), "", `{"ids":[]}`); w.Code != http.StatusNotFound {
		t.Errorf("no token configured: %d, want 404", w.Code)
	}
	// Module off → route absent.
	if w := postResolve(resolveMux(t, fake, "tok", mustParseModules(t, "core")), "tok", `{"ids":[]}`); w.Code != http.StatusNotFound {
		t.Errorf("ai module off: %d, want 404", w.Code)
	}
}
```

Add this helper at the bottom of the test file:

```go
func mustParseModules(t *testing.T, list string) modules.Set {
	t.Helper()
	set, err := modules.Parse(list)
	if err != nil {
		t.Fatal(err)
	}
	return set
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd hub && go test ./internal/api/ -run 'TestResolveAIGatewayKeys'`
Expected: both tests fail with 404 (route missing).

- [ ] **Step 3: Handler and route**

`hub/internal/api/ai_gateway_resolve.go`:

```go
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
```

In `router.go`, inside the existing `if active.Enabled(modules.AI) { … }` block, after the four `/api/v1/ai/*` reads:

```go
		// Collector-facing key resolution for the AI gateway's attribution
		// processor (design/2026-09-22-ai-gateway.md). Same guard as the
		// ingest-key validate route: the shared internal token, no session,
		// and absent entirely when no token is configured.
		if cfg.IngestInternalToken != "" {
			mux.Handle("POST /internal/v1/ai/gateway-keys/resolve", handle(a.handleResolveAIGatewayKeys))
		}
```

- [ ] **Step 4: Run**

Run: `cd hub && go test ./internal/api/`
Expected: PASS, including the permissions-matrix tests (the route is `Public` in the matrix like the validate route — if a matrix test enumerates public routes explicitly, add this one beside `/internal/v1/ingest-keys/validate` with the same justification).

- [ ] **Step 5: Lint and commit**

Run: `cd hub && ~/go/bin/golangci-lint run ./internal/api/... ./internal/storage/...`
Expected: clean.

```bash
git add hub/internal/api/ai_gateway_resolve.go hub/internal/api/ai_gateway_resolve_test.go hub/internal/api/router.go
git commit -S -m "feat(hub): POST /internal/v1/ai/gateway-keys/resolve for the attribution processor"
```

---

### Task 6: Chart — values, schema, helpers, guards, the Bifrost component

**Files:**
- Modify: `deploy/helm/avuruobs/values.yaml`
- Modify: `deploy/helm/avuruobs/values.schema.json`
- Modify: `deploy/helm/avuruobs/templates/_helpers.tpl`
- Modify: `deploy/helm/avuruobs/templates/component-toggles.yaml`
- Create: `deploy/helm/avuruobs/templates/ai-gateway-secret.yaml`
- Create: `deploy/helm/avuruobs/templates/ai-gateway-pvc.yaml`
- Create: `deploy/helm/avuruobs/templates/ai-gateway-deploy.yaml`
- Create: `deploy/helm/avuruobs/templates/ai-gateway-svc.yaml`

**Interfaces:**
- Produces: values `aiGateway.{enabled, image.{repository, tag, digest}, replicas, persistence.{size, storageClass}, providers.<name>.{existingSecret, baseUrl}, admin.{username, password}, resources}`; helpers `avuruobs.aiGatewayEnabled` (true/""), `avuruobs.aiGatewaySecretName`, `avuruobs.aiGatewayImage`, `avuruobs.hubAIResolveUrl`; Secret keys `admin-username`, `admin-password`, `ingest-token`, `config.json`; objects named `<fullname>-ai-gateway`; plan 3 reads `admin-username`/`admin-password` into the hub.

- [ ] **Step 1: Values**

Append to `deploy/helm/avuruobs/values.yaml`, directly after the `ai:` block:

```yaml
# AI gateway (design/2026-09-22-ai-gateway.md): an OPTIONAL Bifrost instance
# that issues per-workload keys and enforces model allowlists, monetary budgets
# and rate limits BEFORE a request reaches a provider. Its spans land in this
# install's ClickHouse under the project and workload the validated key belongs
# to — never under what the caller claimed.
#
# Born OFF. A feature of the ai module, not a module: it deploys a component,
# it does not gate a signal. Off means a byte-identical render.
#
# REQUIRES (chart guards enforce all three):
#   modules.ai.enabled    — the screen that manages it is the AI screen
#   gateway.enabled       — the collector receives its spans
#   auth.ingest.mode != off — the attribution processor resolves keys through
#                           the same hub internal token the ingest keys use
#
# One replica, by design: OSS Bifrost keeps governance state in its own
# embedded store, so a second replica would enforce a second budget. The
# product says so rather than pretending otherwise.
#
# Content persistence is OFF at the gateway's log store AND at its OTel
# exporter (two independent upstream controls), and our own redaction stage
# runs on the pipeline besides. Not a value: v1 does not offer turning it on.
aiGateway:
  enabled: false
  image:
    repository: maximhq/bifrost
    tag: v2.2.1
    # Manifest-list digest from agent_docs/tech_stack.md. Set → pulled by
    # digest and the tag is documentation. Empty → the tag is used (only for
    # a deliberate, temporary evaluation of another build).
    digest: "sha256:BIFROST_DIGEST"
  replicas: 1
  persistence:
    size: 1Gi
    storageClass: ""
  # Provider connections. The KEY is Bifrost's provider name (openai,
  # anthropic, ...). The Secret must carry `api-key`; the hub never sees it.
  # baseUrl points a stock provider at a compatible endpoint (network_config.base_url).
  providers: {}
  #  openai:
  #    existingSecret: openai-api-key
  #    baseUrl: ""
  # Management-API credentials. The password is generated once and reused on
  # upgrade when empty (lookup), like the ingest token. Only the hub reads it.
  admin:
    username: avuru
    password: ""
  resources:
    requests:
      cpu: 100m
      memory: 256Mi
    limits:
      memory: 1Gi
```

Replace `BIFROST_DIGEST` with plan 1's digest.

- [ ] **Step 2: Schema**

In `deploy/helm/avuruobs/values.schema.json`, add a top-level property beside `ai`:

```json
    "aiGateway": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "enabled": { "type": "boolean" },
        "image": {
          "type": "object",
          "additionalProperties": false,
          "properties": {
            "repository": { "type": "string", "minLength": 1 },
            "tag": { "type": "string" },
            "digest": { "type": "string", "pattern": "^(sha256:[0-9a-f]{64})?$" }
          },
          "required": ["repository"]
        },
        "replicas": { "type": "integer", "minimum": 1, "maximum": 1 },
        "persistence": {
          "type": "object",
          "additionalProperties": false,
          "properties": {
            "size": { "type": "string", "minLength": 1 },
            "storageClass": { "type": "string" }
          }
        },
        "providers": {
          "type": "object",
          "additionalProperties": {
            "type": "object",
            "additionalProperties": false,
            "properties": {
              "existingSecret": { "type": "string", "minLength": 1 },
              "baseUrl": { "type": "string" }
            },
            "required": ["existingSecret"]
          }
        },
        "admin": {
          "type": "object",
          "additionalProperties": false,
          "properties": {
            "username": { "type": "string", "minLength": 1 },
            "password": { "type": "string" }
          }
        },
        "resources": { "type": "object" }
      }
    },
```

- [ ] **Step 3: Helpers**

Append to `deploy/helm/avuruobs/templates/_helpers.tpl`:

```
{{/* AI gateway (design/2026-09-22-ai-gateway.md). Same true/"" contract as the
     collect* helpers — consume via `if include`, never compare to "false". The
     guards in component-toggles.yaml refuse the combinations this cannot
     render sensibly, so this helper is the flag and nothing else. */}}
{{- define "avuruobs.aiGatewayEnabled" -}}
{{- if .Values.aiGateway.enabled -}}true{{- end -}}
{{- end -}}

{{- define "avuruobs.aiGatewaySecretName" -}}
{{- printf "%s-ai-gateway" (include "avuruobs.fullname" .) -}}
{{- end -}}

{{/* Bifrost image reference: by digest when pinned (the tag is then
     documentation), by tag otherwise. Digests never pass through the
     registry-prefix helper — a digest names an exact blob, not a tag to
     re-home. */}}
{{- define "avuruobs.aiGatewayImage" -}}
{{- $i := .Values.aiGateway.image -}}
{{- if $i.digest -}}{{ $i.repository }}@{{ $i.digest }}{{- else -}}{{ $i.repository }}:{{ $i.tag }}{{- end -}}
{{- end -}}

{{/* Where the attribution processor resolves key ids. Follows hubValidateUrl:
     this namespace's hub, or the central one for a gateway-only cluster. */}}
{{- define "avuruobs.hubAIResolveUrl" -}}
{{- if .Values.hub.enabled -}}
http://{{ include "avuruobs.fullname" . }}-hub:80/internal/v1/ai/gateway-keys/resolve
{{- else -}}
{{ trimSuffix "/" .Values.hub.external.url }}/internal/v1/ai/gateway-keys/resolve
{{- end -}}
{{- end -}}
```

- [ ] **Step 4: Guards**

Append to `deploy/helm/avuruobs/templates/component-toggles.yaml`:

```
{{- /* AI gateway (design/2026-09-22-ai-gateway.md). Three things it cannot do
       without, each refused with the reason. */}}
{{- if .Values.aiGateway.enabled }}
  {{- if not .Values.modules.ai.enabled }}
  {{- fail "aiGateway.enabled requires modules.ai.enabled — the Workloads and Access & budgets tabs live on the AI screen, and the ai module owns the ai_workload / ai_gateway_key tables." }}
  {{- end }}
  {{- if not .Values.gateway.enabled }}
  {{- fail "aiGateway.enabled requires gateway.enabled — the gateway's spans are attributed by the collector's aiattribution processor; without a collector here they have nowhere to go." }}
  {{- end }}
  {{- if eq .Values.auth.ingest.mode "off" }}
  {{- fail "aiGateway.enabled requires auth.ingest.mode to be log or enforce — the attribution processor resolves key ids through the hub with the ingest internal token, which only exists when ingest keys are on." }}
  {{- end }}
{{- end }}
```

- [ ] **Step 5: Secret (with the rendered Bifrost config)**

`deploy/helm/avuruobs/templates/ai-gateway-secret.yaml`:

```
{{- /*
AI gateway material (design/2026-09-22-ai-gateway.md):
  admin-username / admin-password — Bifrost's management-API credentials.
      Only the hub mounts them (plan 3); applications hold virtual keys, which
      the management API does not accept.
  ingest-token — bearer token shared by Bifrost's OTel exporter and the
      collector's otlp/aigateway receiver. Nothing else holds it.
  config.json — Bifrost's whole configuration. It lives in the SECRET, not a
      ConfigMap, because the admin password and the ingest token are literal
      values inside it (Bifrost's `env.` indirection covers provider keys, and
      those DO stay in the operator's Secrets — see providers below).
Generated once and reused on upgrade via lookup, like the ingest Secret:
regenerating the token would break export mid-flight; regenerating the admin
password would lock the hub out of a gateway it manages.
*/ -}}
{{- if include "avuruobs.aiGatewayEnabled" . }}
{{- $name := include "avuruobs.aiGatewaySecretName" . }}
{{- $existing := (lookup "v1" "Secret" .Release.Namespace $name) }}
{{- $password := .Values.aiGateway.admin.password }}
{{- if not $password }}
  {{- $existingPw := dig "data" "admin-password" "" $existing }}
  {{- if $existingPw }}{{ $password = $existingPw | b64dec }}{{ else }}{{ $password = randAlphaNum 32 }}{{ end }}
{{- end }}
{{- $token := "" }}
{{- $existingToken := dig "data" "ingest-token" "" $existing }}
{{- if $existingToken }}{{ $token = $existingToken | b64dec }}{{ else }}{{ $token = randAlphaNum 40 }}{{ end }}
{{- /* Providers: one key per configured provider, read from an env var the
       Deployment fills from the operator's Secret. Bifrost resolves `env.X`
       itself, so the provider secret never appears in this document. */}}
{{- $providers := dict }}
{{- range $pname, $p := .Values.aiGateway.providers }}
  {{- $env := printf "AVURUOBS_AI_PROVIDER_%s_KEY" ($pname | upper | replace "-" "_") }}
  {{- $net := dict "default_request_timeout_in_seconds" 60 "max_retries" 1 }}
  {{- if $p.baseUrl }}{{ $_ := set $net "base_url" $p.baseUrl }}{{ end }}
  {{- $_ := set $providers $pname (dict
        "keys" (list (dict "name" "chart" "value" (printf "env.%s" $env) "models" (list) "weight" 1.0))
        "network_config" $net) }}
{{- end }}
{{- $collector := printf "http://%s-gateway:4338/v1/traces" (include "avuruobs.fullname" .) }}
{{- $cfg := dict
    "client" (dict "drop_excess_requests" false "enforce_auth_on_inference" true "disable_content_logging" true)
    "providers" $providers
    "governance" (dict "auth_config" (dict "is_enabled" true "admin_username" .Values.aiGateway.admin.username "admin_password" $password))
    "config_store" (dict "enabled" true "type" "sqlite" "config" (dict "path" "/app/data/config.db"))
    "logs_store" (dict "enabled" false)
    "plugins" (list (dict "name" "otel" "enabled" true "config" (dict
        "collector_url" $collector
        "protocol" "http"
        "trace_type" "genai_extension"
        "service_name" "ai-gateway"
        "headers" (dict "Authorization" (printf "Bearer %s" $token))
        "disable_content_logging" true
        "disable_root_span_content" true
        "metrics_enabled" false)))
}}
apiVersion: v1
kind: Secret
metadata:
  name: {{ $name }}
  labels:
    {{- include "avuruobs.labels" . | nindent 4 }}
    app.kubernetes.io/component: ai-gateway
type: Opaque
data:
  admin-username: {{ .Values.aiGateway.admin.username | b64enc | quote }}
  admin-password: {{ $password | b64enc | quote }}
  ingest-token: {{ $token | b64enc | quote }}
  config.json: {{ $cfg | toJson | b64enc | quote }}
{{- end }}
```

- [ ] **Step 6: PVC, Deployment, Service**

`deploy/helm/avuruobs/templates/ai-gateway-pvc.yaml`:

```
{{- if include "avuruobs.aiGatewayEnabled" . }}
{{- /* Bifrost's embedded store: virtual keys, budgets and spend counters. This
       is what makes "no additional database service" true, and what makes
       one replica the ceiling. */}}
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: {{ include "avuruobs.fullname" . }}-ai-gateway
  labels:
    {{- include "avuruobs.labels" . | nindent 4 }}
    app.kubernetes.io/component: ai-gateway
spec:
  accessModes: ["ReadWriteOnce"]
  {{- with .Values.aiGateway.persistence.storageClass }}
  storageClassName: {{ . | quote }}
  {{- end }}
  resources:
    requests:
      storage: {{ .Values.aiGateway.persistence.size | quote }}
{{- end }}
```

`deploy/helm/avuruobs/templates/ai-gateway-deploy.yaml`:

```
{{- if include "avuruobs.aiGatewayEnabled" . }}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ include "avuruobs.fullname" . }}-ai-gateway
  labels:
    {{- include "avuruobs.labels" . | nindent 4 }}
    app.kubernetes.io/component: ai-gateway
spec:
  # ONE replica and Recreate: the embedded store is a single SQLite file on a
  # ReadWriteOnce volume. A rolling update would start a second writer.
  replicas: {{ .Values.aiGateway.replicas }}
  strategy:
    type: Recreate
  selector:
    matchLabels:
      {{- include "avuruobs.selectorLabels" . | nindent 6 }}
      app.kubernetes.io/component: ai-gateway
  template:
    metadata:
      labels:
        {{- include "avuruobs.selectorLabels" . | nindent 8 }}
        app.kubernetes.io/component: ai-gateway
      annotations:
        checksum/config: {{ include (print $.Template.BasePath "/ai-gateway-secret.yaml") . | sha256sum }}
    spec:
      {{- with .Values.image.pullSecrets }}
      imagePullSecrets:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      containers:
        - name: bifrost
          image: {{ include "avuruobs.aiGatewayImage" . }}
          imagePullPolicy: {{ .Values.image.pullPolicy }}
          env:
            {{- range $pname, $p := .Values.aiGateway.providers }}
            - name: AVURUOBS_AI_PROVIDER_{{ $pname | upper | replace "-" "_" }}_KEY
              valueFrom:
                secretKeyRef:
                  name: {{ $p.existingSecret }}
                  key: api-key
            {{- end }}
          ports:
            - name: http
              containerPort: 8080
          volumeMounts:
            - name: data
              mountPath: /app/data
            {{- /* The config sits INSIDE the data mount as a subPath so Bifrost
                   finds it at its default location; the qualification
                   (docs/runbooks/ai-gateway-qualification.md, row 23) verified
                   a read-only file there is accepted. */}}
            - name: config
              mountPath: /app/data/config.json
              subPath: config.json
              readOnly: true
          readinessProbe:
            tcpSocket:
              port: http
            initialDelaySeconds: 5
            periodSeconds: 10
          livenessProbe:
            tcpSocket:
              port: http
            initialDelaySeconds: 15
            periodSeconds: 20
          resources:
            {{- toYaml .Values.aiGateway.resources | nindent 12 }}
      volumes:
        - name: data
          persistentVolumeClaim:
            claimName: {{ include "avuruobs.fullname" . }}-ai-gateway
        - name: config
          secret:
            secretName: {{ include "avuruobs.aiGatewaySecretName" . }}
            items:
              - key: config.json
                path: config.json
{{- end }}
```

`deploy/helm/avuruobs/templates/ai-gateway-svc.yaml`:

```
{{- if include "avuruobs.aiGatewayEnabled" . }}
{{- /* In-cluster only. The chart's Ingress never routes here: Bifrost's
       management API shares this port with inference, and exposing inference
       externally is an operator recipe that allowlists the inference paths
       and nothing else. */}}
apiVersion: v1
kind: Service
metadata:
  name: {{ include "avuruobs.fullname" . }}-ai-gateway
  labels:
    {{- include "avuruobs.labels" . | nindent 4 }}
    app.kubernetes.io/component: ai-gateway
spec:
  type: ClusterIP
  selector:
    {{- include "avuruobs.selectorLabels" . | nindent 4 }}
    app.kubernetes.io/component: ai-gateway
  ports:
    - name: http
      port: 8080
      targetPort: http
{{- end }}
```

- [ ] **Step 7: Sync the hub's chart copy and render**

Run:
```bash
make sync-hub-chart && cd hub && go test -count=1 ./internal/collection/ && cd .. && \
helm template test deploy/helm/avuruobs --set aiGateway.enabled=true --set modules.ai.enabled=true | grep -E 'kind: |maximhq/bifrost@' | sort | uniq -c
```
Expected: `chartsync` test PASS; the render lists `Deployment`, `PersistentVolumeClaim`, `Secret`, `Service` for the AI gateway and the image line `maximhq/bifrost@sha256:…`. Also decode the config to eyeball it:
```bash
helm template test deploy/helm/avuruobs --set aiGateway.enabled=true --set modules.ai.enabled=true -s templates/ai-gateway-secret.yaml | grep 'config.json:' | awk '{print $2}' | tr -d '"' | base64 -d | jq .
```
Expected: valid JSON with `client.enforce_auth_on_inference: true`, both content controls `true`, `plugins[0].config.collector_url` = `http://test-avuruobs-gateway:4338/v1/traces` and an `Authorization: Bearer …` header.

- [ ] **Step 8: Commit**

```bash
git add deploy/helm/avuruobs/values.yaml deploy/helm/avuruobs/values.schema.json deploy/helm/avuruobs/templates/_helpers.tpl deploy/helm/avuruobs/templates/component-toggles.yaml deploy/helm/avuruobs/templates/ai-gateway-*.yaml hub/internal/collection/chart
git commit -S -m "feat(helm): optional AI gateway — Bifrost by digest, one replica, config in the Secret"
```

---

### Task 7: Chart — collector wiring, render assertions, README

**Files:**
- Modify: `deploy/helm/avuruobs/templates/gateway-config.yaml`
- Modify: `deploy/helm/avuruobs/templates/gateway-deploy.yaml`
- Modify: `deploy/helm/avuruobs/templates/gateway-svc.yaml`
- Modify: `deploy/helm/template-test.sh`
- Modify: `deploy/helm/README.md`

- [ ] **Step 1: gateway-config.yaml**

Add `{{- $aiGW := include "avuruobs.aiGatewayEnabled" . }}` beside the other `$…` variables at the top of `config.yaml: |`.

Under `receivers:` after the `otlp:` block:

```
    {{- if $aiGW }}
      # The AI gateway's dedicated receiver (design/2026-09-22-ai-gateway.md).
      # Its own ports and its own authenticator: the bundled gateway and this
      # collector share one chart-generated bearer token, and ordinary OTLP
      # clients on 4317/4318 never reach this pipeline. Attribution below
      # trusts the KEY ID on each span, not the sender.
      otlp/aigateway:
        protocols:
          grpc:
            endpoint: 0.0.0.0:4337
            auth:
              authenticator: bearertokenauth/aigateway
          http:
            endpoint: 0.0.0.0:4338
            auth:
              authenticator: bearertokenauth/aigateway
    {{- end }}
```

Under `processors:` before `batch:`:

```
    {{- if $aiGW }}
      # Resolves each span's gateway key id to its owning project/workload
      # through the hub, splits mixed batches per project, stamps avuru.tenant
      # (overwriting any claim) and drops what it cannot own — counted in
      # avuru_ai_attribution_dropped_total{reason}. MUST run before batch.
      aiattribution:
        hub_resolve_url: {{ include "avuruobs.hubAIResolveUrl" . }}
        internal_token: ${env:AVURUOBS_INGEST_INTERNAL_TOKEN}
        cache_ttl: {{ .Values.auth.ingest.cacheTTL | quote }}
        stale_grace: {{ .Values.auth.ingest.staleGrace | quote }}
    {{- end }}
```

Under `extensions:` after `health_check`:

```
    {{- if $aiGW }}
      bearertokenauth/aigateway:
        scheme: Bearer
        token: ${env:AVURUOBS_AI_GATEWAY_INGEST_TOKEN}
    {{- end }}
```

Change the `service.extensions` line to:

```
      extensions: [health_check{{ if $ingestAuth }}, avuruingestauth{{ end }}{{ if $aiGW }}, bearertokenauth/aigateway{{ end }}]
```

After the `traces:` pipeline (before the `logs` block):

```
    {{- if $aiGW }}
        # Managed gateway spans. Redaction first (a rule that exists costs
        # nothing to apply twice), then attribution, then batch. ClickHouse
        # only: these spans are attributed to THIS install's projects, and a
        # forward target has no notion of them.
        traces/aigateway:
          receivers: [otlp/aigateway]
          processors: [{{ $genaiStage }}aiattribution, batch]
          exporters: [clickhouse]
    {{- end }}
```

- [ ] **Step 2: gateway-deploy.yaml and gateway-svc.yaml**

In `gateway-deploy.yaml` `env:`, after the `AVURUOBS_INGEST_INTERNAL_TOKEN` block:

```
            {{- if include "avuruobs.aiGatewayEnabled" . }}
            - name: AVURUOBS_AI_GATEWAY_INGEST_TOKEN
              valueFrom:
                secretKeyRef:
                  name: {{ include "avuruobs.aiGatewaySecretName" . }}
                  key: ingest-token
            {{- end }}
```

In its `ports:` after `otlp-http`:

```
            {{- if include "avuruobs.aiGatewayEnabled" . }}
            - name: otlp-ai-grpc
              containerPort: 4337
            - name: otlp-ai-http
              containerPort: 4338
            {{- end }}
```

In `gateway-svc.yaml` `ports:` after `otlp-http`:

```
    {{- if include "avuruobs.aiGatewayEnabled" . }}
    # AI gateway export — in-cluster only, bearer-authenticated.
    - name: otlp-ai-grpc
      port: 4337
      targetPort: otlp-ai-grpc
    - name: otlp-ai-http
      port: 4338
      targetPort: otlp-ai-http
    {{- end }}
```

- [ ] **Step 3: Render assertions**

Append to `deploy/helm/template-test.sh` (before its final summary line, if it has one; otherwise at the end):

```bash
echo "== AI gateway: off by default renders nothing new"
out="$(render)"
grep -q 'ai-gateway' <<<"$out" && fail "ai-gateway objects rendered without aiGateway.enabled"
grep -q 'otlp/aigateway' <<<"$out" && fail "aigateway receiver rendered without opt-in"
grep -q 'aiattribution' <<<"$out" && fail "aiattribution processor rendered without opt-in"
grep -q 'bearertokenauth' <<<"$out" && fail "bearertokenauth rendered without opt-in"
ok "aiGateway off: no objects, collector config unchanged"

echo "== AI gateway: on renders the component and the collector wiring"
out="$(render --set aiGateway.enabled=true --set modules.ai.enabled=true)"
for want in 'name: test-avuruobs-ai-gateway' 'kind: PersistentVolumeClaim' 'type: Recreate' \
            'maximhq/bifrost@sha256:' 'otlp/aigateway:' 'bearertokenauth/aigateway:' 'aiattribution:' \
            'traces/aigateway:' 'AVURUOBS_AI_GATEWAY_INGEST_TOKEN' 'containerPort: 4338' \
            'hub_resolve_url: http://test-avuruobs-hub:80/internal/v1/ai/gateway-keys/resolve'; do
  grep -q -- "$want" <<<"$out" || fail "aiGateway on: missing '$want'"
done
grep -q 'replicas: 1' <<<"$(render --set aiGateway.enabled=true --set modules.ai.enabled=true -s templates/ai-gateway-deploy.yaml)" || fail "ai-gateway replicas != 1"
ok "Deployment/PVC/Secret/Service + receiver/extension/processor/pipeline"

echo "== AI gateway: processor order — genai redaction, attribution, then batch"
grep -q 'processors: \[transform/genai, aiattribution, batch\]' <<<"$out" || fail "traces/aigateway processor order"
ok "transform/genai, aiattribution, batch"

echo "== AI gateway: refused without ai module / collector / ingest keys"
render --set aiGateway.enabled=true >/dev/null 2>&1 && fail "aiGateway rendered without modules.ai.enabled"
render --set aiGateway.enabled=true --set modules.ai.enabled=true --set gateway.enabled=false >/dev/null 2>&1 && fail "aiGateway rendered without gateway.enabled"
render --set aiGateway.enabled=true --set modules.ai.enabled=true --set auth.ingest.mode=off >/dev/null 2>&1 && fail "aiGateway rendered with auth.ingest.mode=off"
render --set aiGateway.enabled=true --set modules.ai.enabled=true --set aiGateway.replicas=2 >/dev/null 2>&1 && fail "aiGateway.replicas=2 accepted"
ok "three guards + schema ceiling on replicas"

echo "== AI gateway: the Ingress never routes to it"
out="$(render --set aiGateway.enabled=true --set modules.ai.enabled=true --set ingress.enabled=true -s templates/ingress.yaml)"
grep -q 'ai-gateway' <<<"$out" && fail "ingress routes to the AI gateway"
ok "ingress unchanged"

echo "== AI gateway: config.json in the Secret carries both content controls off and the export header"
cfg="$(render --set aiGateway.enabled=true --set modules.ai.enabled=true -s templates/ai-gateway-secret.yaml | grep 'config.json:' | awk '{print $2}' | tr -d '"' | base64 -d)"
grep -q '"enforce_auth_on_inference":true' <<<"$cfg" || fail "enforce_auth_on_inference not true"
[ "$(grep -o '"disable_content_logging":true' <<<"$cfg" | wc -l | tr -d ' ')" = "2" ] || fail "content logging must be off at BOTH controls"
grep -q '"disable_root_span_content":true' <<<"$cfg" || fail "root span content not disabled"
grep -q '"collector_url":"http://test-avuruobs-gateway:4338/v1/traces"' <<<"$cfg" || fail "collector_url"
grep -q '"Authorization":"Bearer ' <<<"$cfg" || fail "export bearer header"
grep -q '"is_enabled":true' <<<"$cfg" || fail "admin auth not enabled"
ok "config.json"

echo "== AI gateway: a provider becomes an env-backed key, never a literal"
out="$(render --set aiGateway.enabled=true --set modules.ai.enabled=true --set aiGateway.providers.openai.existingSecret=my-openai)"
grep -q 'AVURUOBS_AI_PROVIDER_OPENAI_KEY' <<<"$out" || fail "provider env missing"
grep -q 'name: my-openai' <<<"$out" || fail "provider secret ref missing"
cfg="$(render --set aiGateway.enabled=true --set modules.ai.enabled=true --set aiGateway.providers.openai.existingSecret=my-openai -s templates/ai-gateway-secret.yaml | grep 'config.json:' | awk '{print $2}' | tr -d '"' | base64 -d)"
grep -q '"value":"env.AVURUOBS_AI_PROVIDER_OPENAI_KEY"' <<<"$cfg" || fail "provider key must be an env. reference"
ok "providers via Secret + env"
```

Run: `make helm-check`
Expected: every new `ok:` line prints; no `FAIL`.

- [ ] **Step 4: README**

Add to `deploy/helm/README.md`, before `## Upgrading`:

```markdown
## AI gateway (optional)

`aiGateway.enabled=true` deploys one Bifrost instance (pinned by digest) that
issues a key per registered workload and enforces model allowlists, monthly
budgets and rate limits before a request reaches a provider. Its spans land in
this install's ClickHouse under the project and workload the **validated key**
belongs to; a tenant label set by the caller is ignored on that path.

Requires `modules.ai.enabled`, `gateway.enabled` and `auth.ingest.mode` of
`log` or `enforce` (the chart refuses otherwise, with the reason).

```yaml
modules:
  ai:
    enabled: true
aiGateway:
  enabled: true
  providers:
    openai:
      existingSecret: openai-api-key   # key: api-key
```

Applications call the in-cluster Service `<release>-ai-gateway:8080` with the
key the Workloads screen issued (`x-bf-vk` header). The chart's Ingress never
routes to it; exposing inference outside the cluster is your own Ingress rule,
allowlisting `/v1/chat/completions` and the other inference paths — never
`/api/`.

What it does not do, stated plainly: one replica only (the governance state is
an embedded store on a PVC); a request already running when a budget is reached
may finish and exceed it (the overrun is shown); Bifrost prices requests from
its own model catalog, which it refreshes from upstream — that is an outbound
call the gateway makes, beside the provider calls.

Content persistence is off at the gateway's log store and its OTel exporter,
and the collector's `gateway.genai.redactContent` stage runs on top.
```

- [ ] **Step 5: Commit**

```bash
git add deploy/helm/avuruobs/templates/gateway-config.yaml deploy/helm/avuruobs/templates/gateway-deploy.yaml deploy/helm/avuruobs/templates/gateway-svc.yaml deploy/helm/template-test.sh deploy/helm/README.md
git commit -S -m "feat(helm): AI-gateway receiver, attribution processor and pipeline behind aiGateway.enabled"
```

---

### Task 8: Compose overlay and the attribution e2e

**Files:**
- Modify: `deploy/compose/gateway/config.aigateway-qual.yaml`
- Create: `deploy/compose/aigateway/bifrost.config.attributed.json`
- Modify: `deploy/compose/docker-compose.aigateway-e2e.yaml`
- Modify: `Makefile`
- Create: `e2e/aigateway_attribution_test.go`

**Interfaces:**
- Consumes (plan 1 helpers): `createVK`, `chat`, `chQuery`, `chCount`, `waitSpans`, `composeAIGateway`, `waitAIGatewayReady`, `requireAIGatewayE2E`, `poll`, `chURL`, `hubURL`.
- Produces: host port `4358` → collector `4338`; env `AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION=1`; make target `e2e-aigateway-attribution`.

- [ ] **Step 1: Collector config — add the AI receiver and pipeline (the qual pipeline on 4318 is unchanged)**

Replace `deploy/compose/gateway/config.aigateway-qual.yaml` with:

```yaml
# Gateway collector config for the AI-gateway overlay.
#
# Two pipelines. `traces` (4317/4318) is the QUALIFICATION path: no redaction
# and no attribution, so Bifrost's own content controls are what plan 1
# measures. `traces/aigateway` (4337/4338) is the SHIPPED path plan 2 built:
# bearer-authenticated, redacted, attributed by the hub-resolved key id. Which
# one Bifrost exports to is decided by the Bifrost config file the overlay
# mounts (AVURUOBS_AIGATEWAY_CONFIG).
receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 0.0.0.0:4317
      http:
        endpoint: 0.0.0.0:4318
  otlp/aigateway:
    protocols:
      grpc:
        endpoint: 0.0.0.0:4337
        auth:
          authenticator: bearertokenauth/aigateway
      http:
        endpoint: 0.0.0.0:4338
        auth:
          authenticator: bearertokenauth/aigateway

processors:
  transform/genai:
    error_mode: ignore
    trace_statements:
      - context: span
        statements:
          - 'delete_matching_keys(span.attributes, "^gen_ai\\.(prompt|completion|input\\.messages|output\\.messages|system_instructions|content)")'
      - context: spanevent
        statements:
          - 'delete_matching_keys(spanevent.attributes, "^gen_ai\\.(prompt|completion|input|output|system_instructions|content)")'
  aiattribution:
    hub_resolve_url: http://hub:8080/internal/v1/ai/gateway-keys/resolve
    internal_token: ${env:AVURUOBS_INGEST_INTERNAL_TOKEN}
    # Short TTL so a test does not wait out a verdict; grace long enough for the
    # hub-outage check.
    cache_ttl: 2s
    stale_grace: 2m
  batch:
    send_batch_size: 4096
    timeout: 1s

exporters:
  clickhouse:
    endpoint: tcp://clickhouse:9000
    username: avuru
    password: avuru
    database: otel
    create_schema: false
    timeout: 10s
    retry_on_failure:
      enabled: true
      initial_interval: 2s
      max_elapsed_time: 60s

extensions:
  health_check:
    endpoint: 0.0.0.0:13133
  bearertokenauth/aigateway:
    scheme: Bearer
    token: ${env:AVURUOBS_AI_GATEWAY_INGEST_TOKEN}

service:
  extensions: [health_check, bearertokenauth/aigateway]
  pipelines:
    traces:
      receivers: [otlp]
      processors: [batch]
      exporters: [clickhouse]
    traces/aigateway:
      receivers: [otlp/aigateway]
      processors: [transform/genai, aiattribution, batch]
      exporters: [clickhouse]
```

- [ ] **Step 2: Bifrost config that exports to the attributed path**

`deploy/compose/aigateway/bifrost.config.attributed.json`: a copy of `bifrost.config.json` whose otel plugin config is:

```json
      "config": {
        "collector_url": "http://gateway:4338/v1/traces",
        "protocol": "http",
        "trace_type": "genai_extension",
        "service_name": "ai-gateway",
        "headers": { "Authorization": "Bearer e2e-aigateway-token" },
        "disable_content_logging": true,
        "disable_root_span_content": true,
        "metrics_enabled": false
      }
```

(Everything else identical to `bifrost.config.json`. If plan 1 recorded that the otel plugin's `headers` field is spelled differently, use the recorded spelling here and in the chart's Secret template together.)

- [ ] **Step 3: Overlay**

In `deploy/compose/docker-compose.aigateway-e2e.yaml`:

- `hub.environment` gains `AVURUOBS_INGEST_INTERNAL_TOKEN: e2e-internal-token`.
- `gateway` gains:
  ```yaml
    environment:
      AVURUOBS_INGEST_INTERNAL_TOKEN: e2e-internal-token
      AVURUOBS_AI_GATEWAY_INGEST_TOKEN: e2e-aigateway-token
    depends_on:
      migrate:
        condition: service_completed_successfully
      hub:
        condition: service_started
  ```
  and its `ports: !override` list gains `- "127.0.0.1:4358:4338"`.
- The header comment gains a third line: `#   make e2e-aigateway-attribution  # Bifrost exports to the attributed receiver (plan 2)`.

- [ ] **Step 4: Make target**

Append to `Makefile` after `e2e-aigateway-content-on`:

```make
# The shipped collection path (design/2026-09-22-ai-gateway.md, plan 2):
# Bifrost exports to the bearer-authenticated receiver, and aiattribution
# lands each span under the project its key belongs to — or drops it.
e2e-aigateway-attribution: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e-aigateway-attribution: export AVURUOBS_AIGATEWAY_CONFIG := bifrost.config.attributed.json
e2e-aigateway-attribution:
	$(AIGATEWAY_COMPOSE) down -v --remove-orphans
	$(AIGATEWAY_COMPOSE) up -d --build --wait clickhouse hub
	$(AIGATEWAY_COMPOSE) up -d --build gateway mockllm ai-gateway
	cd e2e && AVURUOBS_E2E_AIGATEWAY=1 AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION=1 \
		AVURUOBS_E2E_HUB_URL=http://localhost:18086 \
		AVURUOBS_E2E_CH_URL=http://localhost:18125 \
		AVURUOBS_E2E_COMPOSE_ARGS="$(AIGATEWAY_COMPOSE_ARGS)" \
		go test -tags=e2e -count=1 -v -run 'AIGatewayAttribution' ./... ; rc=$$? ; \
	cd .. && $(AIGATEWAY_COMPOSE) down -v && exit $$rc
```

Add it to `.PHONY`.

- [ ] **Step 5: The e2e**

`e2e/aigateway_attribution_test.go`:

```go
//go:build e2e

// The trusted attribution path end to end (design/2026-09-22-ai-gateway.md,
// plan 2). OPT-IN: AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION=1 under the aigateway
// overlay with the attributed Bifrost config (make e2e-aigateway-attribution).
//
// Four properties:
//  1. a key the hub knows lands its spans under ITS project and workload;
//  2. a key the hub does not know is dropped — never stored under a guess;
//  3. a sender that forges avuru.tenant on the trusted receiver is overwritten
//     by the key's project, and one without the bearer token is refused;
//  4. the hub being down does not stop attribution (stale grace).
package e2e

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func requireAIGatewayAttributionE2E(t *testing.T) {
	t.Helper()
	requireAIGatewayE2E(t)
	if os.Getenv("AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION") != "1" {
		t.Skip("set AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION=1 (make e2e-aigateway-attribution)")
	}
}

var aiCollectorURL = envOr("AVURUOBS_E2E_AI_COLLECTOR_URL", "http://localhost:4358")

func chExec(t *testing.T, query string) {
	t.Helper()
	resp, err := http.Post(chURL+"/?user=avuru&password=avuru", "text/plain", strings.NewReader(query))
	if err != nil {
		t.Fatalf("clickhouse exec: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		buf := make([]byte, 4096)
		n, _ := resp.Body.Read(buf)
		t.Fatalf("clickhouse exec %s: %s\n%s", resp.Status, query, buf[:n])
	}
}

// registerKey writes what plan 3's API will write: a workload and an ACTIVE
// key row whose UpstreamId is the Bifrost virtual key id.
func registerKey(t *testing.T, project, workloadID, keyID, upstreamID string) {
	t.Helper()
	chExec(t, fmt.Sprintf(`INSERT INTO otel.ai_workload (Id, Project, Name, Kind, Owner, Environment, CreatedBy)
VALUES ('%s', '%s', 'e2e-agent', 'agent', 'e2e', 'test', 'e2e')`, workloadID, project))
	chExec(t, fmt.Sprintf(`INSERT INTO otel.ai_gateway_key (Id, Project, WorkloadId, Name, UpstreamName, UpstreamId, Prefix, State, CreatedBy)
VALUES ('%s', '%s', '%s', 'e2e', 'avuru:%s:%s:%s', '%s', 'sk-bf-e2e', 'active', 'e2e')`,
		keyID, project, workloadID, project, workloadID, keyID, upstreamID))
}

func attributedCount(t *testing.T, vkID, tenant, workload string) int {
	t.Helper()
	return chCount(t, fmt.Sprintf(`SpanAttributes['virtual_key_id'] = '%s'
		AND ResourceAttributes['avuru.tenant'] = '%s'
		AND ResourceAttributes['avuru.ai.managed'] = 'true'
		AND SpanAttributes['avuru.ai.workload'] = '%s'`, vkID, tenant, workload))
}

func TestAIGatewayAttribution_KnownKeyLandsUnderItsProject(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	vk := createVK(t, vkSpec{Name: "attr-known"})
	registerKey(t, "payments", "wl-pay", "key-pay", vk.ID)

	if r := chat(t, vk.Value, "gpt-4o", "attributed call", false); r.Status != 200 {
		t.Fatalf("chat: %d %s", r.Status, r.Body)
	}
	poll(t, 45*time.Second, func() error {
		if n := attributedCount(t, vk.ID, "payments", "wl-pay"); n < 1 {
			return fmt.Errorf("no span attributed to payments/wl-pay yet")
		}
		return nil
	})
	// Nothing from this key under any other tenant.
	if n := chCount(t, fmt.Sprintf(`SpanAttributes['virtual_key_id'] = '%s' AND ResourceAttributes['avuru.tenant'] != 'payments'`, vk.ID)); n != 0 {
		t.Errorf("%d spans for the key landed outside payments", n)
	}
	if n := chCount(t, fmt.Sprintf(`SpanAttributes['virtual_key_id'] = '%s' AND SpanAttributes['avuru.ai.key'] != 'key-pay'`, vk.ID)); n != 0 {
		t.Errorf("%d spans carry the wrong avuru.ai.key", n)
	}
}

func TestAIGatewayAttribution_UnknownKeyIsDropped(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	known := createVK(t, vkSpec{Name: "attr-canary"})
	registerKey(t, "payments", "wl-canary", "key-canary", known.ID)
	unknown := createVK(t, vkSpec{Name: "attr-unknown"}) // never registered with the hub

	if r := chat(t, unknown.Value, "gpt-4o", "unknown key", false); r.Status != 200 {
		t.Fatalf("inference itself must work (the gateway does not know the hub): %d", r.Status)
	}
	// A canary AFTER the unknown call: once it has landed, the unknown span
	// has had every chance to land too.
	if r := chat(t, known.Value, "gpt-4o", "canary", false); r.Status != 200 {
		t.Fatalf("canary: %d", r.Status)
	}
	poll(t, 45*time.Second, func() error {
		if attributedCount(t, known.ID, "payments", "wl-canary") < 1 {
			return fmt.Errorf("canary not landed")
		}
		return nil
	})
	time.Sleep(3 * time.Second)
	if n := chCount(t, fmt.Sprintf(`SpanAttributes['virtual_key_id'] = '%s'`, unknown.ID)); n != 0 {
		t.Errorf("%d spans stored for a key the hub does not know — they must be dropped, not guessed", n)
	}
}

// otlpJSON builds a minimal OTLP/JSON trace export: one resource claiming
// avuru.tenant=<claimed>, one span carrying the given key id.
func otlpJSON(claimed, vkID, spanName string) string {
	return fmt.Sprintf(`{"resourceSpans":[{"resource":{"attributes":[
{"key":"service.name","value":{"stringValue":"forger"}},
{"key":"avuru.tenant","value":{"stringValue":"%s"}}]},
"scopeSpans":[{"scope":{"name":"e2e"},"spans":[{"traceId":"%s","spanId":"%s","name":"%s","kind":1,
"startTimeUnixNano":"%d","endTimeUnixNano":"%d",
"attributes":[{"key":"virtual_key_id","value":{"stringValue":"%s"}}]}]}]}]}`,
		claimed, strings.Repeat("ab", 16), strings.Repeat("cd", 8), spanName,
		time.Now().Add(-time.Second).UnixNano(), time.Now().UnixNano(), vkID)
}

func TestAIGatewayAttribution_ForgedTenantIsOverwrittenAndUnkeyedSenderRefused(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	vk := createVK(t, vkSpec{Name: "attr-forge"})
	registerKey(t, "payments", "wl-forge", "key-forge", vk.ID)

	// No bearer token → the receiver refuses before any processor runs.
	resp, err := http.Post(aiCollectorURL+"/v1/traces", "application/json", strings.NewReader(otlpJSON("attacker", vk.ID, "unkeyed")))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("unauthenticated export to the AI receiver → %d, want 401", resp.StatusCode)
	}

	// With the token but a forged tenant → stored under the key's project.
	req, _ := http.NewRequest(http.MethodPost, aiCollectorURL+"/v1/traces", strings.NewReader(otlpJSON("attacker", vk.ID, "forged-tenant")))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer e2e-aigateway-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("authenticated export → %d", resp.StatusCode)
	}
	poll(t, 45*time.Second, func() error {
		if chCount(t, fmt.Sprintf(`SpanName = 'forged-tenant' AND SpanAttributes['virtual_key_id'] = '%s' AND ResourceAttributes['avuru.tenant'] = 'payments'`, vk.ID)) < 1 {
			return fmt.Errorf("forged span not yet stored under payments")
		}
		return nil
	})
	if n := chCount(t, `SpanName = 'forged-tenant' AND ResourceAttributes['avuru.tenant'] = 'attacker'`); n != 0 {
		t.Errorf("%d spans stored under the claimed tenant", n)
	}
}

func TestAIGatewayAttribution_SurvivesHubOutage(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	vk := createVK(t, vkSpec{Name: "attr-hubdown"})
	registerKey(t, "payments", "wl-hubdown", "key-hubdown", vk.ID)
	// Warm the processor's cache with one attributed call.
	if r := chat(t, vk.Value, "gpt-4o", "warm", false); r.Status != 200 {
		t.Fatalf("warm: %d", r.Status)
	}
	poll(t, 45*time.Second, func() error {
		if attributedCount(t, vk.ID, "payments", "wl-hubdown") < 1 {
			return fmt.Errorf("warm span not landed")
		}
		return nil
	})

	composeAIGateway(t, "stop", "hub")
	t.Cleanup(func() { composeAIGateway(t, "start", "hub") })
	time.Sleep(3 * time.Second) // past cache_ttl (2s): the next resolve must fail over to stale
	if r := chat(t, vk.Value, "gpt-4o", "hub down", false); r.Status != 200 {
		t.Fatalf("inference with the hub down: %d", r.Status)
	}
	poll(t, 45*time.Second, func() error {
		if attributedCount(t, vk.ID, "payments", "wl-hubdown") < 2 {
			return fmt.Errorf("span emitted during the outage not attributed (stale grace)")
		}
		return nil
	})
}
```

- [ ] **Step 6: Run — and re-run plan 1's suite, which must be untouched by the new receiver**

Run: `make e2e-aigateway-attribution && make e2e-aigateway`
Expected: both PASS. The second confirms the qualification path (4318, no attribution) still behaves with the new collector config.

- [ ] **Step 7: Commit**

```bash
git add deploy/compose/gateway/config.aigateway-qual.yaml deploy/compose/aigateway/bifrost.config.attributed.json deploy/compose/docker-compose.aigateway-e2e.yaml Makefile e2e/aigateway_attribution_test.go
git commit -S -m "test(ai-gateway): attribution e2e — known key lands under its project, unknown dropped, forged tenant overwritten, hub outage tolerated"
```

---

### Task 9: CHANGELOG

**Files:**
- Modify: `CHANGELOG.md` (`## [Unreleased]`)

- [ ] **Step 1: Add the entry**

Under `## [Unreleased]`, add an `### Added` section above the existing `### Fixed`:

```markdown
### Added

- **AI gateway — deployment and collection (part 1 of 3).** An optional
  Bifrost instance (`aiGateway.enabled`, off by default, pinned by digest) now
  ships with the chart as one replica with its own persistent embedded store —
  no additional database. Its spans reach the collector on a dedicated,
  bearer-authenticated receiver and are attributed by a new processor to the
  project and workload the **gateway-validated key** belongs to, resolved
  through the hub: mixed batches are split per project, the caller's own
  tenant label is overwritten, and a span no project can own is dropped and
  counted (`avuru_ai_attribution_dropped_total`) rather than stored under a
  guess. The `ai` module gains its first tables (`ai_workload`,
  `ai_gateway_key`, migration 0025). Content persistence is off at both of
  the gateway's controls and the collector's redaction runs on top; the
  chart's Ingress never routes to the gateway. An install that leaves the flag
  off renders byte-identically. Registration, keys and policies follow in the
  next part. See `design/2026-09-22-ai-gateway.md`.
```

- [ ] **Step 2: Commit**

```bash
git add CHANGELOG.md
git commit -S -m "docs(changelog): AI gateway deployment and collection"
```

---

## Self-review

- **Spec coverage.** Feature flag inside `ai` (Task 6 values/guards); first ai-owned schema (Task 4); one replica, Recreate, digest, PVC, in-cluster Service, Ingress never routes (Tasks 6–7 + assertions); provider secrets by reference, admin creds in a chart Secret only the hub will mount (Task 6); content off at both controls + our redaction (Task 6 Secret, Task 7 pipeline order + assertion); authenticated internal receiver (Task 7); processor before batch, immutable mapping, split mixed batches, ignore caller tenant, drop unmapped with a visible counter (Tasks 2, 7, 8); stale grace + revoked keys still attribute (Tasks 1, 4, 5, 8); gateway-disabled upgrades unchanged (Task 7 "off by default" assertion); CHANGELOG (Task 9). Hub env for the admin credentials is plan 3's (the hub does not talk to Bifrost yet).
- **Placeholders.** `BIFROST_DIGEST` in Task 6 step 1 is filled from plan 1's runbook in the same step. The `avuru.ai.*` attributes are stamped at two levels (resource: tenant + managed; span: workload + key) — a clarification of the spec's list, stated in Task 2 and matched by Task 8's queries.
- **Type consistency.** `owner{Project, Workload, Key}` and the reason constants (Task 1) are used verbatim in Task 2; the wire shape `{"ids"}` / `{"keys":{id:{project,workload,key}}}` matches Task 5's DTOs; `AIGatewayKeyOwner{Project, Workload, Key}` and the three store methods (Task 4) are what Task 5 calls; helper names `avuruobs.aiGatewayEnabled` / `aiGatewaySecretName` / `aiGatewayImage` / `hubAIResolveUrl` (Task 6) are what Task 7 includes; env names `AVURUOBS_AI_GATEWAY_INGEST_TOKEN` and `AVURUOBS_INGEST_INTERNAL_TOKEN` match between chart, compose and processor config; ports 4337/4338 match manifest, Dockerfile, chart and compose; plan 1's helper names are reused unchanged in Task 8.
