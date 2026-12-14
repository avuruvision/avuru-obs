# AI Gateway — Plan 3: Registration and Governance

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let a project administrator register applications, agents and runners, issue and revoke per-workload gateway keys, and set the model allowlist, monthly budget and rate limits the gateway enforces — from the hub API and the AI screen — with two projects unable to see or touch each other's workloads.

**Architecture:** `hub/internal/aigateway` defines the `Adapter` the hub manages through and its first implementation, a Bifrost client over `/api/governance/virtual-keys` authenticated with the chart-generated admin credentials. Project-scoped routes under `/api/v1/ai` (gated on the `ai` module **and** a configured adapter) store workloads and key metadata in the plan-2 tables; key creation is two-phase (`pending` row → upstream create → `active`) with a reconcile against `ListKeys` before every create, so an interrupted operation is repaired rather than retried blind. Upstream failures surface as HTTP 502 with the gateway's own message. The AI screen gains Workloads and Access & budgets tabs when `capabilities.aiGateway` is true.

**Tech Stack:** Go 1.26 stdlib (hub), `storagetest.Fake`, httptest fakes for Bifrost; Next.js static export, TanStack Query, daisyUI; Playwright route stubs; Helm; compose e2e.

**Spec:** `design/2026-09-22-ai-gateway.md` — "Registration and governance", the route table, and the acceptance items on isolation, revocation and budgets. Prerequisites: plans 1 and 2 merged; `docs/runbooks/ai-gateway-qualification.md` records the virtual-key create response shape, the budget field name, the usage read-back path and the admin-auth mechanism (rows 22 and "Recorded shapes").

## Global Constraints

- Routes under `/api/v1/ai` are gated on `modules.AI` **and** a non-nil `Config.AIGateway`; without both they are 404 and `capabilities.aiGateway` is false.
- "Project Admin" = `a.project(r, auth.RoleAdmin)`: a grant on **that** project, never `securedAdmin`. Reads are Viewer. A forged `X-Avuru-Tenant` is refused by the same check every route uses.
- The raw key is returned **once** (create and rotate responses); the hub stores prefix + upstream id, never the secret, never a provider secret.
- A key's project and workload are immutable; revocation keeps the row (`revoked`) for attribution.
- Upstream failures are reported (502 + the gateway's message), never hidden; a pending row left by a failed create is reconciled on the next create, never re-minted.
- Gateway state is authoritative for enforcement; the hub reads usage from it and labels it "gateway-accounted".
- UI: invoke the `frontend-design` skill before writing the tabs; run the UX checklist (spacing, longest content, contrast, focus/keyboard, touch targets, phone width) and look at the rendered result.
- Build the UI after adding a Playwright spec (the static-export typecheck covers `ui/e2e`). Node from `~/.nvm/versions/node/v22.23.2/bin`.
- Signed commits; no `Co-Authored-By` trailers.

---

## File Structure

| Path | Responsibility |
|---|---|
| `hub/internal/aigateway/adapter.go` | `Adapter` interface, `Status`, `Policy`, `CreateKeyRequest`, `CreatedKey`, `UpstreamKey`, `Usage`, `ErrUnavailable`, `ErrNotFound`, `*UpstreamError` |
| `hub/internal/aigateway/fake.go` | In-memory `Fake` adapter for handler tests |
| `hub/internal/aigateway/bifrost.go`, `bifrost_test.go` | Bifrost client over the governance API |
| `hub/internal/storage/store.go`, `clickhouse/aigateway.go`, `clickhouse/aigateway_integration_test.go`, `storagetest/fake.go` | `ListAIWorkloads`, `GetAIWorkload`, `DeleteAIWorkload`, `ListAIGatewayKeys`, `GetAIGatewayKey` |
| `hub/internal/api/ai_gateway.go` | Status route, error mapping, id/name helpers |
| `hub/internal/api/ai_workloads.go`, `ai_workloads_test.go` | Workload CRUD |
| `hub/internal/api/ai_gateway_keys.go`, `ai_gateway_keys_test.go` | Keys: list, create (two-phase + reconcile), revoke, rotate |
| `hub/internal/api/ai_gateway_policy.go`, `ai_gateway_policy_test.go` | Policy get/put, usage |
| `hub/internal/api/capabilities.go`, `capabilities_test.go`, `router.go` | `aiGateway` capability, route registration, `Config.AIGateway`, `Config.AIGatewayInferenceURL` |
| `hub/cmd/hub/aigateway.go`, `main.go` | Env wiring (`AVURUOBS_AI_GATEWAY_URL`, `…_ADMIN_USERNAME`, `…_ADMIN_PASSWORD`, `…_INFERENCE_URL`, `…_PROVIDERS`) |
| `deploy/helm/avuruobs/templates/_helpers.tpl`, `hub-deploy.yaml`, `deploy/helm/template-test.sh` | Hub env from the AI-gateway Secret |
| `deploy/compose/docker-compose.aigateway-e2e.yaml`, `deploy/compose/aigateway/bifrost.config.attributed.json`, `Makefile`, `e2e/aigateway_governance_test.go` | Governance e2e through the hub API |
| `ui/src/lib/api-types.ts`, `ui/src/lib/query-keys.ts`, `ui/src/hooks/use-capabilities.ts`, `ui/src/hooks/use-ai-gateway.ts` | Types, keys, `useAIGateway()`, data hooks |
| `ui/src/components/ai/ai-screen.tsx`, `ai-usage-view.tsx`, `ai-workloads-tab.tsx`, `ai-access-tab.tsx`, `ai-key-panel.tsx`, `ai-policy-form.tsx` | Tabs and the two management views |
| `ui/e2e/ai-gateway.spec.ts` | Route-stubbed Playwright spec |
| `CHANGELOG.md` | Unreleased entry |

---

### Task 1: The adapter contract, the fake, and the Bifrost client

**Files:**
- Create: `hub/internal/aigateway/adapter.go`
- Create: `hub/internal/aigateway/fake.go`
- Create: `hub/internal/aigateway/bifrost.go`
- Test: `hub/internal/aigateway/bifrost_test.go`

**Interfaces:**
- Produces (package `aigateway`):
  ```go
  type Status struct { Kind string; Reachable bool; Version string; Message string }
  type Policy struct { AllowedModels []string; MonthlyBudgetUSD *float64; RequestsPerMinute *int; TokensPerMinute *int }
  type CreateKeyRequest struct { Name string; ExpiresAt *time.Time; Policy Policy }
  type CreatedKey struct { UpstreamID string; Secret string }
  type UpstreamKey struct { UpstreamID string; Name string; Active bool }
  type Usage struct { SpentUSD float64; BudgetUSD *float64 }
  var ErrUnavailable, ErrNotFound error
  type UpstreamError struct { Status int; Body string }
  type Adapter interface { Kind() string; Status(ctx) (Status, error); CreateKey(ctx, CreateKeyRequest) (CreatedKey, error); RevokeKey(ctx, upstreamID string) error; ListKeys(ctx) ([]UpstreamKey, error); GetPolicy(ctx, upstreamID string) (Policy, error); SetPolicy(ctx, upstreamID string, p Policy) error; Usage(ctx, upstreamID string) (Usage, error) }
  func NewBifrost(baseURL, username, password string, providers []string) *Bifrost
  type Fake struct { … }  // NewFake() *Fake
  ```

- [ ] **Step 1: Contract and fake**

`hub/internal/aigateway/adapter.go`:

```go
// Package aigateway is the seam between the hub and the AI gateway it manages
// (design/2026-09-22-ai-gateway.md). The hub stores workloads and key
// METADATA; the gateway holds the keys, the policies and the spend, and is
// authoritative for enforcement. Bifrost is the first Adapter.
package aigateway

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Status is what GET /api/v1/ai/gateway reports.
type Status struct {
	Kind      string
	Reachable bool
	Version   string
	Message   string
}

// Policy is the governance a key is held to. nil pointers mean "no limit".
type Policy struct {
	AllowedModels     []string
	MonthlyBudgetUSD  *float64
	RequestsPerMinute *int
	TokensPerMinute   *int
}

type CreateKeyRequest struct {
	Name      string
	ExpiresAt *time.Time
	Policy    Policy
}

// CreatedKey is the ONE time the secret exists in the hub's memory.
type CreatedKey struct {
	UpstreamID string
	Secret     string
}

type UpstreamKey struct {
	UpstreamID string
	Name       string
	Active     bool
}

// Usage is gateway-accounted spend: the gateway's own number, not an estimate.
type Usage struct {
	SpentUSD  float64
	BudgetUSD *float64
}

var (
	// ErrUnavailable: the gateway could not be reached at all.
	ErrUnavailable = errors.New("ai gateway unreachable")
	// ErrNotFound: the gateway does not know this key id.
	ErrNotFound = errors.New("ai gateway key not found")
)

// UpstreamError is a non-2xx answer from the gateway, carried verbatim so the
// screen can show what the gateway said.
type UpstreamError struct {
	Status int
	Body   string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("ai gateway answered %d: %s", e.Status, e.Body)
}

// Adapter is what the hub manages a gateway through.
type Adapter interface {
	Kind() string
	Status(ctx context.Context) (Status, error)
	CreateKey(ctx context.Context, req CreateKeyRequest) (CreatedKey, error)
	RevokeKey(ctx context.Context, upstreamID string) error
	ListKeys(ctx context.Context) ([]UpstreamKey, error)
	GetPolicy(ctx context.Context, upstreamID string) (Policy, error)
	SetPolicy(ctx context.Context, upstreamID string, p Policy) error
	Usage(ctx context.Context, upstreamID string) (Usage, error)
}
```

`hub/internal/aigateway/fake.go`:

```go
package aigateway

import (
	"context"
	"fmt"
	"sync"
)

// FakeKey is one key the Fake holds.
type FakeKey struct {
	ID     string
	Name   string
	Secret string
	Active bool
	Policy Policy
	Usage  Usage
}

// Fake is an in-memory Adapter for handler tests. Err, when set, is returned
// by every call — the "gateway down" case. Calls records method names.
type Fake struct {
	mu    sync.Mutex
	Keys  map[string]*FakeKey
	Err   error
	Calls []string
	next  int
}

func NewFake() *Fake { return &Fake{Keys: map[string]*FakeKey{}} }

func (f *Fake) record(name string) error {
	f.Calls = append(f.Calls, name)
	return f.Err
}

func (f *Fake) Kind() string { return "fake" }

func (f *Fake) Status(context.Context) (Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Status"); err != nil {
		return Status{Kind: "fake", Reachable: false, Message: err.Error()}, err
	}
	return Status{Kind: "fake", Reachable: true, Version: "test"}, nil
}

func (f *Fake) CreateKey(_ context.Context, req CreateKeyRequest) (CreatedKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("CreateKey"); err != nil {
		return CreatedKey{}, err
	}
	f.next++
	id := fmt.Sprintf("vk-%d", f.next)
	secret := fmt.Sprintf("sk-bf-fake-%d-%s", f.next, req.Name)
	f.Keys[id] = &FakeKey{ID: id, Name: req.Name, Secret: secret, Active: true, Policy: req.Policy}
	return CreatedKey{UpstreamID: id, Secret: secret}, nil
}

func (f *Fake) RevokeKey(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("RevokeKey"); err != nil {
		return err
	}
	k, ok := f.Keys[id]
	if !ok {
		return ErrNotFound
	}
	k.Active = false
	return nil
}

func (f *Fake) ListKeys(context.Context) ([]UpstreamKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("ListKeys"); err != nil {
		return nil, err
	}
	out := make([]UpstreamKey, 0, len(f.Keys))
	for _, k := range f.Keys {
		out = append(out, UpstreamKey{UpstreamID: k.ID, Name: k.Name, Active: k.Active})
	}
	return out, nil
}

func (f *Fake) GetPolicy(_ context.Context, id string) (Policy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("GetPolicy"); err != nil {
		return Policy{}, err
	}
	k, ok := f.Keys[id]
	if !ok {
		return Policy{}, ErrNotFound
	}
	return k.Policy, nil
}

func (f *Fake) SetPolicy(_ context.Context, id string, p Policy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("SetPolicy"); err != nil {
		return err
	}
	k, ok := f.Keys[id]
	if !ok {
		return ErrNotFound
	}
	k.Policy = p
	return nil
}

func (f *Fake) Usage(_ context.Context, id string) (Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Usage"); err != nil {
		return Usage{}, err
	}
	k, ok := f.Keys[id]
	if !ok {
		return Usage{}, ErrNotFound
	}
	return k.Usage, nil
}

// Seed adds a key that exists upstream (for reconcile tests).
func (f *Fake) Seed(id, name string, active bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Keys[id] = &FakeKey{ID: id, Name: name, Secret: "sk-bf-seeded-" + id, Active: active}
}
```

- [ ] **Step 2: Write the failing Bifrost client test**

`hub/internal/aigateway/bifrost_test.go`:

```go
package aigateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// bifrostFake mimics the governance API with the shapes plan 1 recorded
// (docs/runbooks/ai-gateway-qualification.md, "Recorded shapes"). Update the
// bodies here in the same commit as the client if the runbook differs.
func bifrostFake(t *testing.T) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var creates []map[string]any
	keys := map[string]map[string]any{}
	mux := http.NewServeMux()
	auth := func(r *http.Request) bool {
		u, p, ok := r.BasicAuth()
		return ok && u == "avuru" && p == "pw"
	}
	mux.HandleFunc("POST /api/governance/virtual-keys", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			w.WriteHeader(401)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		creates = append(creates, body)
		id := "vk-" + body["name"].(string)
		keys[id] = map[string]any{"id": id, "name": body["name"], "value": "sk-bf-" + id, "is_active": true,
			"budget": map[string]any{"max_limit": 5.0, "current_usage": 1.25, "reset_duration": "1M"}}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]any{"virtual_key": keys[id]})
	})
	mux.HandleFunc("GET /api/governance/virtual-keys", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			w.WriteHeader(401)
			return
		}
		list := []map[string]any{}
		for _, k := range keys {
			list = append(list, k)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"virtual_keys": list})
	})
	mux.HandleFunc("GET /api/governance/virtual-keys/{id}", func(w http.ResponseWriter, r *http.Request) {
		k, ok := keys[r.PathValue("id")]
		if !ok {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"virtual_key": k})
	})
	mux.HandleFunc("PUT /api/governance/virtual-keys/{id}", func(w http.ResponseWriter, r *http.Request) {
		k, ok := keys[r.PathValue("id")]
		if !ok {
			w.WriteHeader(404)
			return
		}
		var patch map[string]any
		_ = json.NewDecoder(r.Body).Decode(&patch)
		for f, v := range patch {
			k[f] = v
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"virtual_key": k})
	})
	mux.HandleFunc("GET /boom", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	return httptest.NewServer(mux), &creates
}

func TestBifrostCreateKeyMapsPolicy(t *testing.T) {
	srv, creates := bifrostFake(t)
	defer srv.Close()
	b := NewBifrost(srv.URL, "avuru", "pw", []string{"openai", "anthropic"})
	budget := 5.0
	rpm := 60
	exp := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	got, err := b.CreateKey(context.Background(), CreateKeyRequest{
		Name: "avuru:payments:wl:k1", ExpiresAt: &exp,
		Policy: Policy{AllowedModels: []string{"gpt-4o-mini"}, MonthlyBudgetUSD: &budget, RequestsPerMinute: &rpm},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.UpstreamID != "vk-avuru:payments:wl:k1" || !strings.HasPrefix(got.Secret, "sk-bf-") {
		t.Fatalf("created = %+v", got)
	}
	body := (*creates)[0]
	pcs := body["provider_configs"].([]any)
	if len(pcs) != 2 || pcs[0].(map[string]any)["allowed_models"].([]any)[0] != "gpt-4o-mini" {
		t.Errorf("provider_configs = %v", pcs)
	}
	if body["budget"].(map[string]any)["max_limit"] != 5.0 || body["budget"].(map[string]any)["reset_duration"] != "1M" {
		t.Errorf("budget = %v", body["budget"])
	}
	if body["rate_limit"].(map[string]any)["request_max_limit"] != 60.0 {
		t.Errorf("rate_limit = %v", body["rate_limit"])
	}
	if body["expires_at"] != "2026-12-31T00:00:00Z" {
		t.Errorf("expires_at = %v", body["expires_at"])
	}
	if _, ok := body["allow_all_providers"]; ok {
		t.Errorf("allow_all_providers must be absent when models are listed")
	}
}

func TestBifrostCreateKeyNoAllowlistAllowsAllProviders(t *testing.T) {
	srv, creates := bifrostFake(t)
	defer srv.Close()
	b := NewBifrost(srv.URL, "avuru", "pw", []string{"openai"})
	if _, err := b.CreateKey(context.Background(), CreateKeyRequest{Name: "open"}); err != nil {
		t.Fatal(err)
	}
	body := (*creates)[0]
	if body["allow_all_providers"] != true || body["provider_configs"] != nil {
		t.Errorf("body = %v", body)
	}
}

func TestBifrostListGetUsageRevoke(t *testing.T) {
	srv, _ := bifrostFake(t)
	defer srv.Close()
	b := NewBifrost(srv.URL, "avuru", "pw", []string{"openai"})
	ctx := context.Background()
	c, _ := b.CreateKey(ctx, CreateKeyRequest{Name: "k"})

	list, err := b.ListKeys(ctx)
	if err != nil || len(list) != 1 || list[0].UpstreamID != c.UpstreamID || !list[0].Active {
		t.Fatalf("list = %+v err %v", list, err)
	}
	u, err := b.Usage(ctx, c.UpstreamID)
	if err != nil || u.SpentUSD != 1.25 || u.BudgetUSD == nil || *u.BudgetUSD != 5 {
		t.Fatalf("usage = %+v err %v", u, err)
	}
	if err := b.RevokeKey(ctx, c.UpstreamID); err != nil {
		t.Fatal(err)
	}
	list, _ = b.ListKeys(ctx)
	if list[0].Active {
		t.Error("revoke must set is_active=false")
	}
	if _, err := b.Usage(ctx, "vk-nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id → %v, want ErrNotFound", err)
	}
}

func TestBifrostErrorsAreTyped(t *testing.T) {
	srv, _ := bifrostFake(t)
	defer srv.Close()
	wrongPw := NewBifrost(srv.URL, "avuru", "nope", nil)
	var ue *UpstreamError
	if _, err := wrongPw.ListKeys(context.Background()); !errors.As(err, &ue) || ue.Status != 401 {
		t.Errorf("401 → %v, want *UpstreamError{401}", err)
	}
	down := NewBifrost("http://127.0.0.1:1", "avuru", "pw", nil)
	if _, err := down.ListKeys(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("refused connection → %v, want ErrUnavailable", err)
	}
	st, err := down.Status(context.Background())
	if err == nil || st.Reachable {
		t.Errorf("status on a dead gateway = %+v, %v", st, err)
	}
}
```

- [ ] **Step 3: Run to verify it fails**

Run: `cd hub && go test ./internal/aigateway/`
Expected: `NewBifrost` undefined.

- [ ] **Step 4: The client**

`hub/internal/aigateway/bifrost.go`:

```go
package aigateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Bifrost manages keys through Bifrost's governance API
// (/api/governance/virtual-keys). Field names below are the ones plan 1's
// qualification recorded; a rename upstream is a qualification change.
type Bifrost struct {
	base      string
	username  string
	password  string
	providers []string
	client    *http.Client
}

// NewBifrost points at the in-cluster Service. providers is the list the chart
// configured (aiGateway.providers keys); a model allowlist is expressed per
// provider, so this is what an allowlist fans out over.
func NewBifrost(baseURL, username, password string, providers []string) *Bifrost {
	return &Bifrost{
		base: strings.TrimSuffix(baseURL, "/"), username: username, password: password,
		providers: providers, client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (b *Bifrost) Kind() string { return "bifrost" }

// Providers configured on the gateway (for the handler's allowlist validation).
func (b *Bifrost) Providers() []string { return b.providers }

// --- wire shapes ------------------------------------------------------------

type vkProviderConfig struct {
	Provider      string   `json:"provider"`
	AllowedModels []string `json:"allowed_models,omitempty"`
	Weight        float64  `json:"weight,omitempty"`
}

type vkBudget struct {
	MaxLimit      float64 `json:"max_limit"`
	ResetDuration string  `json:"reset_duration"`
	CurrentUsage  float64 `json:"current_usage,omitempty"`
}

type vkRateLimit struct {
	RequestMaxLimit      *int   `json:"request_max_limit,omitempty"`
	RequestResetDuration string `json:"request_reset_duration,omitempty"`
	TokenMaxLimit        *int   `json:"token_max_limit,omitempty"`
	TokenResetDuration   string `json:"token_reset_duration,omitempty"`
}

type vkBody struct {
	Name              string             `json:"name,omitempty"`
	AllowAllProviders *bool              `json:"allow_all_providers,omitempty"`
	ProviderConfigs   []vkProviderConfig `json:"provider_configs,omitempty"`
	Budget            *vkBudget          `json:"budget,omitempty"`
	RateLimit         *vkRateLimit       `json:"rate_limit,omitempty"`
	IsActive          *bool              `json:"is_active,omitempty"`
	ExpiresAt         string             `json:"expires_at,omitempty"`
}

type vkObject struct {
	ID              string             `json:"id"`
	Name            string             `json:"name"`
	Value           string             `json:"value"`
	IsActive        bool               `json:"is_active"`
	AllowAll        bool               `json:"allow_all_providers"`
	ProviderConfigs []vkProviderConfig `json:"provider_configs"`
	Budget          *vkBudget          `json:"budget"`
	RateLimit       *vkRateLimit       `json:"rate_limit"`
}

func (b *Bifrost) policyToBody(p Policy) vkBody {
	body := vkBody{}
	if len(p.AllowedModels) == 0 {
		t := true
		body.AllowAllProviders = &t
	} else {
		for _, prov := range b.providers {
			body.ProviderConfigs = append(body.ProviderConfigs, vkProviderConfig{Provider: prov, AllowedModels: p.AllowedModels, Weight: 1})
		}
	}
	if p.MonthlyBudgetUSD != nil {
		body.Budget = &vkBudget{MaxLimit: *p.MonthlyBudgetUSD, ResetDuration: "1M"}
	}
	if p.RequestsPerMinute != nil || p.TokensPerMinute != nil {
		rl := &vkRateLimit{}
		if p.RequestsPerMinute != nil {
			rl.RequestMaxLimit, rl.RequestResetDuration = p.RequestsPerMinute, "1m"
		}
		if p.TokensPerMinute != nil {
			rl.TokenMaxLimit, rl.TokenResetDuration = p.TokensPerMinute, "1m"
		}
		body.RateLimit = rl
	}
	return body
}

func policyFromObject(o vkObject) Policy {
	p := Policy{}
	if !o.AllowAll {
		seen := map[string]bool{}
		for _, pc := range o.ProviderConfigs {
			for _, m := range pc.AllowedModels {
				if !seen[m] {
					seen[m] = true
					p.AllowedModels = append(p.AllowedModels, m)
				}
			}
		}
	}
	if o.Budget != nil {
		v := o.Budget.MaxLimit
		p.MonthlyBudgetUSD = &v
	}
	if o.RateLimit != nil {
		p.RequestsPerMinute = o.RateLimit.RequestMaxLimit
		p.TokensPerMinute = o.RateLimit.TokenMaxLimit
	}
	return p
}

// --- HTTP ---------------------------------------------------------------------

func (b *Bifrost) do(ctx context.Context, method, path string, in any) ([]byte, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// Admin authentication: the mechanism plan 1 recorded (row 22). Basic is
	// what the docs describe; if the runbook says Bearer, replace this line.
	if b.username != "" {
		req.SetBasicAuth(b.username, b.password)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode/100 != 2:
		return nil, &UpstreamError{Status: resp.StatusCode, Body: strings.TrimSpace(string(raw))}
	}
	return raw, nil
}

// decodeVK accepts the object at the top level or under "virtual_key".
func decodeVK(raw []byte) (vkObject, error) {
	var wrapped struct {
		VK *vkObject `json:"virtual_key"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.VK != nil && wrapped.VK.ID != "" {
		return *wrapped.VK, nil
	}
	var o vkObject
	if err := json.Unmarshal(raw, &o); err != nil || o.ID == "" {
		return vkObject{}, fmt.Errorf("ai gateway: unrecognised virtual key response: %s", raw)
	}
	return o, nil
}

