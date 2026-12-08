//go:build e2e

// Helpers for the AI-gateway qualification suite (aigateway_qual_test.go).
// They talk to three things: Bifrost's governance API (virtual keys), its
// inference surface, and the ClickHouse the collector wrote its spans to. The
// shapes decoded here are the ones plan 3's adapter and plan 4's usage reads
// inherit — a change in any of them is a qualification change, not a test fix.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

var (
	aigwURL    = envOr("AVURUOBS_E2E_AIGATEWAY_URL", "http://localhost:18090")
	mockLLMURL = envOr("AVURUOBS_E2E_MOCKLLM_URL", "http://localhost:18091")
	// aigwAdmin is "user:password" for Bifrost's management API when the run
	// has governance auth ON, as the chart ships it (make e2e-aigateway-auth).
	// Empty: the compose configs' auth-off mode.
	aigwAdmin = os.Getenv("AVURUOBS_E2E_AIGATEWAY_ADMIN")
)

// govRequest builds a management-API request, with the admin's HTTP Basic
// credentials when the run has governance auth on.
func govRequest(method, path string, body io.Reader) *http.Request {
	req, _ := http.NewRequest(method, aigwURL+path, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if u, p, ok := strings.Cut(aigwAdmin, ":"); ok {
		req.SetBasicAuth(u, p)
	}
	return req
}

// RECORD (Task 6-8 make-target run): `make e2e-aigateway` starts `go test`
// immediately after `docker compose up -d` returns for gateway/mockllm/
// ai-gateway — with no `--wait` on ai-gateway (unlike clickhouse/hub, which
// get one). Bifrost's own migrations + model-catalog init take several
// seconds after the container reports "Started", so the FIRST test to run
// hit a bare connection EOF against :18090 every time. waitAIGatewayReady
// already existed in this file to solve exactly this but was never called
// from anywhere — wiring it in here (once per test, cheap after the first
// successful poll) is the fix, not a Makefile change.
func requireAIGatewayE2E(t *testing.T) {
	t.Helper()
	if os.Getenv("AVURUOBS_E2E_AIGATEWAY") != "1" {
		t.Skip("set AVURUOBS_E2E_AIGATEWAY=1 (needs docker-compose.aigateway-e2e.yaml — make e2e-aigateway)")
	}
	waitAIGatewayReady(t)
}

// --- models --------------------------------------------------------------

// Clients must address models as "<provider>/<model>" — Bifrost returns
// HTTP 400 "could not auto resolve a provider" for a bare model name like
// "gpt-4o" (Task 4's boot probe). Every helper and test in this suite must
// use these, never a bare model string.
const (
	modelChat     = "openai/gpt-4o"
	modelChatMini = "openai/gpt-4o-mini"
	modelEmbed    = "openai/text-embedding-3-small"
	modelClaude   = "anthropic/claude-3-5-sonnet-20241022"
)

// --- virtual keys ------------------------------------------------------------

type vkProviderConfig struct {
	Provider      string   `json:"provider"`
	AllowedModels []string `json:"allowed_models,omitempty"`
	Weight        float64  `json:"weight,omitempty"`
	// KeyIDs selects which of the provider's keys this config may use.
	// RECORD (Task 8 boot probe): the governance API's create/update body
	// does NOT take a `keys` array of names, nor an `allow_all_keys` bool —
	// both are silently ignored (the stored provider config keeps
	// allow_all_keys=false, keys=[]). The field the server actually reads
	// is `key_ids`, discovered in the bundled UI's minified JS
	// (`key_ids:e.allow_all_keys?['*']:e.keys?.map(e=>e.key_id)||[]`):
	// "*" means every key on the provider, otherwise a list of key UUIDs.
	// Omitting KeyIDs entirely leaves the provider config with zero usable
	// keys, so any restricted ProviderConfigs entry MUST set KeyIDs.
	KeyIDs []string `json:"key_ids,omitempty"`
}

type vkBudget struct {
	MaxLimit      float64 `json:"max_limit"`
	ResetDuration string  `json:"reset_duration"`
}

type vkRateLimit struct {
	RequestMaxLimit      *int   `json:"request_max_limit,omitempty"`
	RequestResetDuration string `json:"request_reset_duration,omitempty"`
	TokenMaxLimit        *int   `json:"token_max_limit,omitempty"`
	TokenResetDuration   string `json:"token_reset_duration,omitempty"`
}

// vkSpec is the create body. Budgets is an array (Task 4 step 6's boot probe
// confirmed this against the running governance API), not a single object.
type vkSpec struct {
	Name              string             `json:"name"`
	AllowAllProviders bool               `json:"allow_all_providers,omitempty"`
	ProviderConfigs   []vkProviderConfig `json:"provider_configs,omitempty"`
	Budgets           []vkBudget         `json:"budgets,omitempty"`
	RateLimit         *vkRateLimit       `json:"rate_limit,omitempty"`
	IsActive          *bool              `json:"is_active,omitempty"`
	ExpiresAt         string             `json:"expires_at,omitempty"`
}

// createdVK is the two things a key is: the id the exported spans carry
// (bifrost.virtual_key.id — see gatewaySpans) and the raw value a client
// presents (x-bf-vk).
type createdVK struct{ ID, Value string }

func createVK(t *testing.T, spec vkSpec) createdVK {
	t.Helper()
	if !spec.AllowAllProviders && len(spec.ProviderConfigs) == 0 {
		spec.AllowAllProviders = true
	}
	body, _ := json.Marshal(spec)
	resp, err := http.DefaultClient.Do(govRequest(http.MethodPost, "/api/governance/virtual-keys", bytes.NewReader(body)))
	if err != nil {
		t.Fatalf("create VK: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		t.Fatalf("create VK %q: %s: %s", spec.Name, resp.Status, raw)
	}
	vk, err := decodeVK(raw)
	if err != nil {
		t.Fatalf("create VK %q: %v\nbody: %s", spec.Name, err, raw)
	}
	t.Cleanup(func() { _ = deleteVK(vk.ID) })
	return vk
}

// decodeVK accepts both shapes the docs show for a create response — the key
// object at the top level, or wrapped under "virtual_key" (the wrapped form,
// alongside a top-level "message", is what v2.2.1 actually returns per Task
// 4's boot probe) — and fails with the raw body otherwise, so the runbook
// can quote what was actually met.
func decodeVK(raw []byte) (createdVK, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return createdVK{}, err
	}
	obj := top
	if inner, ok := top["virtual_key"]; ok {
		if err := json.Unmarshal(inner, &obj); err != nil {
			return createdVK{}, fmt.Errorf("virtual_key is not an object: %w", err)
		}
	}
	var vk createdVK
	if err := json.Unmarshal(obj["id"], &vk.ID); err != nil {
		return createdVK{}, fmt.Errorf("no string id field: %w", err)
	}
	if err := json.Unmarshal(obj["value"], &vk.Value); err != nil {
		return createdVK{}, fmt.Errorf("no string value field: %w", err)
	}
	if vk.ID == "" || vk.Value == "" {
		return createdVK{}, fmt.Errorf("empty id or value")
	}
	return vk, nil
}

func updateVK(t *testing.T, id string, patch map[string]any) {
	t.Helper()
	body, _ := json.Marshal(patch)
	resp, err := http.DefaultClient.Do(govRequest(http.MethodPut, "/api/governance/virtual-keys/"+url.PathEscape(id), bytes.NewReader(body)))
	if err != nil {
		t.Fatalf("update VK: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		t.Fatalf("update VK %s: %s: %s", id, resp.Status, raw)
	}
}

func deleteVK(id string) error {
	resp, err := http.DefaultClient.Do(govRequest(http.MethodDelete, "/api/governance/virtual-keys/"+url.PathEscape(id), nil))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 && resp.StatusCode != 404 {
		return fmt.Errorf("delete VK %s: %s", id, resp.Status)
	}
	return nil
}

// --- inference ---------------------------------------------------------------

type callResult struct {
	Status int
	Body   string
}

func postJSON(t *testing.T, u, vk string, body any) callResult {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, u, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if vk != "" {
		req.Header.Set("x-bf-vk", vk)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", u, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return callResult{Status: resp.StatusCode, Body: string(raw)}
}

func chat(t *testing.T, vk, model, prompt string, stream bool) callResult {
	t.Helper()
	req := map[string]any{
		"model":    model,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	}
	if stream {
		req["stream"] = true
		req["stream_options"] = map[string]bool{"include_usage": true}
	}
	return postJSON(t, aigwURL+"/v1/chat/completions", vk, req)
}

// --- mock provider -----------------------------------------------------------

func mockRequests(t *testing.T) int {
	t.Helper()
	resp, err := http.Get(mockLLMURL + "/__stats")
	if err != nil {
		t.Fatalf("mock stats: %v", err)
	}
	defer resp.Body.Close()
	var s struct {
		Requests int `json:"requests"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatalf("mock stats decode: %v", err)
	}
	return s.Requests
}

func resetMock(t *testing.T) {
	t.Helper()
	resp, err := http.Post(mockLLMURL+"/__reset", "application/json", nil)
	if err != nil {
		t.Fatalf("mock reset: %v", err)
	}
	resp.Body.Close()
}

// --- ClickHouse --------------------------------------------------------------

// gwSpan is one exported gateway span as the collector wrote it. Attrs is the
// full span-attribute map so a test can print what it did not expect.
type gwSpan struct {
	Name          string
	Status        string
	StatusMessage string
	Model         string
	Provider      string
	PromptTokens  int
	OutputTokens  int
	HasUsage      bool
	Attrs         map[string]string
}

func chQuery(t *testing.T, query string) []byte {
	t.Helper()
	u := chURL + "/?user=avuru&password=avuru&query=" + url.QueryEscape(query)
	resp, err := http.Get(u)
	if err != nil {
		t.Fatalf("clickhouse: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("clickhouse %s: %s\n%s", resp.Status, query, raw)
	}
	return raw
}

func chCount(t *testing.T, where string) int {
	t.Helper()
	raw := chQuery(t, "SELECT count() FROM otel.otel_traces WHERE "+where)
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("count: %q", raw)
	}
	return n
}

// gatewaySpans reads every span carrying this virtual key id. The attribute
// names below are the Bifrost genai_extension contract as documented; a
// rename upstream fails here, which is the point of a qualification.
//
// RECORD (Task 6 boot run against Bifrost v2.2.1): the live span carries the
// key id under `bifrost.virtual_key.id`, NOT `virtual_key_id` as
// design/2026-09-22-ai-gateway.md §"Collection: a trusted attribution path"
// step 1 assumes for the future aiattribution processor. Every test in this
// suite showed 0 spans against the documented name; querying the actual
// attribute below is what makes the qualification observe anything at all.
// This is a real finding for plan 3's adapter, not a test-only workaround —
// see the Task 6-8 report's Deviations section.
func gatewaySpans(t *testing.T, vkID string) []gwSpan {
	t.Helper()
	raw := chQuery(t, fmt.Sprintf(
		`SELECT SpanName, StatusCode, StatusMessage, SpanAttributes FROM otel.otel_traces WHERE SpanAttributes['bifrost.virtual_key.id'] = '%s' ORDER BY Timestamp FORMAT JSONEachRow`, vkID))
	var out []gwSpan
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var row struct {
			SpanName       string            `json:"SpanName"`
			StatusCode     string            `json:"StatusCode"`
			StatusMessage  string            `json:"StatusMessage"`
			SpanAttributes map[string]string `json:"SpanAttributes"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("span row %q: %v", line, err)
		}
		s := gwSpan{
			Name: row.SpanName, Status: row.StatusCode, StatusMessage: row.StatusMessage,
			Model:    row.SpanAttributes["gen_ai.request.model"],
			Provider: row.SpanAttributes["gen_ai.provider.name"],
			Attrs:    row.SpanAttributes,
		}
		if v, ok := row.SpanAttributes["gen_ai.usage.completion_tokens"]; ok {
			s.OutputTokens, _ = strconv.Atoi(v)
			s.HasUsage = true
		} else if v, ok := row.SpanAttributes["gen_ai.usage.output_tokens"]; ok {
			s.OutputTokens, _ = strconv.Atoi(v)
			s.HasUsage = true
		}
		if v, ok := row.SpanAttributes["gen_ai.usage.prompt_tokens"]; ok {
			s.PromptTokens, _ = strconv.Atoi(v)
		} else if v, ok := row.SpanAttributes["gen_ai.usage.input_tokens"]; ok {
			s.PromptTokens, _ = strconv.Atoi(v)
		}
		out = append(out, s)
	}
	return out
}

// waitSpans polls until at least n spans for the key have landed (export +
// batch + insert), then returns them.
func waitSpans(t *testing.T, vkID string, n int) []gwSpan {
	t.Helper()
	var spans []gwSpan
	poll(t, 45*time.Second, func() error {
		spans = gatewaySpans(t, vkID)
		if len(spans) < n {
			return fmt.Errorf("%d spans for %s, want >= %d", len(spans), vkID, n)
		}
		return nil
	})
	return spans
}

// --- compose control ---------------------------------------------------------

// composeAIGateway runs `docker compose <AVURUOBS_E2E_COMPOSE_ARGS> args...`.
// Skips when the prefix is unset (a run against a hand-started stack).
func composeAIGateway(t *testing.T, args ...string) {
	t.Helper()
	pre := os.Getenv("AVURUOBS_E2E_COMPOSE_ARGS")
	if pre == "" {
		t.Skip("AVURUOBS_E2E_COMPOSE_ARGS unset: this check drives docker compose itself (make e2e-aigateway sets it)")
	}
	full := append([]string{"compose"}, strings.Fields(pre)...)
	full = append(full, args...)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", full...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("docker compose %v: %v", args, err)
	}
}

func waitAIGatewayReady(t *testing.T) {
	t.Helper()
	poll(t, 90*time.Second, func() error {
		resp, err := http.DefaultClient.Do(govRequest(http.MethodGet, "/api/governance/virtual-keys", nil))
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("governance API: %s", resp.Status)
		}
		return nil
	})
}