func (b *Bifrost) Status(ctx context.Context) (Status, error) {
	_, err := b.do(ctx, http.MethodGet, "/api/governance/virtual-keys", nil)
	if err != nil {
		return Status{Kind: "bifrost", Reachable: false, Message: err.Error()}, err
	}
	return Status{Kind: "bifrost", Reachable: true}, nil
}

func (b *Bifrost) CreateKey(ctx context.Context, req CreateKeyRequest) (CreatedKey, error) {
	body := b.policyToBody(req.Policy)
	body.Name = req.Name
	if req.ExpiresAt != nil {
		body.ExpiresAt = req.ExpiresAt.UTC().Format(time.RFC3339)
	}
	raw, err := b.do(ctx, http.MethodPost, "/api/governance/virtual-keys", body)
	if err != nil {
		return CreatedKey{}, err
	}
	o, err := decodeVK(raw)
	if err != nil {
		return CreatedKey{}, err
	}
	if o.Value == "" {
		return CreatedKey{}, errors.New("ai gateway: create response carried no key value")
	}
	return CreatedKey{UpstreamID: o.ID, Secret: o.Value}, nil
}

func (b *Bifrost) RevokeKey(ctx context.Context, id string) error {
	f := false
	_, err := b.do(ctx, http.MethodPut, "/api/governance/virtual-keys/"+url.PathEscape(id), vkBody{IsActive: &f})
	return err
}

func (b *Bifrost) ListKeys(ctx context.Context) ([]UpstreamKey, error) {
	raw, err := b.do(ctx, http.MethodGet, "/api/governance/virtual-keys", nil)
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Keys []vkObject `json:"virtual_keys"`
	}
	var list []vkObject
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Keys != nil {
		list = wrapped.Keys
	} else if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("ai gateway: unrecognised list response: %s", raw)
	}
	out := make([]UpstreamKey, 0, len(list))
	for _, o := range list {
		out = append(out, UpstreamKey{UpstreamID: o.ID, Name: o.Name, Active: o.IsActive})
	}
	return out, nil
}

func (b *Bifrost) get(ctx context.Context, id string) (vkObject, error) {
	raw, err := b.do(ctx, http.MethodGet, "/api/governance/virtual-keys/"+url.PathEscape(id), nil)
	if err != nil {
		return vkObject{}, err
	}
	return decodeVK(raw)
}

func (b *Bifrost) GetPolicy(ctx context.Context, id string) (Policy, error) {
	o, err := b.get(ctx, id)
	if err != nil {
		return Policy{}, err
	}
	return policyFromObject(o), nil
}

func (b *Bifrost) SetPolicy(ctx context.Context, id string, p Policy) error {
	_, err := b.do(ctx, http.MethodPut, "/api/governance/virtual-keys/"+url.PathEscape(id), b.policyToBody(p))
	return err
}

func (b *Bifrost) Usage(ctx context.Context, id string) (Usage, error) {
	o, err := b.get(ctx, id)
	if err != nil {
		return Usage{}, err
	}
	u := Usage{}
	if o.Budget != nil {
		u.SpentUSD = o.Budget.CurrentUsage
		max := o.Budget.MaxLimit
		u.BudgetUSD = &max
	}
	return u, nil
}
```

- [ ] **Step 5: Run and commit**

Run: `cd hub && go vet ./internal/aigateway/ && go test ./internal/aigateway/`
Expected: PASS (4 tests).

```bash
git add hub/internal/aigateway
git commit -S -m "feat(hub): aigateway adapter contract, in-memory fake and Bifrost governance client"
```

---

### Task 2: Storage — the remaining workload and key reads

**Files:**
- Modify: `hub/internal/storage/store.go`
- Modify: `hub/internal/storage/clickhouse/aigateway.go`
- Modify: `hub/internal/storage/clickhouse/aigateway_integration_test.go`
- Modify: `hub/internal/storage/storagetest/fake.go`

**Interfaces:**
- Produces:
  ```go
  ListAIWorkloads(ctx, tenants []string) ([]AIWorkload, error)            // live only, ordered by Project, Name
  GetAIWorkload(ctx, project, id string) (AIWorkload, error)               // ErrNotFound when absent or deleted
  DeleteAIWorkload(ctx, project, id string) error                          // tombstone; ErrNotFound when absent
  ListAIGatewayKeys(ctx, project, workloadID string) ([]AIGatewayKey, error) // every state, newest first
  GetAIGatewayKey(ctx, project, id string) (AIGatewayKey, error)           // any state; ErrNotFound when absent
  ```

- [ ] **Step 1: Interface**

Append to the AI-gateway block of the `Store` interface (after `ResolveAIGatewayKeys`):

```go
	ListAIWorkloads(ctx context.Context, tenants []string) ([]AIWorkload, error)
	GetAIWorkload(ctx context.Context, project, id string) (AIWorkload, error)
	DeleteAIWorkload(ctx context.Context, project, id string) error
	ListAIGatewayKeys(ctx context.Context, project, workloadID string) ([]AIGatewayKey, error)
	GetAIGatewayKey(ctx context.Context, project, id string) (AIGatewayKey, error)
```

- [ ] **Step 2: Failing integration test**

Append to `aigateway_integration_test.go`:

```go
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
	list, err := s.ListAIWorkloads(ctx, []string{"payments"})
	if err != nil || len(list) != 2 || list[0].Name != "agent" || list[1].Name != "checkout" {
		t.Fatalf("payments workloads = %+v (err %v)", list, err)
	}
	list, _ = s.ListAIWorkloads(ctx, []string{"payments", "staging"})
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
	keys, err := s.ListAIGatewayKeys(ctx, "payments", "w1")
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
	if list, _ := s.ListAIWorkloads(ctx, []string{"payments"}); len(list) != 1 {
		t.Fatalf("after delete: %d workloads, want 1", len(list))
	}
}
```

Add `"errors"` to the test file's imports.

Run: `cd hub && TESTCONTAINERS_RYUK_DISABLED=true go test -tags integration -run TestAIWorkloadsAndKeysCRUD ./internal/storage/clickhouse/`
Expected: compile failure — methods missing.

- [ ] **Step 3: ClickHouse implementation**

Append to `hub/internal/storage/clickhouse/aigateway.go`:

```go
const aiWorkloadCols = `Id, Project, Name, Kind, Owner, Environment, CreatedBy, CreatedAt, UpdatedAt`

func scanAIWorkload(rows interface{ Scan(...any) error }) (storage.AIWorkload, error) {
	var w storage.AIWorkload
	err := rows.Scan(&w.ID, &w.Project, &w.Name, &w.Kind, &w.Owner, &w.Environment, &w.CreatedBy, &w.CreatedAt, &w.UpdatedAt)
	return w, err
}

// ListAIWorkloads returns live workloads for the tenant set, ordered for a
// stable screen. FINAL collapses each (Project, Id) to its newest row; the
// tables are bounded by what admins registered, so FINAL is cheap.
func (s *Store) ListAIWorkloads(ctx context.Context, tenants []string) ([]storage.AIWorkload, error) {
	if err := requireTenants(tenants); err != nil {
		return nil, err
	}
	rows, err := s.conn.Query(ctx, `
SELECT `+aiWorkloadCols+` FROM ai_workload FINAL
WHERE Project IN (?) AND Deleted = 0
ORDER BY Project, Name, Id`, tenants)
	if err != nil {
		return nil, fmt.Errorf("list ai workloads: %w", err)
	}
	defer rows.Close()
	var out []storage.AIWorkload
	for rows.Next() {
		w, err := scanAIWorkload(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ai workload: %w", err)
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) GetAIWorkload(ctx context.Context, project, id string) (storage.AIWorkload, error) {
	w, err := scanAIWorkload(s.conn.QueryRow(ctx, `
SELECT `+aiWorkloadCols+` FROM ai_workload FINAL
WHERE Project = ? AND Id = ? AND Deleted = 0`, project, id))
	if errors.Is(err, sql.ErrNoRows) {
		return storage.AIWorkload{}, storage.ErrNotFound
	}
	if err != nil {
		return storage.AIWorkload{}, fmt.Errorf("get ai workload: %w", err)
	}
	return w, nil
}

// DeleteAIWorkload tombstones (Deleted=1, newer UpdatedAt). Project-scoped so
// one project's admin URL cannot delete another's workload by id.
func (s *Store) DeleteAIWorkload(ctx context.Context, project, id string) error {
	w, err := s.GetAIWorkload(ctx, project, id)
	if err != nil {
		return err
	}
	err = s.conn.Exec(ctx, `
INSERT INTO ai_workload (Id, Project, Name, Kind, Owner, Environment, CreatedBy, Deleted, CreatedAt, UpdatedAt)
VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, now64(3))`,
		w.ID, w.Project, w.Name, w.Kind, w.Owner, w.Environment, w.CreatedBy, w.CreatedAt)
	if err != nil {
		return fmt.Errorf("delete ai workload: %w", err)
	}
	return nil
}

const aiKeyCols = `Id, Project, WorkloadId, Name, UpstreamName, UpstreamId, Prefix, State, ExpiresAt, CreatedBy, CreatedAt, UpdatedAt`

func scanAIKey(rows interface{ Scan(...any) error }) (storage.AIGatewayKey, error) {
	var k storage.AIGatewayKey
	err := rows.Scan(&k.ID, &k.Project, &k.WorkloadID, &k.Name, &k.UpstreamName, &k.UpstreamID, &k.Prefix, &k.State, &k.ExpiresAt, &k.CreatedBy, &k.CreatedAt, &k.UpdatedAt)
	return k, err
}

// ListAIGatewayKeys returns every key of a workload in every state, newest
// first. The API layer hides pending rows from viewers; the reconcile needs them.
func (s *Store) ListAIGatewayKeys(ctx context.Context, project, workloadID string) ([]storage.AIGatewayKey, error) {
	rows, err := s.conn.Query(ctx, `
SELECT `+aiKeyCols+` FROM ai_gateway_key FINAL
WHERE Project = ? AND WorkloadId = ?
ORDER BY CreatedAt DESC, Id`, project, workloadID)
	if err != nil {
		return nil, fmt.Errorf("list ai gateway keys: %w", err)
	}
	defer rows.Close()
	var out []storage.AIGatewayKey
	for rows.Next() {
		k, err := scanAIKey(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ai gateway key: %w", err)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) GetAIGatewayKey(ctx context.Context, project, id string) (storage.AIGatewayKey, error) {
	k, err := scanAIKey(s.conn.QueryRow(ctx, `
SELECT `+aiKeyCols+` FROM ai_gateway_key FINAL
WHERE Project = ? AND Id = ?`, project, id))
	if errors.Is(err, sql.ErrNoRows) {
		return storage.AIGatewayKey{}, storage.ErrNotFound
	}
	if err != nil {
		return storage.AIGatewayKey{}, fmt.Errorf("get ai gateway key: %w", err)
	}
	return k, nil
}
```

Add `"database/sql"` and `"errors"` to that file's imports.

- [ ] **Step 4: Fake**

Append to `storagetest/fake.go`:

```go
func (f *Fake) ListAIWorkloads(_ context.Context, tenants []string) ([]storage.AIWorkload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	in := map[string]bool{}
	for _, t := range tenants {
		in[t] = true
	}
	var out []storage.AIWorkload
	for _, w := range f.AIWorkloads {
		if in[w.Project] {
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Project != out[j].Project {
			return out[i].Project < out[j].Project
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (f *Fake) GetAIWorkload(_ context.Context, project, id string) (storage.AIWorkload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w, ok := f.AIWorkloads[id]
	if !ok || w.Project != project {
		return storage.AIWorkload{}, storage.ErrNotFound
	}
	return w, nil
}

// DeleteAIWorkload removes the entry, mirroring tombstone-then-FINAL.
func (f *Fake) DeleteAIWorkload(_ context.Context, project, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	w, ok := f.AIWorkloads[id]
	if !ok || w.Project != project {
		return storage.ErrNotFound
	}
	delete(f.AIWorkloads, id)
	return nil
}

func (f *Fake) ListAIGatewayKeys(_ context.Context, project, workloadID string) ([]storage.AIGatewayKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []storage.AIGatewayKey
	for _, k := range f.AIGatewayKeys {
		if k.Project == project && k.WorkloadID == workloadID {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (f *Fake) GetAIGatewayKey(_ context.Context, project, id string) (storage.AIGatewayKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k, ok := f.AIGatewayKeys[id]
	if !ok || k.Project != project {
		return storage.AIGatewayKey{}, storage.ErrNotFound
	}
	return k, nil
}
```

- [ ] **Step 5: Run and commit**

Run:
```bash
cd hub && go build ./... && go test ./internal/storage/... && \
TESTCONTAINERS_RYUK_DISABLED=true go test -tags integration -run 'TestAIWorkloadsAndKeysCRUD|TestAIGatewayKeysResolveIncludingRevoked' ./internal/storage/clickhouse/
```
Expected: PASS.

```bash
git add hub/internal/storage
git commit -S -m "feat(hub): workload and gateway-key reads, tombstone delete (module ai)"
```

---

### Task 3: API — gateway status, error mapping, workload CRUD

**Files:**
- Create: `hub/internal/api/ai_gateway.go`
- Create: `hub/internal/api/ai_workloads.go`
- Test: `hub/internal/api/ai_workloads_test.go`
- Modify: `hub/internal/api/router.go` (`Config` fields + routes inside the `modules.AI` block)

**Interfaces:**
- Consumes: `aigateway.Adapter`, `aigateway.Fake` (Task 1); store methods (Task 2 + plan 2).
- Produces: `Config.AIGateway aigateway.Adapter` (nil = feature off), `Config.AIGatewayInferenceURL string`; helpers `aiGatewayError(err) error`, `newAIGatewayID() string`, `aiGatewayUpstreamName(project, workloadID, keyID) string`, `bump(prev time.Time) time.Time`; DTOs `aiWorkloadDTO`, `aiWorkloadsResponse`, `aiWorkloadRequest`; routes `GET /api/v1/ai/gateway`, `GET|POST /api/v1/ai/workloads`, `PUT|DELETE /api/v1/ai/workloads/{id}`; test helper `aiGatewayMux(t, fake *storagetest.Fake, gw aigateway.Adapter) (*http.ServeMux, cookies map[string]*http.Cookie)` with users `padmin` (admin on payments), `sviewer` (viewer on staging), `pviewer` (viewer on payments).

- [ ] **Step 1: Failing tests**

`hub/internal/api/ai_workloads_test.go`:

```go
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

// aiGatewayMux builds an authenticated mux with three identities:
//   padmin  — admin on payments (a PROJECT admin, not a global one)
//   pviewer — viewer on payments
//   sviewer — viewer on staging
// and returns their session cookies by name.
func aiGatewayMux(t *testing.T, fake *storagetest.Fake, gw aigateway.Adapter) (*http.ServeMux, map[string]*http.Cookie) {
	t.Helper()
	if fake == nil {
		fake = &storagetest.Fake{}
	}
	fake.Tenants = []string{"payments", "staging"}
	svc := auth.NewService(func() storage.Store { return fake }, time.Hour)
	h, _ := auth.HashPassword("pw")
	cookies := map[string]*http.Cookie{}
	for _, u := range []struct{ id, scope string; role auth.Role }{
		{"padmin", "payments", auth.RoleAdmin}, {"pviewer", "payments", auth.RoleViewer}, {"sviewer", "staging", auth.RoleViewer},
	} {
		_ = fake.SaveAuthUser(context.Background(), storage.AuthUser{ID: u.id, Email: u.id + "@x.io", Name: u.id, PasswordHash: h, Origin: "local"})
		_ = fake.ReplaceAuthGrants(context.Background(), u.id, []storage.AuthGrant{{UserID: u.id, Scope: u.scope, Role: string(u.role)}})
		token, _, err := svc.Login(context.Background(), u.id+"@x.io", "pw", "test")
		if err != nil {
			t.Fatal(err)
		}
		cookies[u.id] = &http.Cookie{Name: sessionCookieName, Value: token}
	}
	mux := http.NewServeMux()
	Register(mux, func() storage.Store { return fake }, Config{Auth: svc, AIGateway: gw, AIGatewayInferenceURL: "http://ai-gateway:8080"})
	return mux, cookies
}

func aiDo(mux *http.ServeMux, method, path string, cookie *http.Cookie, tenant, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if tenant != "" {
		req.Header.Set("X-Avuru-Tenant", tenant)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestAIGatewayRoutesAbsentWithoutAdapter(t *testing.T) {
	mux := newMux(&storagetest.Fake{})
	if w := get(t, mux, "/api/v1/ai/gateway"); w.Code != http.StatusNotFound {
		t.Fatalf("no adapter: %d, want 404", w.Code)
	}
	if w := get(t, mux, "/api/v1/ai/workloads"); w.Code != http.StatusNotFound {
		t.Fatalf("no adapter: %d, want 404", w.Code)
	}
}

func TestAIGatewayStatus(t *testing.T) {
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, nil, gw)
	w := aiDo(mux, "GET", "/api/v1/ai/gateway", c["pviewer"], "payments", "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var resp struct {
		Kind          string `json:"kind"`
		Reachable     bool   `json:"reachable"`
		InferenceURL  string `json:"inferenceUrl"`
		SingleReplica bool   `json:"singleReplica"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Kind != "fake" || !resp.Reachable || resp.InferenceURL != "http://ai-gateway:8080" || !resp.SingleReplica {
		t.Errorf("status = %+v", resp)
	}
	gw.Err = aigateway.ErrUnavailable
	w = aiDo(mux, "GET", "/api/v1/ai/gateway", c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"reachable":false`) {
		t.Errorf("down gateway must be REPORTED, not 5xx: %d %s", w.Code, w.Body)
	}
}

func TestAIWorkloadCRUDAndProjectIsolation(t *testing.T) {
	fake := &storagetest.Fake{}
	mux, c := aiGatewayMux(t, fake, aigateway.NewFake())

	// A viewer cannot create; a project admin can.
	if w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["pviewer"], "payments", `{"name":"checkout","kind":"application"}`); w.Code != 403 {
		t.Fatalf("viewer create: %d", w.Code)
	}
	w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["padmin"], "payments", `{"name":"checkout","kind":"application","owner":"team-pay","environment":"prod"}`)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var created struct {
		ID, Project, Name, Kind string
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.ID == "" || created.Project != "payments" || created.Kind != "application" {
		t.Fatalf("created = %+v", created)
	}

	// The payments admin, forging staging in the header, is refused: the grant
	// is on payments, and project() checks the HEADER's project.
	if w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["padmin"], "staging", `{"name":"x","kind":"agent"}`); w.Code != 403 {
		t.Fatalf("forged tenant: %d, want 403", w.Code)
	}
	// The staging viewer sees nothing of payments.
	w = aiDo(mux, "GET", "/api/v1/ai/workloads", c["sviewer"], "staging", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "checkout") {
		t.Fatalf("staging list leaks payments: %d %s", w.Code, w.Body)
	}
	if w := aiDo(mux, "GET", "/api/v1/ai/workloads", c["sviewer"], "payments", ""); w.Code != 403 {
		t.Fatalf("staging viewer reading payments: %d", w.Code)
	}
	// The payments viewer sees it.
	w = aiDo(mux, "GET", "/api/v1/ai/workloads", c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"checkout"`) {
		t.Fatalf("payments list: %d %s", w.Code, w.Body)
	}

	// Validation.
	for _, body := range []string{`{"name":"","kind":"agent"}`, `{"name":"x","kind":"robot"}`, `{"name":"` + strings.Repeat("n", 201) + `","kind":"agent"}`} {
		if w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["padmin"], "payments", body); w.Code != 400 {
			t.Errorf("body %s → %d, want 400", body, w.Code)
		}
	}

	// Update keeps the id, changes the fields; a staging id is 404 from payments.
	w = aiDo(mux, "PUT", "/api/v1/ai/workloads/"+created.ID, c["padmin"], "payments", `{"name":"checkout-v2","kind":"agent","owner":"team-pay","environment":"prod"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"checkout-v2"`) {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	if w := aiDo(mux, "PUT", "/api/v1/ai/workloads/"+created.ID, c["sviewer"], "staging", `{"name":"pwned","kind":"agent"}`); w.Code != 403 && w.Code != 404 {
		t.Fatalf("cross-project update: %d", w.Code)
	}

	// Delete is refused while a live key exists, then allowed.
	fake.AIGatewayKeys = map[string]storage.AIGatewayKey{"k1": {ID: "k1", Project: "payments", WorkloadID: created.ID, State: storage.AIGatewayKeyActive, UpstreamID: "vk-1"}}
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/"+created.ID, c["padmin"], "payments", ""); w.Code != 409 {
		t.Fatalf("delete with a live key: %d, want 409", w.Code)
	}
	fake.AIGatewayKeys["k1"] = storage.AIGatewayKey{ID: "k1", Project: "payments", WorkloadID: created.ID, State: storage.AIGatewayKeyRevoked, UpstreamID: "vk-1"}
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/"+created.ID, c["padmin"], "payments", ""); w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/"+created.ID, c["padmin"], "payments", ""); w.Code != 404 {
		t.Fatalf("second delete: %d", w.Code)
	}
}
```

Run: `cd hub && go test ./internal/api/ -run 'TestAIGateway|TestAIWorkload'`
Expected: compile failure (`Config.AIGateway` unknown).

- [ ] **Step 2: Config fields and shared helpers**

In `router.go` `Config`, after `AIConfig`:

```go
	// AIGateway is the adapter for the bundled AI gateway (aiGateway.enabled).
	// nil = the feature is off: the /api/v1/ai/workloads routes are not
	// registered and capabilities.aiGateway is false. Wired by cmd/hub from
	// AVURUOBS_AI_GATEWAY_URL + admin credentials (design/2026-09-22-ai-gateway.md).
	AIGateway aigateway.Adapter
	// AIGatewayInferenceURL is the address applications call — reported by
	// GET /api/v1/ai/gateway so the screen can show it beside a new key.
	AIGatewayInferenceURL string
```

`hub/internal/api/ai_gateway.go`:

```go
package api

import (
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
	Kind          string `json:"kind"`
	Reachable     bool   `json:"reachable"`
	Version       string `json:"version,omitempty"`
	Message       string `json:"message,omitempty"`
	InferenceURL  string `json:"inferenceUrl"`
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
```

- [ ] **Step 3: Workload handlers**

`hub/internal/api/ai_workloads.go`:

```go
package api

import (
	"encoding/json"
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
	list, err := st.ListAIWorkloads(r.Context(), tenants)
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
// its keys would stamp telemetry no member could read.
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
	keys, err := st.ListAIGatewayKeys(r.Context(), project, id)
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
```

- [ ] **Step 4: Routes**

In `router.go`, inside `if active.Enabled(modules.AI) { … }` after the resolve route:

```go
		// Gateway management (design/2026-09-22-ai-gateway.md): only with an
		// adapter, i.e. aiGateway.enabled. Writes are PROJECT admin — the
		// handler's project(r, RoleAdmin) — so the entry floor here is the
		// role the identity must hold somewhere, not global admin.
		if cfg.AIGateway != nil {
			mux.Handle("GET /api/v1/ai/gateway", a.secured(auth.RoleViewer, a.handleAIGatewayStatus))
			mux.Handle("GET /api/v1/ai/workloads", a.secured(auth.RoleViewer, a.handleListAIWorkloads))
			mux.Handle("POST /api/v1/ai/workloads", a.secured(auth.RoleAdmin, a.handleCreateAIWorkload))
			mux.Handle("PUT /api/v1/ai/workloads/{id}", a.secured(auth.RoleAdmin, a.handleUpdateAIWorkload))
			mux.Handle("DELETE /api/v1/ai/workloads/{id}", a.secured(auth.RoleAdmin, a.handleDeleteAIWorkload))
		}
```

Add `"github.com/avuru/avuru-obs/hub/internal/aigateway"` to `router.go` imports.

- [ ] **Step 5: Run, lint, commit**

Run: `cd hub && go test ./internal/api/ && ~/go/bin/golangci-lint run ./internal/api/...`
Expected: PASS, clean.

```bash
git add hub/internal/api/ai_gateway.go hub/internal/api/ai_workloads.go hub/internal/api/ai_workloads_test.go hub/internal/api/router.go
git commit -S -m "feat(hub): AI gateway status and project-scoped workload CRUD"
```

---

### Task 4: API — keys: list, two-phase create with reconcile, revoke, rotate

**Files:**
- Create: `hub/internal/api/ai_gateway_keys.go`
- Test: `hub/internal/api/ai_gateway_keys_test.go`
- Modify: `hub/internal/api/router.go`

**Interfaces:**
- Produces: DTOs `aiPolicyDTO{AllowedModels []string "allowedModels"; MonthlyBudgetUSD *float64 "monthlyBudgetUsd"; RequestsPerMinute *int "requestsPerMinute"; TokensPerMinute *int "tokensPerMinute"}`, `aiGatewayKeyDTO`, `createAIGatewayKeyRequest{Name string; ExpiresInDays *int; Policy aiPolicyDTO}`, `createdAIGatewayKeyResponse` (`key` = raw secret, once); routes `GET|POST /api/v1/ai/workloads/{id}/keys`, `DELETE /api/v1/ai/workloads/{id}/keys/{keyId}`, `POST /api/v1/ai/workloads/{id}/keys/{keyId}/rotate`; helpers `a.reconcilePendingAIGatewayKeys(ctx, st, project, workloadID) error`, `a.mintAIGatewayKey(ctx, st, project, wl, name, expiresAt, policy, createdBy) (storage.AIGatewayKey, string, error)`, `policyToAdapter(aiPolicyDTO) aigateway.Policy`, `policyFromAdapter(aigateway.Policy) aiPolicyDTO`.

- [ ] **Step 1: Failing tests**

`hub/internal/api/ai_gateway_keys_test.go`:

```go
package api

import (
	"context"
	"encoding/json"
	"net/http"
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
	now := time.Now()
	// p-lost: pending, upstream twin EXISTS (the response was lost) → becomes active.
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
	if r := fake.AIGatewayKeys["p-lost"]; r.State != storage.AIGatewayKeyActive || r.UpstreamID != "vk-lost" {
		t.Errorf("p-lost = %+v, want active with vk-lost", r)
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

	// Revoke the new one; the staging viewer cannot touch either.
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/wl1/keys/"+second.ID, c["sviewer"], "staging", ""); w.Code != 403 && w.Code != 404 {
		t.Fatalf("cross-project revoke: %d", w.Code)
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
	if strings.Count(w.Body.String(), `"state":"revoked"`) != 2 || strings.Contains(w.Body.String(), "sk-bf-fake") {
		t.Fatalf("list after revoke: %s", w.Body)
	}
}
```

Run: `cd hub && go test ./internal/api/ -run 'TestAIGatewayKey'`
Expected: 404s (routes missing).

- [ ] **Step 2: Handlers**

`hub/internal/api/ai_gateway_keys.go`:

```go
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
)

const (
	maxAIGatewayKeyNameLen = 200
	maxAIGatewayKeyExpiry  = 3650
	aiGatewayPrefixLen     = 12
)

type aiPolicyDTO struct {
	AllowedModels     []string `json:"allowedModels"`
	MonthlyBudgetUSD  *float64 `json:"monthlyBudgetUsd,omitempty"`
	RequestsPerMinute *int     `json:"requestsPerMinute,omitempty"`
	TokensPerMinute   *int     `json:"tokensPerMinute,omitempty"`
}

func (p *aiPolicyDTO) validate() error {
	clean := p.AllowedModels[:0]
	for _, m := range p.AllowedModels {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if len(m) > 200 {
			return badRequest("model names must be 200 characters or fewer")
		}
		clean = append(clean, m)
	}
	p.AllowedModels = clean
	if p.MonthlyBudgetUSD != nil && *p.MonthlyBudgetUSD <= 0 {
		return badRequest("monthlyBudgetUsd must be positive")
	}
	if p.RequestsPerMinute != nil && *p.RequestsPerMinute <= 0 {
		return badRequest("requestsPerMinute must be positive")
	}
	if p.TokensPerMinute != nil && *p.TokensPerMinute <= 0 {
		return badRequest("tokensPerMinute must be positive")
	}
	return nil
}

func policyToAdapter(p aiPolicyDTO) aigateway.Policy {
	return aigateway.Policy{AllowedModels: p.AllowedModels, MonthlyBudgetUSD: p.MonthlyBudgetUSD,
		RequestsPerMinute: p.RequestsPerMinute, TokensPerMinute: p.TokensPerMinute}
}

func policyFromAdapter(p aigateway.Policy) aiPolicyDTO {
	models := p.AllowedModels
	if models == nil {
		models = []string{}
	}
	return aiPolicyDTO{AllowedModels: models, MonthlyBudgetUSD: p.MonthlyBudgetUSD,
		RequestsPerMinute: p.RequestsPerMinute, TokensPerMinute: p.TokensPerMinute}
}

// aiGatewayKeyDTO is metadata only — never the secret.
type aiGatewayKeyDTO struct {
	ID         string     `json:"id"`
	WorkloadID string     `json:"workloadId"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	State      string     `json:"state"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	CreatedBy  string     `json:"createdBy,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

func toAIGatewayKeyDTO(k storage.AIGatewayKey) aiGatewayKeyDTO {
	return aiGatewayKeyDTO{ID: k.ID, WorkloadID: k.WorkloadID, Name: k.Name, Prefix: k.Prefix, State: k.State,
		ExpiresAt: k.ExpiresAt, CreatedBy: k.CreatedBy, CreatedAt: k.CreatedAt, UpdatedAt: k.UpdatedAt}
}

type aiGatewayKeysResponse struct {
	Keys []aiGatewayKeyDTO `json:"keys"`
}

type createAIGatewayKeyRequest struct {
	Name          string      `json:"name"`
	ExpiresInDays *int        `json:"expiresInDays,omitempty"`
	Policy        aiPolicyDTO `json:"policy"`
}

// createdAIGatewayKeyResponse is the ONE time the raw key is returned.
type createdAIGatewayKeyResponse struct {
	aiGatewayKeyDTO
	Key    string      `json:"key"`
	Policy aiPolicyDTO `json:"policy"`
}

func (a *API) handleListAIGatewayKeys(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleViewer)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	if _, err := st.GetAIWorkload(r.Context(), project, r.PathValue("id")); err != nil {
		return err
	}
	keys, err := st.ListAIGatewayKeys(r.Context(), project, r.PathValue("id"))
	if err != nil {
		return err
	}
	out := make([]aiGatewayKeyDTO, 0, len(keys))
	for _, k := range keys {
		if k.State == storage.AIGatewayKeyPending {
			continue // an interrupted create is the reconcile's business, not the viewer's
		}
		out = append(out, toAIGatewayKeyDTO(k))
	}
	writeJSON(w, http.StatusOK, aiGatewayKeysResponse{Keys: out})
	return nil
}

// reconcilePendingAIGatewayKeys repairs rows a previous create left behind:
// one whose upstream twin exists (the response was lost) becomes active; one
// without a twin is tombstoned. Refuses (502) when the gateway cannot be
// listed — creating blind would risk minting a second key for the same row.
func (a *API) reconcilePendingAIGatewayKeys(ctx context.Context, st storage.Store, project, workloadID string) error {
	keys, err := st.ListAIGatewayKeys(ctx, project, workloadID)
	if err != nil {
		return err
	}
	var pending []storage.AIGatewayKey
	for _, k := range keys {
		if k.State == storage.AIGatewayKeyPending {
			pending = append(pending, k)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	upstream, err := a.cfg.AIGateway.ListKeys(ctx)
	if err != nil {
		return aiGatewayError(err)
	}
	byName := map[string]aigateway.UpstreamKey{}
	for _, u := range upstream {
		byName[u.Name] = u
	}
	for _, p := range pending {
		if u, ok := byName[p.UpstreamName]; ok {
			p.State = storage.AIGatewayKeyActive
			p.UpstreamID = u.UpstreamID
		} else {
			p.State = storage.AIGatewayKeyRevoked
		}
		p.UpdatedAt = bump(p.UpdatedAt)
		if err := st.SaveAIGatewayKey(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// mintAIGatewayKey is the two-phase create: pending row → upstream key →
// active row. On an upstream failure the pending row STAYS for the reconcile.
func (a *API) mintAIGatewayKey(ctx context.Context, st storage.Store, project string, wl storage.AIWorkload,
	name string, expiresAt *time.Time, policy aigateway.Policy, createdBy string) (storage.AIGatewayKey, string, error) {
	if err := a.reconcilePendingAIGatewayKeys(ctx, st, project, wl.ID); err != nil {
		return storage.AIGatewayKey{}, "", err
	}
	now := time.Now()
	k := storage.AIGatewayKey{ID: newAIGatewayID(), Project: project, WorkloadID: wl.ID, Name: name,
		State: storage.AIGatewayKeyPending, ExpiresAt: expiresAt, CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now}
	k.UpstreamName = aiGatewayUpstreamName(project, wl.ID, k.ID)
	if err := st.SaveAIGatewayKey(ctx, k); err != nil {
		return storage.AIGatewayKey{}, "", err
	}
	created, err := a.cfg.AIGateway.CreateKey(ctx, aigateway.CreateKeyRequest{Name: k.UpstreamName, ExpiresAt: expiresAt, Policy: policy})
	if err != nil {
		return storage.AIGatewayKey{}, "", aiGatewayError(err)
	}
	k.State = storage.AIGatewayKeyActive
	k.UpstreamID = created.UpstreamID
	if len(created.Secret) >= aiGatewayPrefixLen {
		k.Prefix = created.Secret[:aiGatewayPrefixLen]
	} else {
		k.Prefix = created.Secret
	}
	k.UpdatedAt = bump(k.UpdatedAt)
	if err := st.SaveAIGatewayKey(ctx, k); err != nil {
		return storage.AIGatewayKey{}, "", err
	}
	return k, created.Secret, nil
}

func (a *API) handleCreateAIGatewayKey(w http.ResponseWriter, r *http.Request) error {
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
	var req createAIGatewayKeyRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		return decodeJSONError(err)
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return badRequest("name is required")
	}
	if len(req.Name) > maxAIGatewayKeyNameLen {
		return badRequest("name must be %d characters or fewer", maxAIGatewayKeyNameLen)
	}
	var expiresAt *time.Time
	if req.ExpiresInDays != nil {
		if *req.ExpiresInDays <= 0 || *req.ExpiresInDays > maxAIGatewayKeyExpiry {
			return badRequest("expiresInDays must be between 1 and %d", maxAIGatewayKeyExpiry)
		}
		t := time.Now().Add(time.Duration(*req.ExpiresInDays) * 24 * time.Hour).UTC()
		expiresAt = &t
	}
	if err := req.Policy.validate(); err != nil {
		return err
	}
	k, secret, err := a.mintAIGatewayKey(r.Context(), st, project, wl, req.Name, expiresAt, policyToAdapter(req.Policy), identityUserID(r.Context()))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, createdAIGatewayKeyResponse{aiGatewayKeyDTO: toAIGatewayKeyDTO(k), Key: secret, Policy: policyFromAdapter(policyToAdapter(req.Policy))})
	return nil
}

// loadActiveKey is the shared guard of revoke/rotate/policy: the key must be
// this project's, this workload's, and active.
func (a *API) loadActiveKey(r *http.Request, st storage.Store, project string) (storage.AIGatewayKey, error) {
	k, err := st.GetAIGatewayKey(r.Context(), project, r.PathValue("keyId"))
	if err != nil {
		return storage.AIGatewayKey{}, err
	}
	if k.WorkloadID != r.PathValue("id") {
		return storage.AIGatewayKey{}, notFound("no such key under this workload")
	}
	if k.State != storage.AIGatewayKeyActive {
		return storage.AIGatewayKey{}, &apiError{status: http.StatusConflict, message: "this key is " + k.State}
	}
	return k, nil
}

// handleRevokeAIGatewayKey revokes upstream FIRST (enforcement is the
// gateway's), then marks the row revoked — the row stays for attribution.
func (a *API) handleRevokeAIGatewayKey(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleAdmin)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	k, err := a.loadActiveKey(r, st, project)
	if err != nil {
		return err
	}
	if err := a.cfg.AIGateway.RevokeKey(r.Context(), k.UpstreamID); err != nil {
		return aiGatewayError(err)
	}
	k.State = storage.AIGatewayKeyRevoked
	k.UpdatedAt = bump(k.UpdatedAt)
	if err := st.SaveAIGatewayKey(r.Context(), k); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleRotateAIGatewayKey mints a replacement with the old key's policy and
// expiry, THEN revokes the old one — so the caller holds a working key before
// the previous one stops. A revoke failure after a successful mint is reported
// as 502; the new key stays active and the old one can be revoked by hand.
func (a *API) handleRotateAIGatewayKey(w http.ResponseWriter, r *http.Request) error {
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
	old, err := a.loadActiveKey(r, st, project)
	if err != nil {
		return err
	}
	policy, err := a.cfg.AIGateway.GetPolicy(r.Context(), old.UpstreamID)
	if err != nil {
		return aiGatewayError(err)
	}
	k, secret, err := a.mintAIGatewayKey(r.Context(), st, project, wl, old.Name, old.ExpiresAt, policy, identityUserID(r.Context()))
	if err != nil {
		return err
	}
	if err := a.cfg.AIGateway.RevokeKey(r.Context(), old.UpstreamID); err != nil {
		return aiGatewayError(err)
	}
	old.State = storage.AIGatewayKeyRevoked
	old.UpdatedAt = bump(old.UpdatedAt)
	if err := st.SaveAIGatewayKey(r.Context(), old); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, createdAIGatewayKeyResponse{aiGatewayKeyDTO: toAIGatewayKeyDTO(k), Key: secret, Policy: policyFromAdapter(policy)})
	return nil
}
```

Routes, in the `cfg.AIGateway != nil` block:

```go
			mux.Handle("GET /api/v1/ai/workloads/{id}/keys", a.secured(auth.RoleViewer, a.handleListAIGatewayKeys))
			mux.Handle("POST /api/v1/ai/workloads/{id}/keys", a.secured(auth.RoleAdmin, a.handleCreateAIGatewayKey))
			mux.Handle("DELETE /api/v1/ai/workloads/{id}/keys/{keyId}", a.secured(auth.RoleAdmin, a.handleRevokeAIGatewayKey))
			mux.Handle("POST /api/v1/ai/workloads/{id}/keys/{keyId}/rotate", a.secured(auth.RoleAdmin, a.handleRotateAIGatewayKey))
```

- [ ] **Step 3: Run, lint, commit**

Run: `cd hub && go test ./internal/api/ && ~/go/bin/golangci-lint run ./internal/api/...`
Expected: PASS, clean.

```bash
git add hub/internal/api/ai_gateway_keys.go hub/internal/api/ai_gateway_keys_test.go hub/internal/api/router.go
git commit -S -m "feat(hub): gateway keys — two-phase create with reconcile, revoke, rotate; secret shown once"
```

---

### Task 5: API — policy, usage, capability, hub wiring, Helm env

**Files:**
- Create: `hub/internal/api/ai_gateway_policy.go`
- Test: `hub/internal/api/ai_gateway_policy_test.go`
- Modify: `hub/internal/api/capabilities.go`, `capabilities_test.go`, `router.go`
- Create: `hub/cmd/hub/aigateway.go`; Modify: `hub/cmd/hub/main.go`
- Modify: `deploy/helm/avuruobs/templates/_helpers.tpl`, `hub-deploy.yaml`, `deploy/helm/template-test.sh`

**Interfaces:**
- Produces: `GET|PUT /api/v1/ai/workloads/{id}/keys/{keyId}/policy` (body/response `aiPolicyDTO`), `GET /api/v1/ai/workloads/{id}/usage` → `{"keys":[{"keyId","name","spentUsd","budgetUsd","error"}],"source":"gateway"}`; `capabilitiesResponse.AIGateway bool "aiGateway"`; env `AVURUOBS_AI_GATEWAY_URL` (empty = off), `AVURUOBS_AI_GATEWAY_ADMIN_USERNAME`, `AVURUOBS_AI_GATEWAY_ADMIN_PASSWORD`, `AVURUOBS_AI_GATEWAY_INFERENCE_URL`, `AVURUOBS_AI_GATEWAY_PROVIDERS` (CSV); helper `avuruobs.aiGatewayHubEnv`.

- [ ] **Step 1: Failing tests**

`hub/internal/api/ai_gateway_policy_test.go`:

```go
package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

func TestAIGatewayPolicyRoundTripAndUsage(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod","policy":{"allowedModels":["gpt-4o"]}}`)
	var k keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &k)
	path := "/api/v1/ai/workloads/wl1/keys/" + k.ID + "/policy"

	w = aiDo(mux, "GET", path, c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"allowedModels":["gpt-4o"]`) {
		t.Fatalf("get policy: %d %s", w.Code, w.Body)
	}
	if w := aiDo(mux, "PUT", path, c["pviewer"], "payments", `{"allowedModels":[]}`); w.Code != 403 {
		t.Fatalf("viewer put: %d", w.Code)
	}
	w = aiDo(mux, "PUT", path, c["padmin"], "payments", `{"allowedModels":["gpt-4o-mini"],"monthlyBudgetUsd":10,"requestsPerMinute":30}`)
	if w.Code != 200 {
		t.Fatalf("put policy: %d %s", w.Code, w.Body)
	}
	if p := gw.Keys["vk-1"].Policy; p.AllowedModels[0] != "gpt-4o-mini" || *p.MonthlyBudgetUSD != 10 || *p.RequestsPerMinute != 30 {
		t.Fatalf("upstream policy = %+v", p)
	}
	if w := aiDo(mux, "PUT", path, c["padmin"], "payments", `{"monthlyBudgetUsd":-1}`); w.Code != 400 {
		t.Errorf("negative budget: %d", w.Code)
	}
	if w := aiDo(mux, "PUT", path, c["sviewer"], "staging", `{"allowedModels":[]}`); w.Code != 403 && w.Code != 404 {
		t.Errorf("cross-project put: %d", w.Code)
	}

	gw.Keys["vk-1"].Usage = aigateway.Usage{SpentUSD: 3.5, BudgetUSD: gw.Keys["vk-1"].Policy.MonthlyBudgetUSD}
	w = aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/usage", c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"spentUsd":3.5`) || !strings.Contains(w.Body.String(), `"budgetUsd":10`) || !strings.Contains(w.Body.String(), `"source":"gateway"`) {
		t.Fatalf("usage: %d %s", w.Code, w.Body)
	}
	// A gateway outage does not hide the key list: each entry reports its error.
	gw.Err = aigateway.ErrUnavailable
	w = aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/usage", c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"error":"`) {
		t.Fatalf("usage with gateway down: %d %s", w.Code, w.Body)
	}
}

func TestCapabilitiesAIGateway(t *testing.T) {
	for _, tc := range []struct {
		name string
		gw   aigateway.Adapter
		mods string
		want bool
	}{
		{"adapter + ai module", aigateway.NewFake(), "core,ai", true},
		{"no adapter", nil, "core,ai", false},
		{"adapter, ai off", aigateway.NewFake(), "core", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set, _ := modules.Parse(tc.mods)
			mux := http.NewServeMux()
			Register(mux, func() storage.Store { return &storagetest.Fake{} }, Config{Modules: set, AIGateway: tc.gw})
			var resp struct {
				AIGateway bool `json:"aiGateway"`
			}
			rec := get(t, mux, "/api/v1/capabilities")
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			if resp.AIGateway != tc.want {
				t.Errorf("aiGateway = %v, want %v", resp.AIGateway, tc.want)
			}
		})
	}
}
```

Add the `modules` and `storage` imports to the test file (`capabilities_test.go` already uses `modules.Parse(list)` the same way).

Run: `cd hub && go test ./internal/api/ -run 'TestAIGatewayPolicy|TestCapabilitiesAIGateway'`
Expected: FAIL (404s; `aiGateway` false).

- [ ] **Step 2: Handlers, capability, routes**

`hub/internal/api/ai_gateway_policy.go`:

```go
package api

import (
	"encoding/json"
	"net/http"

	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
)

func (a *API) handleGetAIGatewayPolicy(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleViewer)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	k, err := a.loadActiveKey(r, st, project)
	if err != nil {
		return err
	}
	p, err := a.cfg.AIGateway.GetPolicy(r.Context(), k.UpstreamID)
	if err != nil {
		return aiGatewayError(err)
	}
	writeJSON(w, http.StatusOK, policyFromAdapter(p))
	return nil
}

// handlePutAIGatewayPolicy writes the policy to the gateway — the authority
// for enforcement. The hub keeps no copy: what the screen shows is what the
// gateway holds.
func (a *API) handlePutAIGatewayPolicy(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleAdmin)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	k, err := a.loadActiveKey(r, st, project)
	if err != nil {
		return err
	}
	var p aiPolicyDTO
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&p); err != nil {
		return decodeJSONError(err)
	}
	if err := p.validate(); err != nil {
		return err
	}
	if err := a.cfg.AIGateway.SetPolicy(r.Context(), k.UpstreamID, policyToAdapter(p)); err != nil {
		return aiGatewayError(err)
	}
	writeJSON(w, http.StatusOK, policyFromAdapter(policyToAdapter(p)))
	return nil
}

type aiKeyUsageDTO struct {
	KeyID     string   `json:"keyId"`
	Name      string   `json:"name"`
	SpentUSD  float64  `json:"spentUsd"`
	BudgetUSD *float64 `json:"budgetUsd,omitempty"`
	// Error is set when the gateway could not answer for this key; the row is
	// still listed so an outage never looks like zero spend.
	Error string `json:"error,omitempty"`
}

type aiWorkloadUsageResponse struct {
	Keys []aiKeyUsageDTO `json:"keys"`
	// Source names whose number this is: the gateway's own accounting, not
	// the estimate the Usage tab computes from declared rates.
	Source string `json:"source"`
}

func (a *API) handleAIWorkloadUsage(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleViewer)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	if _, err := st.GetAIWorkload(r.Context(), project, r.PathValue("id")); err != nil {
		return err
	}
	keys, err := st.ListAIGatewayKeys(r.Context(), project, r.PathValue("id"))
	if err != nil {
		return err
	}
	out := make([]aiKeyUsageDTO, 0, len(keys))
	for _, k := range keys {
		if k.State != storage.AIGatewayKeyActive {
			continue
		}
		row := aiKeyUsageDTO{KeyID: k.ID, Name: k.Name}
		u, err := a.cfg.AIGateway.Usage(r.Context(), k.UpstreamID)
		if err != nil {
			row.Error = aiGatewayError(err).Error()
		} else {
			row.SpentUSD, row.BudgetUSD = u.SpentUSD, u.BudgetUSD
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, aiWorkloadUsageResponse{Keys: out, Source: "gateway"})
	return nil
}
```

`capabilities.go`: add to `capabilitiesResponse`:

```go
	// AIGateway tells the SPA whether the gateway management routes exist
	// (aiGateway.enabled AND the ai module) — the Workloads and Access &
	// budgets tabs render only then (design/2026-09-22-ai-gateway.md).
	AIGateway bool `json:"aiGateway"`
```

and in `handleCapabilities`: `AIGateway: a.cfg.AIGateway != nil && a.modules.Enabled(modules.AI),` (import `modules`).

Routes, in the `cfg.AIGateway != nil` block:

```go
			mux.Handle("GET /api/v1/ai/workloads/{id}/keys/{keyId}/policy", a.secured(auth.RoleViewer, a.handleGetAIGatewayPolicy))
			mux.Handle("PUT /api/v1/ai/workloads/{id}/keys/{keyId}/policy", a.secured(auth.RoleAdmin, a.handlePutAIGatewayPolicy))
			mux.Handle("GET /api/v1/ai/workloads/{id}/usage", a.secured(auth.RoleViewer, a.handleAIWorkloadUsage))
```

Run: `cd hub && go test ./internal/api/` — Expected: PASS.

- [ ] **Step 3: Hub wiring**

`hub/cmd/hub/aigateway.go`:

```go
package main

import (
	"log/slog"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
)

// aiGatewayAdapter builds the Bifrost adapter from the chart-injected env, or
// returns nil (feature off) when AVURUOBS_AI_GATEWAY_URL is unset. The
// credentials come from the AI-gateway Secret only the hub mounts.
func aiGatewayAdapter() aigateway.Adapter {
	url := envOr("AVURUOBS_AI_GATEWAY_URL", "")
	if url == "" {
		return nil
	}
	providers := splitCSV(envOr("AVURUOBS_AI_GATEWAY_PROVIDERS", ""))
	slog.Info("ai gateway management enabled", "url", url, "providers", providers)
	return aigateway.NewBifrost(url,
		envOr("AVURUOBS_AI_GATEWAY_ADMIN_USERNAME", ""),
		envOr("AVURUOBS_AI_GATEWAY_ADMIN_PASSWORD", ""),
		providers)
}
```

In `main.go`'s `api.Config{…}` literal, after `AIConfig: aiConfig,`:

```go
		AIGateway:                       aiGatewayAdapter(),
		AIGatewayInferenceURL:           envOr("AVURUOBS_AI_GATEWAY_INFERENCE_URL", envOr("AVURUOBS_AI_GATEWAY_URL", "")),
```

Run: `cd hub && go build ./... && go vet ./cmd/hub/` — Expected: clean. (`splitCSV` already exists in `main.go` for `AVURUOBS_PROJECTS`.)

- [ ] **Step 4: Helm — hub env from the AI-gateway Secret**

Append to `_helpers.tpl`:

```
{{/* Hub side of the AI gateway: where to manage it, how to authenticate, what
     address to show applications, and which providers the chart configured
     (a model allowlist fans out over them). Only with aiGateway.enabled. */}}
{{- define "avuruobs.aiGatewayHubEnv" -}}
{{- if include "avuruobs.aiGatewayEnabled" . }}
- name: AVURUOBS_AI_GATEWAY_URL
  value: http://{{ include "avuruobs.fullname" . }}-ai-gateway:8080
- name: AVURUOBS_AI_GATEWAY_INFERENCE_URL
  value: http://{{ include "avuruobs.fullname" . }}-ai-gateway.{{ .Release.Namespace }}.svc:8080
- name: AVURUOBS_AI_GATEWAY_PROVIDERS
  value: {{ keys .Values.aiGateway.providers | sortAlpha | join "," | quote }}
- name: AVURUOBS_AI_GATEWAY_ADMIN_USERNAME
  valueFrom:
    secretKeyRef:
      name: {{ include "avuruobs.aiGatewaySecretName" . }}
      key: admin-username
- name: AVURUOBS_AI_GATEWAY_ADMIN_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "avuruobs.aiGatewaySecretName" . }}
      key: admin-password
{{- end }}
{{- end -}}
```

In `hub-deploy.yaml`, after the `avuruobs.aiEnv` include line:

```
            {{- with include "avuruobs.aiGatewayHubEnv" . }}{{ . | nindent 12 }}{{- end }}
```

Append to `template-test.sh`:

```bash
echo "== AI gateway: hub receives management env only when on"
out="$(render -s templates/hub-deploy.yaml)"
grep -q 'AVURUOBS_AI_GATEWAY_URL' <<<"$out" && fail "hub AI-gateway env rendered without opt-in"
out="$(render --set aiGateway.enabled=true --set modules.ai.enabled=true --set aiGateway.providers.openai.existingSecret=s -s templates/hub-deploy.yaml)"
grep -q 'value: http://test-avuruobs-ai-gateway:8080' <<<"$out" || fail "hub AVURUOBS_AI_GATEWAY_URL"
grep -q 'AVURUOBS_AI_GATEWAY_PROVIDERS' <<<"$out" || fail "hub providers env"
grep -q 'key: admin-password' <<<"$out" || fail "hub admin password ref"
ok "hub env"
```

Run: `make sync-hub-chart && make helm-check && cd hub && go test -count=1 ./internal/collection/`
Expected: all `ok`, chartsync PASS.

- [ ] **Step 5: Lint and commit**

```bash
cd hub && ~/go/bin/golangci-lint run ./... && cd ..
git add hub/internal/api hub/cmd/hub deploy/helm hub/internal/collection/chart
git commit -S -m "feat(hub): gateway policy and usage routes, aiGateway capability, hub wiring and chart env"
```

---

### Task 6: Governance e2e through the hub API

**Files:**
- Modify: `deploy/compose/docker-compose.aigateway-e2e.yaml` (hub env)
- Modify: `Makefile` (`e2e-aigateway-attribution` runs `AIGatewayAttribution|AIGatewayGovernance`)
- Create: `e2e/aigateway_governance_test.go`

**Interfaces:**
- Consumes plan 1/2 helpers: `requireAIGatewayAttributionE2E`, `chat`, `mockRequests`, `attributedCount`, `composeAIGateway`, `waitAIGatewayReady`, `loginAs`, `hubURL`, `adminPassword`, `poll`.

- [ ] **Step 1: Overlay hub env**

In the overlay's `hub.environment` add:

```yaml
      AVURUOBS_AI_GATEWAY_URL: http://ai-gateway:8080
      AVURUOBS_AI_GATEWAY_INFERENCE_URL: http://localhost:18090
      AVURUOBS_AI_GATEWAY_PROVIDERS: openai,anthropic
      # Governance auth is off in the compose Bifrost config (plan 1 recorded
      # the mechanism; the chart turns it on). Empty username = no auth header.
      AVURUOBS_AI_GATEWAY_ADMIN_USERNAME: ""
      AVURUOBS_AI_GATEWAY_ADMIN_PASSWORD: ""
```

and `hub.depends_on` gains `ai-gateway: {condition: service_started}`.

In the Makefile target `e2e-aigateway-attribution`, change `-run 'AIGatewayAttribution'` to `-run 'AIGatewayAttribution|AIGatewayGovernance'`.

- [ ] **Step 2: The test**

`e2e/aigateway_governance_test.go`:

```go
//go:build e2e

// Registration and governance through the hub API against the real gateway
// (design/2026-09-22-ai-gateway.md, plan 3). Runs with the attribution
// overlay (make e2e-aigateway-attribution).
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"
)

// hubJSON performs an authenticated hub call with a tenant header.
func hubJSON(t *testing.T, client *http.Client, method, path, tenant string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, hubURL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if tenant != "" {
		req.Header.Set("X-Avuru-Tenant", tenant)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// projectAdmin creates a user with admin on exactly one project and logs in.
func projectAdmin(t *testing.T, admin *http.Client, project string) *http.Client {
	t.Helper()
	email := fmt.Sprintf("%s-admin-%d@e2e", project, time.Now().UnixNano())
	code, raw := hubJSON(t, admin, "POST", "/api/v1/users", "", map[string]any{
		"email": email, "name": project + " admin", "password": "pw-e2e-1234",
		"grants": []map[string]string{{"scope": project, "role": "admin"}},
	})
	if code/100 != 2 {
		t.Fatalf("create user: %d %s", code, raw)
	}
	c, err := loginAs(email, "pw-e2e-1234")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAIGatewayGovernance_IsolationRevokeAndBudget(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	admin, err := loginAs("admin", adminPassword)
	if err != nil {
		t.Fatal(err)
	}
	pay := projectAdmin(t, admin, "payments")
	stg := projectAdmin(t, admin, "staging")

	code, raw := hubJSON(t, pay, "GET", "/api/v1/ai/gateway", "payments", nil)
	if code != 200 || !bytes.Contains(raw, []byte(`"reachable":true`)) {
		t.Fatalf("gateway status: %d %s", code, raw)
	}

	// Register a workload in payments; staging cannot see or forge it.
	code, raw = hubJSON(t, pay, "POST", "/api/v1/ai/workloads", "payments", map[string]string{"name": "checkout-agent", "kind": "agent"})
	if code != 201 {
		t.Fatalf("create workload: %d %s", code, raw)
	}
	var wl struct{ ID string }
	_ = json.Unmarshal(raw, &wl)
	if code, raw := hubJSON(t, stg, "GET", "/api/v1/ai/workloads", "staging", nil); code != 200 || bytes.Contains(raw, []byte("checkout-agent")) {
		t.Fatalf("staging sees payments: %d %s", code, raw)
	}
	if code, _ := hubJSON(t, stg, "GET", "/api/v1/ai/workloads", "payments", nil); code != 403 {
		t.Fatalf("forged header: %d, want 403", code)
	}
	if code, _ := hubJSON(t, stg, "POST", "/api/v1/ai/workloads/"+wl.ID+"/keys", "payments", map[string]string{"name": "x"}); code != 403 {
		t.Fatalf("forged key create: %d, want 403", code)
	}

	// Issue a key with a tiny budget through the hub; call the gateway with it.
	code, raw = hubJSON(t, pay, "POST", "/api/v1/ai/workloads/"+wl.ID+"/keys", "payments", map[string]any{
		"name": "prod", "policy": map[string]any{"allowedModels": []string{"gpt-4o"}, "monthlyBudgetUsd": 0.00001},
	})
	if code != 201 {
		t.Fatalf("create key: %d %s", code, raw)
	}
	var key struct{ ID, Key string }
	_ = json.Unmarshal(raw, &key)
	if r := chat(t, key.Key, "gpt-4o", "hub-issued key one two three four five six", false); r.Status != 200 {
		t.Fatalf("inference with a hub-issued key: %d %s", r.Status, r.Body)
	}
	if r := chat(t, key.Key, "gpt-4o-mini", "disallowed", false); r.Status != 403 {
		t.Errorf("disallowed model via hub policy: %d", r.Status)
	}
	// Attributed to payments / this workload.
	poll(t, 45*time.Second, func() error {
		if attributedCountByWorkload(t, "payments", wl.ID) < 1 {
			return fmt.Errorf("span not attributed yet")
		}
		return nil
	})
	// Budget: the next call is refused; usage shows spend.
	poll(t, 20*time.Second, func() error {
		if r := chat(t, key.Key, "gpt-4o", "over budget", false); r.Status != 402 {
			return fmt.Errorf("got %d, want 402", r.Status)
		}
		return nil
	})
	code, raw = hubJSON(t, pay, "GET", "/api/v1/ai/workloads/"+wl.ID+"/usage", "payments", nil)
	if code != 200 || !bytes.Contains(raw, []byte(`"source":"gateway"`)) || bytes.Contains(raw, []byte(`"spentUsd":0,`)) {
		t.Fatalf("usage: %d %s", code, raw)
	}

	// Revoke through the hub: refused before the provider.
	if code, raw := hubJSON(t, pay, "DELETE", "/api/v1/ai/workloads/"+wl.ID+"/keys/"+key.ID, "payments", nil); code != 204 {
		t.Fatalf("revoke: %d %s", code, raw)
	}
	before := mockRequests(t)
	if r := chat(t, key.Key, "gpt-4o", "after revoke", false); r.Status/100 == 2 {
		t.Errorf("revoked key still infers: %d", r.Status)
	}
	if mockRequests(t)-before != 0 {
		t.Error("provider reached with a revoked key")
	}

	// Gateway restart: the workload's remaining state is intact from the hub's view.
	composeAIGateway(t, "restart", "ai-gateway")
	waitAIGatewayReady(t)
	code, raw = hubJSON(t, pay, "GET", "/api/v1/ai/workloads/"+wl.ID+"/keys", "payments", nil)
	if code != 200 || !bytes.Contains(raw, []byte(`"state":"revoked"`)) {
		t.Fatalf("keys after restart: %d %s", code, raw)
	}
}

func attributedCountByWorkload(t *testing.T, tenant, workload string) int {
	t.Helper()
	return chCount(t, fmt.Sprintf(`ResourceAttributes['avuru.tenant'] = '%s' AND SpanAttributes['avuru.ai.workload'] = '%s'`, tenant, workload))
}
```

(If `POST /api/v1/users` takes a different grant shape, read `e2e/auth_test.go`, which creates a viewer the same way, and match it.)

- [ ] **Step 3: Run and commit**

Run: `make e2e-aigateway-attribution`
Expected: attribution and governance tests PASS.

```bash
git add deploy/compose/docker-compose.aigateway-e2e.yaml Makefile e2e/aigateway_governance_test.go
git commit -S -m "test(ai-gateway): governance e2e — isolation with forged headers, revoke pre-provider, budget, restart"
```

---

### Task 7: UI — types, query keys, capability hook, data hooks

**Files:**
- Modify: `ui/src/lib/api-types.ts`, `ui/src/lib/query-keys.ts`, `ui/src/hooks/use-capabilities.ts`
- Create: `ui/src/hooks/use-ai-gateway.ts`

**Interfaces:**
- Produces: types `AIGatewayStatus`, `AIWorkload`, `AIWorkloadsResponse`, `AIWorkloadRequest`, `AIPolicy`, `AIGatewayKey`, `AIGatewayKeysResponse`, `CreateAIGatewayKeyRequest`, `CreatedAIGatewayKey`, `AIWorkloadUsage`; keys `queryKeys.aiGateway(p)`, `aiWorkloads(p)`, `aiGatewayKeys(p, workloadId)`, `aiGatewayPolicy(p, workloadId, keyId)`, `aiWorkloadUsage(p, workloadId)`; hooks `useAIGateway(): boolean`, `useAIGatewayStatus()`, `useAIWorkloads()`, `useCreateAIWorkload()`, `useUpdateAIWorkload()`, `useDeleteAIWorkload()`, `useAIGatewayKeys(workloadId)`, `useCreateAIGatewayKey(workloadId)`, `useRevokeAIGatewayKey(workloadId)`, `useRotateAIGatewayKey(workloadId)`, `useAIGatewayPolicy(workloadId, keyId)`, `useSetAIGatewayPolicy(workloadId, keyId)`, `useAIWorkloadUsage(workloadId)`.

- [ ] **Step 1: Types**

Append to `ui/src/lib/api-types.ts` (after the `AIToolsResponse` block), and add `aiGateway?: boolean;` to `CapabilitiesResponse` with the comment `// Whether the gateway management routes exist (aiGateway.enabled + ai module).`:

```ts
// --- AI gateway (design/2026-09-22-ai-gateway.md) ---------------------------

export interface AIGatewayStatus {
  kind: string;
  reachable: boolean;
  version?: string;
  message?: string;
  inferenceUrl: string;
  singleReplica: boolean;
  contentLogging: boolean;
}

export type AIWorkloadKind = "application" | "agent" | "runner";

export interface AIWorkload {
  id: string;
  project: string;
  name: string;
  kind: AIWorkloadKind;
  owner?: string;
  environment?: string;
  createdBy?: string;
  createdAt: string;
  updatedAt: string;
}

export interface AIWorkloadsResponse {
  workloads: AIWorkload[];
}

export interface AIWorkloadRequest {
  name: string;
  kind: AIWorkloadKind;
  owner: string;
  environment: string;
}

// nulls/undefined mean "no limit". Budgets are monthly, in USD, enforced by
// the gateway; the hub keeps no copy.
export interface AIPolicy {
  allowedModels: string[];
  monthlyBudgetUsd?: number;
  requestsPerMinute?: number;
  tokensPerMinute?: number;
}

export type AIGatewayKeyState = "active" | "revoked";

// Metadata only; the raw secret appears exactly once in CreatedAIGatewayKey.
export interface AIGatewayKey {
  id: string;
  workloadId: string;
  name: string;
  prefix: string;
  state: AIGatewayKeyState;
  expiresAt?: string;
  createdBy?: string;
  createdAt: string;
  updatedAt: string;
}

export interface AIGatewayKeysResponse {
  keys: AIGatewayKey[];
}

export interface CreateAIGatewayKeyRequest {
  name: string;
  expiresInDays?: number;
  policy: AIPolicy;
}

export interface CreatedAIGatewayKey extends AIGatewayKey {
  key: string; // shown once
  policy: AIPolicy;
}

export interface AIKeyUsage {
  keyId: string;
  name: string;
  spentUsd: number;
  budgetUsd?: number;
  error?: string;
}

export interface AIWorkloadUsage {
  keys: AIKeyUsage[];
  source: "gateway";
}
```

- [ ] **Step 2: Query keys and capability hook**

In `ui/src/lib/query-keys.ts`, after the `aiTools` key:

```ts
  aiGateway: (p: string) => [p, "ai", "gateway"] as const,
  aiWorkloads: (p: string) => [p, "ai", "workloads"] as const,
  aiGatewayKeys: (p: string, workloadId: string) =>
    [p, "ai", "workloads", workloadId, "keys"] as const,
  aiGatewayPolicy: (p: string, workloadId: string, keyId: string) =>
    [p, "ai", "workloads", workloadId, "keys", keyId, "policy"] as const,
  aiWorkloadUsage: (p: string, workloadId: string) =>
    [p, "ai", "workloads", workloadId, "usage"] as const,
```

Append to `ui/src/hooks/use-capabilities.ts`:

```ts
// Whether the AI gateway management routes exist (chart flag
// aiGateway.enabled with the ai module). Same default as the collection
// control plane: management tabs must not appear unless the hub says so.
export function useAIGateway(): boolean {
  const { data } = useCapabilities();
  return data?.aiGateway ?? false;
}
```

- [ ] **Step 3: Data hooks**

`ui/src/hooks/use-ai-gateway.ts`:

```ts
"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiDelete, apiGet, apiPost, apiPut } from "@/lib/api";
import { useProject } from "@/lib/project-context";
import { queryKeys } from "@/lib/query-keys";
import type {
  AIGatewayKeysResponse,
  AIGatewayStatus,
  AIPolicy,
  AIWorkload,
  AIWorkloadRequest,
  AIWorkloadUsage,
  AIWorkloadsResponse,
  CreateAIGatewayKeyRequest,
  CreatedAIGatewayKey,
} from "@/lib/api-types";

// Every call carries the project header: the hub authorizes each route on
// THAT project (a grant on it), never on a global role.
const base = "/api/v1/ai";

export function useAIGatewayStatus() {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiGateway(project),
    queryFn: () => apiGet<AIGatewayStatus>(`${base}/gateway`, undefined, { project }),
    staleTime: 30_000,
  });
}

export function useAIWorkloads() {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiWorkloads(project),
    queryFn: () => apiGet<AIWorkloadsResponse>(`${base}/workloads`, undefined, { project }),
  });
}

function useInvalidate(keys: (p: string) => readonly unknown[]) {
  const qc = useQueryClient();
  const { project } = useProject();
  return () => {
    void qc.invalidateQueries({ queryKey: keys(project) });
  };
}

export function useCreateAIWorkload() {
  const { project } = useProject();
  const invalidate = useInvalidate(queryKeys.aiWorkloads);
  return useMutation({
    mutationFn: (input: AIWorkloadRequest) =>
      apiPost<AIWorkload>(`${base}/workloads`, input, { project }),
    onSuccess: invalidate,
  });
}

export function useUpdateAIWorkload() {
  const { project } = useProject();
  const invalidate = useInvalidate(queryKeys.aiWorkloads);
  return useMutation({
    mutationFn: ({ id, ...input }: AIWorkloadRequest & { id: string }) =>
      apiPut<AIWorkload>(`${base}/workloads/${encodeURIComponent(id)}`, input, { project }),
    onSuccess: invalidate,
  });
}

export function useDeleteAIWorkload() {
  const { project } = useProject();
  const invalidate = useInvalidate(queryKeys.aiWorkloads);
  return useMutation({
    mutationFn: (id: string) =>
      apiDelete(`${base}/workloads/${encodeURIComponent(id)}`, { project }),
    onSuccess: invalidate,
  });
}

export function useAIGatewayKeys(workloadId: string | null) {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiGatewayKeys(project, workloadId ?? ""),
    queryFn: () =>
      apiGet<AIGatewayKeysResponse>(`${base}/workloads/${encodeURIComponent(workloadId ?? "")}/keys`, undefined, { project }),
    enabled: !!workloadId,
  });
}

function useInvalidateKeys(workloadId: string) {
  const qc = useQueryClient();
  const { project } = useProject();
  return () => {
    void qc.invalidateQueries({ queryKey: queryKeys.aiGatewayKeys(project, workloadId) });
    void qc.invalidateQueries({ queryKey: queryKeys.aiWorkloadUsage(project, workloadId) });
  };
}

// Create returns the raw key exactly once; the caller shows it in a reveal
// panel and never stores it.
export function useCreateAIGatewayKey(workloadId: string) {
  const { project } = useProject();
  const invalidate = useInvalidateKeys(workloadId);
  return useMutation({
    mutationFn: (input: CreateAIGatewayKeyRequest) =>
      apiPost<CreatedAIGatewayKey>(`${base}/workloads/${encodeURIComponent(workloadId)}/keys`, input, { project }),
    onSuccess: invalidate,
  });
}

export function useRevokeAIGatewayKey(workloadId: string) {
  const { project } = useProject();
  const invalidate = useInvalidateKeys(workloadId);
  return useMutation({
    mutationFn: (keyId: string) =>
      apiDelete(`${base}/workloads/${encodeURIComponent(workloadId)}/keys/${encodeURIComponent(keyId)}`, { project }),
    onSuccess: invalidate,
  });
}

export function useRotateAIGatewayKey(workloadId: string) {
  const { project } = useProject();
  const invalidate = useInvalidateKeys(workloadId);
  return useMutation({
    mutationFn: (keyId: string) =>
      apiPost<CreatedAIGatewayKey>(`${base}/workloads/${encodeURIComponent(workloadId)}/keys/${encodeURIComponent(keyId)}/rotate`, {}, { project }),
    onSuccess: invalidate,
  });
}

export function useAIGatewayPolicy(workloadId: string, keyId: string | null) {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiGatewayPolicy(project, workloadId, keyId ?? ""),
    queryFn: () =>
      apiGet<AIPolicy>(`${base}/workloads/${encodeURIComponent(workloadId)}/keys/${encodeURIComponent(keyId ?? "")}/policy`, undefined, { project }),
    enabled: !!keyId,
  });
}

export function useSetAIGatewayPolicy(workloadId: string, keyId: string) {
  const qc = useQueryClient();
  const { project } = useProject();
  return useMutation({
    mutationFn: (policy: AIPolicy) =>
      apiPut<AIPolicy>(`${base}/workloads/${encodeURIComponent(workloadId)}/keys/${encodeURIComponent(keyId)}/policy`, policy, { project }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.aiGatewayPolicy(project, workloadId, keyId) });
      void qc.invalidateQueries({ queryKey: queryKeys.aiWorkloadUsage(project, workloadId) });
    },
  });
}

export function useAIWorkloadUsage(workloadId: string | null) {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiWorkloadUsage(project, workloadId ?? ""),
    queryFn: () =>
      apiGet<AIWorkloadUsage>(`${base}/workloads/${encodeURIComponent(workloadId ?? "")}/usage`, undefined, { project }),
    enabled: !!workloadId,
    refetchInterval: 30_000,
  });
}
```

If `apiPost`/`apiPut`/`apiDelete` in `ui/src/lib/api.ts` do not accept a third `{ project }` option the way `apiGet` does, add it there with the same `X-Avuru-Tenant` rule (omitted for `default`) — the ingest-key hooks work without it only because that admin route is not project-scoped.

- [ ] **Step 4: Typecheck and commit**

Run: `cd ui && PATH=~/.nvm/versions/node/v22.23.2/bin:$PATH npm run lint && npx tsc --noEmit`
Expected: clean.

```bash
git add ui/src/lib/api-types.ts ui/src/lib/query-keys.ts ui/src/hooks/use-capabilities.ts ui/src/hooks/use-ai-gateway.ts
git commit -S -m "feat(ui): AI gateway types, query keys and hooks"
```

---

### Task 8: UI — the Workloads and Access & budgets tabs, Playwright spec

**Files:**
- Modify: `ui/src/components/ai/ai-screen.tsx` (rename the existing body to `AIUsageView`, add tabs)
- Create: `ui/src/components/ai/ai-usage-view.tsx` (the moved body), `ai-workloads-tab.tsx`, `ai-access-tab.tsx`, `ai-key-panel.tsx`, `ai-policy-form.tsx`
- Create: `ui/e2e/ai-gateway.spec.ts`

Before writing any of these: **invoke the `frontend-design` skill**, then follow its guidance for the tables, forms and reveal panel; after building, run the UX checklist and look at the rendered screen (`next dev -p 3005` against a stubbed or real hub).

**Interfaces:**
- Consumes: Task 7 hooks and types; `Tabs` (`@/components/ui/tabs`), `Card`/`CardHeader`/`CardTitle`, `Button` (variants `primary|secondary|ghost|danger`, sizes `sm|md`), `CopyButton`, `EmptyState`, `useAuth().canAdminister` is NOT the gate here — writes are project-admin; the tabs render for every viewer and the hub answers 403 to a non-admin write, which the form shows.
- Produces: data-testids `ai-tabs`, `ai-workloads`, `ai-workload-form`, `ai-keys`, `ai-key-secret`, `ai-policy-form`, `ai-gateway-error`.

- [ ] **Step 1: Failing Playwright spec**

`ui/e2e/ai-gateway.spec.ts`:

```ts
import { test, expect, type Page } from "@playwright/test";

// AI gateway management tabs (design/2026-09-22-ai-gateway.md, plan 3).
// Self-contained via route interception, in the style of ingest-keys.spec.ts:
// the properties are (1) the tabs exist only under the capability, (2) the
// raw key is shown exactly once and never by the list, (3) an upstream
// failure is reported as the gateway's own message.

const RAW_KEY = "sk-bf-e2e-raw-key-0123456789abcdef";

async function stubBase(page: Page, aiGateway: boolean) {
  await page.route("**/api/v1/capabilities", (route) =>
    route.fulfill({ json: { version: "test", modules: ["core", "ai"], aiGateway } }),
  );
  await page.route("**/api/v1/auth/me", (route) =>
    route.fulfill({
      json: {
        user: { id: "padmin", email: "padmin", name: "Payments admin", anonymous: false },
        grants: [{ scope: "payments", role: "admin" }],
      },
    }),
  );
  await page.route("**/api/v1/projects", (route) =>
    route.fulfill({ json: { projects: [{ id: "payments", label: "Payments", source: "db", editable: true }] } }),
  );
  await page.route("**/api/v1/ai/models**", (route) =>
    route.fulfill({ json: { models: [], total: { calls: 0, inputTokens: 0, outputTokens: 0 }, priced: false } }),
  );
  await page.route("**/api/v1/ai/callers**", (route) => route.fulfill({ json: { callers: [] } }));
  await page.route("**/api/v1/ai/tools**", (route) => route.fulfill({ json: { tools: [] } }));
  await page.route("**/api/v1/ai/gateway", (route) =>
    route.fulfill({ json: { kind: "bifrost", reachable: true, inferenceUrl: "http://ai-gateway:8080", singleReplica: true, contentLogging: false } }),
  );
}

type Workload = { id: string; project: string; name: string; kind: string; createdAt: string; updatedAt: string };
type Key = { id: string; workloadId: string; name: string; prefix: string; state: string; createdAt: string; updatedAt: string };

async function stubGateway(page: Page, opts: { createKeyStatus?: number } = {}) {
  const workloads: Workload[] = [];
  const keys: Key[] = [];
  const now = new Date("2026-09-22T10:00:00Z").toISOString();

  await page.route("**/api/v1/ai/workloads/*/keys/*/policy", (route) =>
    route.fulfill({ json: { allowedModels: ["gpt-4o"], monthlyBudgetUsd: 25 } }),
  );
  await page.route("**/api/v1/ai/workloads/*/usage", (route) =>
    route.fulfill({ json: { keys: keys.filter((k) => k.state === "active").map((k) => ({ keyId: k.id, name: k.name, spentUsd: 1.5, budgetUsd: 25 })), source: "gateway" } }),
  );
  await page.route("**/api/v1/ai/workloads/*/keys/*", async (route) => {
    if (route.request().method() === "DELETE") {
      const id = decodeURIComponent(route.request().url().split("/").pop() as string);
      const k = keys.find((x) => x.id === id);
      if (k) k.state = "revoked";
      return route.fulfill({ status: 204, body: "" });
    }
    return route.fallback();
  });
  await page.route("**/api/v1/ai/workloads/*/keys", async (route) => {
    if (route.request().method() === "POST") {
      if (opts.createKeyStatus && opts.createKeyStatus !== 201) {
        return route.fulfill({ status: opts.createKeyStatus, json: { error: { code: opts.createKeyStatus, message: "AI gateway refused the operation (500): disk full" } } });
      }
      const body = route.request().postDataJSON() as { name: string };
      const workloadId = route.request().url().split("/").slice(-2)[0];
      const k: Key = { id: "key-" + body.name, workloadId, name: body.name, prefix: RAW_KEY.slice(0, 12), state: "active", createdAt: now, updatedAt: now };
      keys.push(k);
      return route.fulfill({ status: 201, json: { ...k, key: RAW_KEY, policy: { allowedModels: [] } } });
    }
    return route.fulfill({ json: { keys } });
  });
  await page.route("**/api/v1/ai/workloads", async (route) => {
    if (route.request().method() === "POST") {
      const body = route.request().postDataJSON() as { name: string; kind: string };
      const w: Workload = { id: "wl-" + body.name, project: "payments", name: body.name, kind: body.kind, createdAt: now, updatedAt: now };
      workloads.push(w);
      return route.fulfill({ status: 201, json: w });
    }
    return route.fulfill({ json: { workloads } });
  });
  return { workloads, keys };
}

test.describe("AI gateway management", () => {
  test("tabs are absent without the capability", async ({ page }) => {
    await stubBase(page, false);
    await page.goto("/ai?project=payments");
    await expect(page.getByTestId("ai-tabs")).toHaveCount(0);
  });

  test("register a workload, issue a key shown once, revoke it", async ({ page }) => {
    await stubBase(page, true);
    await stubGateway(page);
    await page.goto("/ai?project=payments");

    await page.getByRole("tab", { name: "Workloads" }).click();
    await expect(page.getByText("No workloads registered", { exact: false })).toBeVisible();
    await page.getByPlaceholder("checkout-agent").fill("checkout-agent");
    await page.getByLabel("Kind").selectOption("agent");
    await page.getByRole("button", { name: "Register" }).click();
    await expect(page.getByTestId("ai-workloads")).toContainText("checkout-agent");

    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-checkout-agent");
    await page.getByPlaceholder("prod").fill("prod");
    await page.getByRole("button", { name: "Issue key" }).click();

    const secret = page.getByTestId("ai-key-secret");
    await expect(secret).toHaveText(RAW_KEY);
    await page.getByRole("button", { name: "Done" }).click();
    await expect(page.getByTestId("ai-key-secret")).toHaveCount(0);
    await expect(page.getByTestId("ai-keys")).toContainText(RAW_KEY.slice(0, 12));
    await expect(page.getByText(RAW_KEY)).toHaveCount(0);

    await page.getByRole("button", { name: "Revoke" }).click();
    await page.getByRole("button", { name: "Revoke" }).click();
    await expect(page.getByTestId("ai-keys")).toContainText("revoked");
  });

  test("an upstream failure is reported in the gateway's words", async ({ page }) => {
    await stubBase(page, true);
    const s = await stubGateway(page, { createKeyStatus: 502 });
    s.workloads.push({ id: "wl-x", project: "payments", name: "x", kind: "agent", createdAt: "2026-09-22T10:00:00Z", updatedAt: "2026-09-22T10:00:00Z" });
    await page.goto("/ai?project=payments");
    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-x");
    await page.getByPlaceholder("prod").fill("prod");
    await page.getByRole("button", { name: "Issue key" }).click();
    await expect(page.getByTestId("ai-gateway-error")).toContainText("disk full");
  });
});
```

Run: `cd ui && PATH=~/.nvm/versions/node/v22.23.2/bin:$PATH npx playwright test ai-gateway --project=chromium` (against `next dev -p 3005` with `AVURUOPS_BASE_URL=http://localhost:3005`, anonymous auth ON as the harness memory notes).
Expected: FAIL — no tabs.

- [ ] **Step 2: Split the screen and add tabs**

Move everything currently inside `AIScreen` in `ai-screen.tsx` (the whole function body plus the private components `ToolsCard`, `ToolRow`, `ContentWarning`, `Coverage`, `ModelRow`, `CallerRow`, `Stat`, `money`, `compact`) into `ui/src/components/ai/ai-usage-view.tsx` as `export function AIUsageView()` — a mechanical move, no behaviour change; the existing `ai.spec.ts` must still pass.

New `ui/src/components/ai/ai-screen.tsx`:

```tsx
"use client";

import { useState } from "react";
import { Tabs } from "@/components/ui/tabs";
import { useAIGateway } from "@/hooks/use-capabilities";
import { AIUsageView } from "./ai-usage-view";
import { AIWorkloadsTab } from "./ai-workloads-tab";
import { AIAccessTab } from "./ai-access-tab";

type Tab = "usage" | "workloads" | "access";

// AI observability, and — when this install runs the bundled gateway —
// its management. The Usage view is unchanged for every install; the two
// management tabs exist only under capabilities.aiGateway, so a
// telemetry-only install never sees controls its hub would 404.
export function AIScreen() {
  const gateway = useAIGateway();
  const [tab, setTab] = useState<Tab>("usage");
  if (!gateway) return <AIUsageView />;
  return (
    <div className="flex flex-col gap-5">
      <Tabs<Tab>
        className="[&_[role=tab]]:min-h-11"
        items={[
          { value: "usage", label: "Usage" },
          { value: "workloads", label: "Workloads" },
          { value: "access", label: "Access & budgets" },
        ]}
        value={tab}
        onChange={setTab}
      />
      <div data-testid="ai-tabs" hidden />
      {tab === "usage" && <AIUsageView />}
      {tab === "workloads" && <AIWorkloadsTab />}
      {tab === "access" && <AIAccessTab />}
    </div>
  );
}
```

(`data-testid="ai-tabs"` is a hidden marker so the spec can assert presence without depending on the tab list's markup; the `min-h-11` class brings the tab buttons to the 44 px touch target the checklist asks for — if the shared `Tabs` component is short of it for everyone, fix it there instead.)

- [ ] **Step 3: Workloads tab**

`ui/src/components/ai/ai-workloads-tab.tsx`:

```tsx
"use client";

import { useState } from "react";
import { Bot } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty-state";
import { ApiError } from "@/lib/api";
import type { AIWorkload, AIWorkloadKind } from "@/lib/api-types";
import { useAIGatewayStatus, useAIWorkloads, useCreateAIWorkload, useDeleteAIWorkload } from "@/hooks/use-ai-gateway";

const inputClass =
  "h-11 w-full rounded-lg border border-neutral bg-base-100 px-3 text-sm focus-visible:outline-2 focus-visible:outline-primary";

export function errMessage(e: unknown, fallback: string): string {
  return e instanceof ApiError ? e.message : fallback;
}

export function AIWorkloadsTab() {
  const status = useAIGatewayStatus();
  const workloads = useAIWorkloads();
  const rows = workloads.data?.workloads ?? [];
  return (
    <div className="flex flex-col gap-5">
      <GatewayBanner reachable={status.data?.reachable} message={status.data?.message} inferenceUrl={status.data?.inferenceUrl} />
      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>Workloads</CardTitle>
          <span className="text-xs text-muted">applications, agents and runners this project registered</span>
        </CardHeader>
        {rows.length === 0 ? (
          <EmptyState icon={Bot} title="No workloads registered">
            Register an application, agent or runner below. Each one gets its own gateway keys, budget and model allowlist.
          </EmptyState>
        ) : (
          <div className="overflow-x-auto">
            <table className="table-dense w-full text-sm" data-testid="ai-workloads">
              <thead>
                <tr className="border-y border-neutral text-left">
                  <th>Name</th><th>Kind</th><th>Owner</th><th>Environment</th><th className="text-right">Registered</th><th />
                </tr>
              </thead>
              <tbody>
                {rows.map((w) => <WorkloadRow key={w.id} w={w} />)}
              </tbody>
            </table>
          </div>
        )}
        <RegisterForm />
      </Card>
    </div>
  );
}

function GatewayBanner({ reachable, message, inferenceUrl }: { reachable?: boolean; message?: string; inferenceUrl?: string }) {
  if (reachable === undefined) return null;
  return (
    <div className={reachable ? "rounded-lg border border-neutral p-3 text-xs" : "rounded-lg border border-error/50 bg-error/10 p-3 text-xs"} data-testid="ai-gateway-status">
      {reachable ? (
        <>Gateway reachable · applications call <span className="font-mono">{inferenceUrl}</span> · one replica, budgets enforced by the gateway</>
      ) : (
        <>Gateway unreachable: {message}. Keys and budgets already issued keep working; management is paused until it is back.</>
      )}
    </div>
  );
}

function WorkloadRow({ w }: { w: AIWorkload }) {
  const del = useDeleteAIWorkload();
  const [confirm, setConfirm] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function remove() {
    setError(null);
    try {
      await del.mutateAsync(w.id);
    } catch (e) {
      setError(errMessage(e, "Failed to delete"));
      setConfirm(false);
    }
  }
  return (
    <tr className="border-b border-neutral/50 last:border-0">
      <td className="font-medium">{w.name}</td>
      <td>{w.kind}</td>
      <td className="text-base-content/70">{w.owner || "—"}</td>
      <td className="text-base-content/70">{w.environment || "—"}</td>
      <td className="text-right text-base-content/60">{new Date(w.createdAt).toLocaleDateString()}</td>
      <td className="text-right">
        {confirm ? (
          <span className="inline-flex gap-2">
            <Button type="button" variant="danger" size="sm" onClick={remove} disabled={del.isPending}>Delete</Button>
            <Button type="button" variant="ghost" size="sm" onClick={() => setConfirm(false)}>Cancel</Button>
          </span>
        ) : (
          <Button type="button" variant="ghost" size="sm" onClick={() => setConfirm(true)}>Delete</Button>
        )}
        {error && <div className="text-xs text-error" data-testid="ai-gateway-error">{error}</div>}
      </td>
    </tr>
  );
}

function RegisterForm() {
  const create = useCreateAIWorkload();
  const [name, setName] = useState("");
  const [kind, setKind] = useState<AIWorkloadKind>("application");
  const [owner, setOwner] = useState("");
  const [environment, setEnvironment] = useState("");
  const [error, setError] = useState<string | null>(null);
  async function submit() {
    setError(null);
    try {
      await create.mutateAsync({ name: name.trim(), kind, owner: owner.trim(), environment: environment.trim() });
      setName(""); setOwner(""); setEnvironment("");
    } catch (e) {
      setError(errMessage(e, "Failed to register"));
    }
  }
  return (
    <form className="grid gap-3 border-t border-neutral p-4 sm:grid-cols-5" data-testid="ai-workload-form"
      onSubmit={(e) => { e.preventDefault(); void submit(); }}>
      <label className="flex flex-col gap-1 text-sm sm:col-span-2">Name
        <input className={inputClass} value={name} maxLength={200} placeholder="checkout-agent" onChange={(e) => setName(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Kind
        <select className={inputClass} value={kind} onChange={(e) => setKind(e.target.value as AIWorkloadKind)}>
          <option value="application">application</option>
          <option value="agent">agent</option>
          <option value="runner">runner</option>
        </select>
      </label>
      <label className="flex flex-col gap-1 text-sm">Owner
        <input className={inputClass} value={owner} maxLength={200} placeholder="team-payments" onChange={(e) => setOwner(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Environment
        <input className={inputClass} value={environment} maxLength={200} placeholder="prod" onChange={(e) => setEnvironment(e.target.value)} />
      </label>
      <div className="sm:col-span-5 flex items-center gap-3">
        <Button type="submit" variant="primary" size="sm" disabled={create.isPending || name.trim() === ""}>Register</Button>
        {error && <span className="text-xs text-error" data-testid="ai-gateway-error">{error}</span>}
      </div>
    </form>
  );
}
```

- [ ] **Step 4: Access & budgets tab, key panel, policy form**

`ui/src/components/ai/ai-policy-form.tsx`:

```tsx
"use client";

import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import type { AIPolicy } from "@/lib/api-types";

const inputClass =
  "h-11 w-full rounded-lg border border-neutral bg-base-100 px-3 text-sm focus-visible:outline-2 focus-visible:outline-primary";

function num(v: string): number | undefined {
  const n = Number(v);
  return v.trim() === "" || !Number.isFinite(n) ? undefined : n;
}

// One form for create and edit. Empty fields mean "no limit"; the gateway,
// not the hub, enforces whatever is set. Budgets are monthly, in USD, and a
// request already running when the limit is reached may finish past it.
export function AIPolicyForm({
  value, onSubmit, submitLabel, pending, inline,
}: { value: AIPolicy; onSubmit: (p: AIPolicy) => void; submitLabel: string; pending?: boolean; inline?: boolean }) {
  const [models, setModels] = useState(value.allowedModels.join(", "));
  const [budget, setBudget] = useState(value.monthlyBudgetUsd?.toString() ?? "");
  const [rpm, setRpm] = useState(value.requestsPerMinute?.toString() ?? "");
  const [tpm, setTpm] = useState(value.tokensPerMinute?.toString() ?? "");
  useEffect(() => {
    setModels(value.allowedModels.join(", "));
    setBudget(value.monthlyBudgetUsd?.toString() ?? "");
    setRpm(value.requestsPerMinute?.toString() ?? "");
    setTpm(value.tokensPerMinute?.toString() ?? "");
  }, [value]);
  function submit() {
    onSubmit({
      allowedModels: models.split(",").map((m) => m.trim()).filter(Boolean),
      monthlyBudgetUsd: num(budget),
      requestsPerMinute: num(rpm),
      tokensPerMinute: num(tpm),
    });
  }
  return (
    <div className={inline ? "grid gap-3 sm:grid-cols-4" : "grid gap-3 sm:grid-cols-2"} data-testid="ai-policy-form">
      <label className="flex flex-col gap-1 text-sm sm:col-span-2">Allowed models
        <input className={inputClass} value={models} placeholder="gpt-4o-mini, claude-sonnet-4-5 (empty = any)" onChange={(e) => setModels(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Monthly budget (USD)
        <input className={inputClass} inputMode="decimal" value={budget} placeholder="no limit" onChange={(e) => setBudget(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Requests / minute
        <input className={inputClass} inputMode="numeric" value={rpm} placeholder="no limit" onChange={(e) => setRpm(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Tokens / minute
        <input className={inputClass} inputMode="numeric" value={tpm} placeholder="no limit" onChange={(e) => setTpm(e.target.value)} />
      </label>
      <div className="flex items-end">
        <Button type="button" variant="primary" size="sm" onClick={submit} disabled={pending}>{submitLabel}</Button>
      </div>
    </div>
  );
}
```

`ui/src/components/ai/ai-key-panel.tsx`:

```tsx
"use client";

import { useState } from "react";
import { TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import type { AIGatewayKey, AIPolicy, CreatedAIGatewayKey } from "@/lib/api-types";
import { useCreateAIGatewayKey, useRevokeAIGatewayKey, useRotateAIGatewayKey, useAIGatewayPolicy, useSetAIGatewayPolicy } from "@/hooks/use-ai-gateway";
import { AIPolicyForm } from "./ai-policy-form";
import { errMessage } from "./ai-workloads-tab";

const inputClass =
  "h-11 w-full rounded-lg border border-neutral bg-base-100 px-3 text-sm focus-visible:outline-2 focus-visible:outline-primary";

// RevealPanel shows the raw key ONCE. The hub stores only a prefix and the
// gateway's id, so there is no second chance — the copy affordance and the
// warning are prominent, as on the ingest-key card.
export function RevealPanel({ created, inferenceUrl, onDone }: { created: CreatedAIGatewayKey; inferenceUrl?: string; onDone: () => void }) {
  return (
    <div className="flex flex-col gap-2 rounded-lg border border-warning/50 bg-warning/10 p-3">
      <p className="flex items-start gap-2 text-xs text-base-content/80">
        <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" aria-hidden />
        Copy this key now — it is shown once and cannot be recovered. Send it as the{" "}
        <span className="font-mono">x-bf-vk</span> header to{" "}
        <span className="font-mono">{inferenceUrl ?? "the gateway"}</span>.
      </p>
      <div className="flex items-center gap-2 rounded-lg border border-neutral bg-base-100 p-2">
        <code className="min-w-0 flex-1 truncate font-mono text-xs" data-testid="ai-key-secret">{created.key}</code>
        <CopyButton value={created.key} label="Copy" ariaLabel="Copy gateway key" />
      </div>
      <div><Button type="button" variant="secondary" size="sm" onClick={onDone}>Done</Button></div>
    </div>
  );
}

export function IssueKeyForm({ workloadId, onCreated }: { workloadId: string; onCreated: (k: CreatedAIGatewayKey) => void }) {
  const create = useCreateAIGatewayKey(workloadId);
  const [name, setName] = useState("");
  const [days, setDays] = useState("");
  const [error, setError] = useState<string | null>(null);
  async function submit(policy: AIPolicy) {
    setError(null);
    try {
      const d = Number(days);
      const res = await create.mutateAsync({ name: name.trim(), expiresInDays: days.trim() === "" || !Number.isFinite(d) ? undefined : d, policy });
      onCreated(res);
      setName(""); setDays("");
    } catch (e) {
      setError(errMessage(e, "Failed to issue key"));
    }
  }
  return (
    <div className="flex flex-col gap-3 border-t border-neutral pt-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="flex flex-col gap-1 text-sm">Key name
          <input className={inputClass} value={name} maxLength={200} placeholder="prod" onChange={(e) => setName(e.target.value)} />
        </label>
        <label className="flex flex-col gap-1 text-sm">Expires in (days)
          <input className={inputClass} inputMode="numeric" value={days} placeholder="never" onChange={(e) => setDays(e.target.value)} />
        </label>
      </div>
      <AIPolicyForm value={{ allowedModels: [] }} onSubmit={submit} submitLabel="Issue key" pending={create.isPending || name.trim() === ""} inline />
      {error && <p className="text-xs text-error" data-testid="ai-gateway-error">{error}</p>}
    </div>
  );
}

export function KeyRow({ k, workloadId, inferenceUrl, onCreated }: { k: AIGatewayKey; workloadId: string; inferenceUrl?: string; onCreated: (k: CreatedAIGatewayKey) => void }) {
  const revoke = useRevokeAIGatewayKey(workloadId);
  const rotate = useRotateAIGatewayKey(workloadId);
  const [confirm, setConfirm] = useState(false);
  const [editing, setEditing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const policy = useAIGatewayPolicy(workloadId, editing ? k.id : null);
  const setPolicy = useSetAIGatewayPolicy(workloadId, k.id);
  const active = k.state === "active";
  async function run(fn: () => Promise<unknown>, fallback: string) {
    setError(null);
    try { await fn(); } catch (e) { setError(errMessage(e, fallback)); setConfirm(false); }
  }
  return (
    <li className="flex flex-col gap-2 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate text-sm font-medium">{k.name} <span className="ml-1 rounded bg-base-300 px-1.5 text-[11px] uppercase tracking-wide">{k.state}</span></span>
          <span className="text-xs text-muted"><span className="font-mono">{k.prefix}…</span> · created {new Date(k.createdAt).toLocaleDateString()}{k.expiresAt ? ` · expires ${new Date(k.expiresAt).toLocaleDateString()}` : ""}</span>
        </div>
        {active && (
          <div className="flex flex-wrap gap-2">
            <Button type="button" variant="ghost" size="sm" onClick={() => setEditing((v) => !v)}>Policy</Button>
            <Button type="button" variant="ghost" size="sm" disabled={rotate.isPending} onClick={() => run(async () => onCreated(await rotate.mutateAsync(k.id)), "Failed to rotate")}>Rotate</Button>
            {confirm ? (
              <>
                <Button type="button" variant="danger" size="sm" disabled={revoke.isPending} onClick={() => run(() => revoke.mutateAsync(k.id), "Failed to revoke")}>Revoke</Button>
                <Button type="button" variant="ghost" size="sm" onClick={() => setConfirm(false)}>Cancel</Button>
              </>
            ) : (
              <Button type="button" variant="ghost" size="sm" onClick={() => setConfirm(true)}>Revoke</Button>
            )}
          </div>
        )}
      </div>
      {editing && policy.data && (
        <AIPolicyForm value={policy.data} submitLabel="Save policy" pending={setPolicy.isPending}
          onSubmit={(p) => run(async () => { await setPolicy.mutateAsync(p); setEditing(false); }, "Failed to save policy")} />
      )}
      {error && <p className="text-xs text-error" data-testid="ai-gateway-error">{error}</p>}
    </li>
  );
}
```

`ui/src/components/ai/ai-access-tab.tsx`:

```tsx
"use client";

import { useState } from "react";
import { KeyRound } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import type { CreatedAIGatewayKey } from "@/lib/api-types";
import { useAIGatewayKeys, useAIGatewayStatus, useAIWorkloadUsage, useAIWorkloads } from "@/hooks/use-ai-gateway";
import { IssueKeyForm, KeyRow, RevealPanel } from "./ai-key-panel";

const selectClass =
  "h-11 w-full rounded-lg border border-neutral bg-base-100 px-3 text-sm focus-visible:outline-2 focus-visible:outline-primary sm:max-w-sm";

// Keys, policies and gateway-accounted spend for one workload at a time.
// "Gateway-accounted" is the gateway's own number — labelled apart from the
// estimate the Usage tab computes from declared rates, and from anything RTK
// reports; three numbers, three labels.
export function AIAccessTab() {
  const workloads = useAIWorkloads();
  const status = useAIGatewayStatus();
  const [workloadId, setWorkloadId] = useState<string>("");
  const keys = useAIGatewayKeys(workloadId || null);
  const usage = useAIWorkloadUsage(workloadId || null);
  const [revealed, setRevealed] = useState<CreatedAIGatewayKey | null>(null);
  const rows = keys.data?.keys ?? [];
  return (
    <div className="flex flex-col gap-5">
      <label className="flex flex-col gap-1 text-sm">Workload
        <select className={selectClass} value={workloadId} onChange={(e) => { setWorkloadId(e.target.value); setRevealed(null); }}>
          <option value="">Choose a workload…</option>
          {(workloads.data?.workloads ?? []).map((w) => <option key={w.id} value={w.id}>{w.name} · {w.kind}</option>)}
        </select>
      </label>
      {workloadId && (
        <Card className="overflow-hidden">
          <CardHeader>
            <CardTitle><span className="inline-flex items-center gap-2"><KeyRound className="h-4 w-4 text-base-content/60" aria-hidden />Gateway keys</span></CardTitle>
            <span className="text-xs text-muted">the raw key is shown once · budgets are enforced by the gateway, not the hub</span>
          </CardHeader>
          <div className="flex flex-col gap-3 border-t border-neutral p-4">
            {revealed && <RevealPanel created={revealed} inferenceUrl={status.data?.inferenceUrl} onDone={() => setRevealed(null)} />}
            {rows.length === 0 ? (
              <p className="text-xs text-base-content/45">No keys yet. Issue one below.</p>
            ) : (
              <ul className="flex flex-col divide-y divide-neutral rounded-lg border border-neutral" data-testid="ai-keys">
                {rows.map((k) => <KeyRow key={k.id} k={k} workloadId={workloadId} inferenceUrl={status.data?.inferenceUrl} onCreated={setRevealed} />)}
              </ul>
            )}
            <IssueKeyForm workloadId={workloadId} onCreated={setRevealed} />
          </div>
          <div className="border-t border-neutral p-4">
            <h3 className="text-xs font-semibold uppercase tracking-wider text-muted">Gateway-accounted spend this month</h3>
            {(usage.data?.keys ?? []).length === 0 ? (
              <p className="mt-1 text-xs text-base-content/45">No active keys.</p>
            ) : (
              <ul className="mt-2 flex flex-col gap-1 text-sm" data-testid="ai-usage">
                {usage.data!.keys.map((u) => (
                  <li key={u.keyId} className="flex flex-wrap justify-between gap-2">
                    <span>{u.name}</span>
                    {u.error ? <span className="text-xs text-error">{u.error}</span>
                      : <span className="font-mono">{u.spentUsd.toFixed(4)} USD{u.budgetUsd !== undefined ? ` of ${u.budgetUsd} USD` : ""}</span>}
                  </li>
                ))}
              </ul>
            )}
            <p className="mt-2 text-xs text-base-content/60">The gateway's own accounting. A request already running when a budget is reached may finish past it; the overrun shows here.</p>
          </div>
        </Card>
      )}
    </div>
  );
}
```

- [ ] **Step 5: Run the spec, the old AI spec, lint and build**

Run:
```bash
cd ui && export PATH=~/.nvm/versions/node/v22.23.2/bin:$PATH && npm run lint && npm run build && \
AVURUOPS_BASE_URL=http://localhost:3005 npx playwright test ai-gateway ai.spec --project=chromium
```
Expected: lint clean, build succeeds (typecheck includes `ui/e2e`), both specs PASS. Then open `/ai` at phone width and desktop and run the UX checklist; fix the shared component if a target or contrast is off.

- [ ] **Step 6: Commit**

```bash
git add ui/src/components/ai ui/e2e/ai-gateway.spec.ts
git commit -S -m "feat(ui): Workloads and Access & budgets tabs on the AI screen under the aiGateway capability"
```

---

### Task 9: CHANGELOG and the full check

**Files:**
- Modify: `CHANGELOG.md`

- [ ] **Step 1: Entry**

Under `## [Unreleased]` → `### Added`, after the plan-2 bullet:

```markdown
- **AI gateway — registration and governance (part 2 of 3).** A project
  administrator can now register applications, agents and runners, issue each
  one its own gateway key (shown once, expiring, revocable, rotatable) and set
  the model allowlist, monthly budget and per-minute limits the gateway
  enforces before a request reaches a provider — from `/api/v1/ai/workloads`
  and the AI screen's new Workloads and Access & budgets tabs. Every route is
  scoped to a grant on that project: two projects cannot read, charge or
  manage each other's workloads, and a forged tenant header is refused like
  everywhere else. Key creation is two-phase and reconciled, so an
  interrupted operation is repaired rather than retried blind; a gateway
  failure is reported in the gateway's own words (502), never hidden. Spend
  shown on the Access tab is the gateway's own accounting, labelled apart from
  the estimate the Usage tab derives from declared rates. Usage correlation,
  the RTK exporter and the Efficiency view follow in the last part.
```

- [ ] **Step 2: Everything, once**

Run: `make check && make helm-check && make e2e-aigateway-attribution`
Expected: green across hub, gateway modules (incl. `aiattribution`), tools, clients, UI lint+build, chart assertions, and the attribution + governance e2e.

- [ ] **Step 3: Commit**

```bash
git add CHANGELOG.md
git commit -S -m "docs(changelog): AI gateway registration and governance"
```

---

## Self-review

- **Spec coverage.** Registration with name/owner/environment/kind (Task 3); per-workload keys with expiry, revocation, rotation, secret once (Task 4); model allowlists, monetary budgets, request and token rate limits written to the gateway as the authority (Tasks 1, 5); gateway status with the single-replica notice and inference endpoint (Task 3); usage labelled gateway-accounted (Tasks 5, 8); project isolation incl. forged headers (Tasks 3, 4, 6 — unit and e2e); upstream failures reported as 502 (Tasks 3, 4, 8); pending→active reconcile and never re-minting (Task 4); capability entry and gated tabs (Tasks 5, 7, 8); admin credentials mounted only by the hub (Task 5 Helm); revoked keys fail before the provider and a budget blocks the next call through hub-issued keys (Task 6); gateway restart preserves state from the hub's view (Task 6). Efficiency view, managed-usage split in the AI reads and the RTK exporter are plan 4 by the AEP's roadmap.
- **Placeholders.** None: the Bifrost wire shapes are written as the docs describe them and each carries the instruction to adjust to plan 1's runbook in the same commit (budget field, admin auth, response wrapper). Task 5.s capability test calls `modules.Parse` directly.
- **Type consistency.** `aigateway.Policy/CreateKeyRequest/CreatedKey/UpstreamKey/Usage/Status`, `ErrUnavailable/ErrNotFound/*UpstreamError` (Task 1) are what Tasks 3–5 consume; store methods named in Task 2 match their callers; `aiPolicyDTO`, `aiGatewayKeyDTO`, `createdAIGatewayKeyResponse`, `loadActiveKey`, `mintAIGatewayKey`, `reconcilePendingAIGatewayKeys`, `aiGatewayError`, `bump`, `liveKeyCount` are defined once and reused; JSON field names (`allowedModels`, `monthlyBudgetUsd`, `requestsPerMinute`, `tokensPerMinute`, `expiresInDays`, `inferenceUrl`, `singleReplica`, `spentUsd`, `budgetUsd`, `source`) match between Go DTOs (Tasks 3–5), TypeScript types (Task 7) and the Playwright stubs (Task 8); env names in `cmd/hub/aigateway.go` match `avuruobs.aiGatewayHubEnv` and the compose overlay; test helpers `aiGatewayMux`, `aiDo`, `seedWorkload`, `keyResp` are defined in Tasks 3–4 and reused in Task 5.
