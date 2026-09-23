//go:build e2e

// AI-gateway qualification (design/2026-09-22-ai-gateway.md, plan 1).
//
// OPT-IN: runs only under docker-compose.aigateway-e2e.yaml with
// AVURUOBS_E2E_AIGATEWAY=1 (make e2e-aigateway). Every test here is one row of
// the capability matrix in docs/runbooks/ai-gateway-qualification.md; a red row
// blocks the integration, it does not start a fork.
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// A prompt whose words are countable and whose sentinel must never be stored.
const sentinel = "SENTINEL-DO-NOT-STORE-7f3a"

// wantModel checks the exported gen_ai.request.model against both the bare
// and provider-prefixed forms — Bifrost's boot probe (Task 4) did not pin
// which one the genai_extension trace type writes, so both are acceptable.
func wantModel(t *testing.T, got, bare string) {
	t.Helper()
	prefixed := "openai/" + bare
	if strings.HasPrefix(bare, "claude") {
		prefixed = "anthropic/" + bare
	}
	if got != bare && got != prefixed {
		t.Errorf("gen_ai.request.model = %q, want %q or %q", got, bare, prefixed)
	}
	t.Logf("RECORD gen_ai.request.model=%q", got)
}

func TestAIGatewayQual_ChatCompletionsWithUsage(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-chat"})
	before := mockRequests(t)

	r := chat(t, vk.Value, modelChat, "one two three", false)
	if r.Status != 200 {
		t.Fatalf("chat via gateway: %d %s", r.Status, r.Body)
	}
	var out struct {
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(r.Body), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Usage.CompletionTokens != 7 {
		t.Errorf("client-visible usage = %+v, want completion 7 (the gateway must pass usage through)", out.Usage)
	}
	if got := mockRequests(t) - before; got != 1 {
		t.Errorf("mock saw %d requests, want 1", got)
	}

	spans := waitSpans(t, vk.ID, 1)
	s := spans[len(spans)-1]
	if !s.HasUsage || s.OutputTokens != 7 || s.PromptTokens < 3 {
		t.Errorf("exported span usage = prompt %d / output %d (hasUsage=%v); attrs=%v", s.PromptTokens, s.OutputTokens, s.HasUsage, s.Attrs)
	}
	wantModel(t, s.Model, "gpt-4o")
	if s.Provider == "" {
		t.Errorf("gen_ai.provider.name missing; attrs=%v", s.Attrs)
	}
	t.Logf("RECORD span name=%q status=%q attrs=%v", s.Name, s.Status, s.Attrs)
}

// GAP (G-stream-usage-race, found during the Fix-round-1/Task 9-11 repeat
// runs): repro'd via 15 back-to-back streaming calls against a fresh vk each
// — 3/15 (~20%) exported a span carrying ONLY the request-side attributes
// (bifrost.*, gen_ai.operation.name, gen_ai.provider.name,
// gen_ai.request.model, request.type) and NONE of the response-side ones
// (gen_ai.response.*, gen_ai.usage.*, finish_reason), even though the client
// received the full stream with usage every time (verified with raw curl,
// 5/5). This is not a flush-timing race: re-querying the same span up to 30s
// later never adds the missing attributes — one row is written, permanently
// incomplete. No error or warning is logged by ai-gateway for the affected
// requests. Per the qualification's rule against loosening an assertion to
// hide a real gap, this test's assertion is left as-is; it may fail
// intermittently (~1 in 5) until Bifrost's genai_extension otel plugin fixes
// whatever race drops response attributes on some streaming exports. See the
// Task 6-8 report's Gaps section.
func TestAIGatewayQual_StreamingUsage(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-stream"})

	r := chat(t, vk.Value, modelChat, "stream one two", true)
	if r.Status != 200 {
		t.Fatalf("stream via gateway: %d %s", r.Status, r.Body)
	}
	if !strings.Contains(r.Body, "data: [DONE]") {
		t.Fatalf("stream did not terminate with [DONE]:\n%s", r.Body)
	}
	if !strings.Contains(r.Body, `"completion_tokens":7`) {
		t.Errorf("streamed usage chunk not forwarded to the client:\n%s", r.Body)
	}

	spans := waitSpans(t, vk.ID, 1)
	s := spans[len(spans)-1]
	t.Logf("RECORD G-stream-usage-race: Bifrost's genai_extension otel plugin permanently drops response-side attributes (gen_ai.response.*, gen_ai.usage.*, finish_reason) on roughly 20%% of streaming chat exports even though the client always receives the full usage chunk, and this assertion is left strict rather than loosened to hide it.")
	if !s.HasUsage || s.OutputTokens != 7 {
		t.Errorf("streamed span must carry usage from the final chunk: output=%d hasUsage=%v attrs=%v", s.OutputTokens, s.HasUsage, s.Attrs)
	}
}

func TestAIGatewayQual_Embeddings(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-embed"})
	r := postJSON(t, aigwURL+"/v1/embeddings", vk.Value, map[string]any{
		"model": modelEmbed, "input": []string{"one two", "three"},
	})
	if r.Status != 200 || !strings.Contains(r.Body, `"embedding"`) {
		t.Fatalf("embeddings via gateway: %d %s", r.Status, r.Body)
	}
	spans := waitSpans(t, vk.ID, 1)
	t.Logf("RECORD embeddings span name=%q attrs=%v", spans[0].Name, spans[0].Attrs)
	if spans[0].PromptTokens != 3 {
		t.Errorf("embedding prompt tokens = %d, want 3; attrs=%v", spans[0].PromptTokens, spans[0].Attrs)
	}
}

func TestAIGatewayQual_ResponsesAPI(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-responses"})
	r := postJSON(t, aigwURL+"/v1/responses", vk.Value, map[string]any{
		"model": modelChat, "input": "one two three four",
	})
	if r.Status != 200 || !strings.Contains(r.Body, `"output_text"`) {
		t.Fatalf("responses via gateway: %d %s", r.Status, r.Body)
	}
	spans := waitSpans(t, vk.ID, 1)
	t.Logf("RECORD responses span name=%q attrs=%v", spans[0].Name, spans[0].Attrs)
	if !spans[0].HasUsage || spans[0].OutputTokens != 7 {
		t.Errorf("responses span usage: output=%d hasUsage=%v", spans[0].OutputTokens, spans[0].HasUsage)
	}
}

func TestAIGatewayQual_AnthropicMessages(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-messages"})
	r := postJSON(t, aigwURL+"/anthropic/v1/messages", vk.Value, map[string]any{
		"model": modelClaude, "max_tokens": 64,
		"messages": []map[string]string{{"role": "user", "content": "one two"}},
	})
	if r.Status == 404 {
		// The native Anthropic path may be mounted at /v1/messages on this line.
		r = postJSON(t, aigwURL+"/v1/messages", vk.Value, map[string]any{
			"model": modelClaude, "max_tokens": 64,
			"messages": []map[string]string{{"role": "user", "content": "one two"}},
		})
		t.Log("RECORD anthropic native path is /v1/messages (not /anthropic/v1/messages)")
	} else {
		t.Log("RECORD anthropic native path is /anthropic/v1/messages")
	}
	if r.Status != 200 || !strings.Contains(r.Body, `"end_turn"`) {
		t.Fatalf("messages via gateway: %d %s", r.Status, r.Body)
	}
	spans := waitSpans(t, vk.ID, 1)
	s := spans[0]
	t.Logf("RECORD messages span name=%q attrs=%v", s.Name, s.Attrs)
	if s.Provider != "anthropic" {
		t.Errorf("gen_ai.provider.name = %q, want anthropic", s.Provider)
	}
	if !s.HasUsage || s.OutputTokens != 7 {
		t.Errorf("messages span usage: output=%d hasUsage=%v", s.OutputTokens, s.HasUsage)
	}
}

// sentinelRows counts stored rows that carry the sentinel anywhere a prompt or
// completion could land: span attributes, span events, resource attributes and
// the span name. The collector in this overlay runs NO redaction, so a hit here
// is Bifrost's content control failing, not ours succeeding.
//
// RECORD: the key id is carried under `bifrost.virtual_key.id` (see
// gatewaySpans in aigateway_helpers_test.go), not `virtual_key_id` as
// design/2026-09-22-ai-gateway.md assumes.
func sentinelRows(t *testing.T, vkID, needle string) int {
	t.Helper()
	return chCount(t, fmt.Sprintf(`SpanAttributes['bifrost.virtual_key.id'] = '%s' AND (
		toJSONString(SpanAttributes) LIKE '%%%s%%'
		OR toJSONString(ResourceAttributes) LIKE '%%%s%%'
		OR SpanName LIKE '%%%s%%'
		OR arrayExists(m -> toJSONString(m) LIKE '%%%s%%', Events.Attributes))`,
		vkID, needle, needle, needle, needle))
}

func TestAIGatewayQual_ContentSuppressedAtBothControls(t *testing.T) {
	requireAIGatewayE2E(t)
	if os.Getenv("AVURUOBS_E2E_AIGATEWAY_CONTENT_ON") == "1" {
		t.Skip("content-on run")
	}
	vk := createVK(t, vkSpec{Name: "qual-content"})
	r := chat(t, vk.Value, modelChat, "please remember "+sentinel, false)
	if r.Status != 200 {
		t.Fatalf("chat: %d %s", r.Status, r.Body)
	}
	if !strings.Contains(r.Body, "mock reply") {
		t.Fatalf("the completion must still reach the client: %s", r.Body)
	}
	waitSpans(t, vk.ID, 1)
	if n := sentinelRows(t, vk.ID, sentinel); n != 0 {
		t.Errorf("prompt sentinel stored in %d span rows with content logging OFF at both controls", n)
	}
	if n := sentinelRows(t, vk.ID, "mock reply from mockllm"); n != 0 {
		t.Errorf("completion text stored in %d span rows with content logging OFF", n)
	}
}

// The gateway's log store is the SECOND control. With logs_store disabled and
// client.disable_content_logging true there is nothing to read back; this asserts
// the gateway does not expose a logs surface that returns content.
func TestAIGatewayQual_NoContentInGatewayLogsSurface(t *testing.T) {
	requireAIGatewayE2E(t)
	if os.Getenv("AVURUOBS_E2E_AIGATEWAY_CONTENT_ON") == "1" {
		t.Skip("content-on run")
	}
	vk := createVK(t, vkSpec{Name: "qual-logs"})
	_ = chat(t, vk.Value, modelChat, "logs "+sentinel, false)
	resp, err := http.Get(aigwURL + "/api/logs?limit=50")
	if err != nil {
		t.Fatalf("GET /api/logs: %v", err)
	}
	defer resp.Body.Close()
	// A single resp.Body.Read can return short (it is not required to fill
	// the buffer) and silently hide the sentinel past whatever it happened
	// to read — bound with io.ReadAll+io.LimitReader so the whole body (up
	// to 1MiB) is actually scanned.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		t.Fatalf("read /api/logs body: %v", err)
	}
	t.Logf("RECORD GET /api/logs -> %s", resp.Status)
	if strings.Contains(string(body), sentinel) {
		t.Errorf("gateway logs surface returned the prompt sentinel with client.disable_content_logging=true")
	}
}

func TestAIGatewayQual_NoCredentialInTelemetry(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-cred"})
	_ = chat(t, vk.Value, modelChat, "credential probe", false)
	waitSpans(t, vk.ID, 1)
	for _, secret := range []string{vk.Value, "mock-openai-secret-3f1c", "mock-anthropic-secret-9b2e"} {
		if n := sentinelRows(t, vk.ID, secret); n != 0 {
			t.Errorf("secret %q found in %d stored span rows", secret[:8]+"…", n)
		}
	}
	// Whole-table sweep too: a credential leaked on a span WITHOUT the key id
	// (a root span, say) would escape the per-key check above.
	for _, secret := range []string{"mock-openai-secret-3f1c", "mock-anthropic-secret-9b2e"} {
		if n := chCount(t, fmt.Sprintf(`toJSONString(SpanAttributes) LIKE '%%%s%%' OR toJSONString(ResourceAttributes) LIKE '%%%s%%'`, secret, secret)); n != 0 {
			t.Errorf("provider secret found in %d rows of otel_traces", n)
		}
	}
}

// Vacuity guard, run ONLY by make e2e-aigateway-content-on: with both controls
// ON the sentinel MUST be stored. If this fails, the suppression test above
// proves nothing, because the collector could not see content in the first
// place.
func TestAIGatewayQual_ContentOnIsDetectable(t *testing.T) {
	requireAIGatewayE2E(t)
	if os.Getenv("AVURUOBS_E2E_AIGATEWAY_CONTENT_ON") != "1" {
		t.Skip("needs the content-on config (make e2e-aigateway-content-on)")
	}
	vk := createVK(t, vkSpec{Name: "qual-content-on"})
	_ = chat(t, vk.Value, modelChat, "please remember "+sentinel, false)
	waitSpans(t, vk.ID, 1)
	if n := sentinelRows(t, vk.ID, sentinel); n == 0 {
		t.Fatalf("content logging ON at both controls, yet the sentinel never reached otel_traces — the OFF assertion is vacuous")
	}
}

func TestAIGatewayQual_NoKeyIsRefusedBeforeProvider(t *testing.T) {
	requireAIGatewayE2E(t)
	before := mockRequests(t)
	r := chat(t, "", modelChat, "no key", false)
	if r.Status != 401 {
		t.Errorf("no virtual key → %d, want 401 (enforce_auth_on_inference): %s", r.Status, r.Body)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times without a key", got)
	}
}

func TestAIGatewayQual_RevokedKeyFailsBeforeProvider(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-revoke"})
	if r := chat(t, vk.Value, modelChat, "still live", false); r.Status != 200 {
		t.Fatalf("live key: %d %s", r.Status, r.Body)
	}
	updateVK(t, vk.ID, map[string]any{"is_active": false})
	before := mockRequests(t)
	r := chat(t, vk.Value, modelChat, "after revoke", false)
	if r.Status != 403 && r.Status != 401 {
		t.Errorf("revoked key → %d, want 403 (access_blocked): %s", r.Status, r.Body)
	}
	t.Logf("RECORD revoked key → %d %s", r.Status, r.Body)
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times with a revoked key", got)
	}

	// DELETE is the other revocation; it must behave the same.
	vk2 := createVK(t, vkSpec{Name: "qual-delete"})
	if err := deleteVK(vk2.ID); err != nil {
		t.Fatal(err)
	}
	before = mockRequests(t)
	r = chat(t, vk2.Value, modelChat, "after delete", false)
	if r.Status/100 == 2 {
		t.Errorf("deleted key still infers: %d", r.Status)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times with a deleted key", got)
	}
}

func TestAIGatewayQual_DisallowedModelFailsBeforeProvider(t *testing.T) {
	requireAIGatewayE2E(t)
	// KeyIDs: ["*"] is required — see vkProviderConfig.KeyIDs' RECORD comment
	// in aigateway_helpers_test.go: without it the provider config has zero
	// usable keys and even the ALLOWED model 400s with no_key_supports_model.
	t.Log("RECORD provider_configs needs key_ids:[\"*\"] (or explicit key UUIDs) — a bare {provider, allowed_models, weight} leaves the config with zero usable keys and 400s no_key_supports_model, even for an allowed model")
	vk := createVK(t, vkSpec{Name: "qual-models", ProviderConfigs: []vkProviderConfig{
		{Provider: "openai", AllowedModels: []string{"gpt-4o-mini"}, KeyIDs: []string{"*"}, Weight: 1},
	}})
	if r := chat(t, vk.Value, modelChatMini, "allowed", false); r.Status != 200 {
		t.Fatalf("allowed model: %d %s", r.Status, r.Body)
	}
	before := mockRequests(t)
	r := chat(t, vk.Value, modelChat, "not allowed", false)
	if r.Status != 403 {
		t.Errorf("disallowed model → %d, want 403 (model_blocked): %s", r.Status, r.Body)
	}
	t.Logf("RECORD disallowed model → %d %s", r.Status, r.Body)
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times for a disallowed model", got)
	}
	// The other provider is not in provider_configs at all.
	before = mockRequests(t)
	r = postJSON(t, aigwURL+"/v1/chat/completions", vk.Value, map[string]any{
		"model": modelClaude, "messages": []map[string]string{{"role": "user", "content": "x"}},
	})
	if r.Status/100 == 2 {
		t.Errorf("unlisted provider still infers: %d", r.Status)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times for an unlisted provider", got)
	}
}

func TestAIGatewayQual_ExpiredKeyFailsBeforeProvider(t *testing.T) {
	requireAIGatewayE2E(t)
	// RECORD (Task 8 boot probe): create rejects a past expires_at outright
	// (400 "expires_at must be a future timestamp") — there is no way to
	// create an already-expired key directly. Instead create one that
	// expires almost immediately and wait for it to lapse.
	t.Log("RECORD create rejects a past expires_at (400 \"expires_at must be a future timestamp\") — there is no way to create an already-expired key directly; this test creates one that expires in 2s and waits 3s instead")
	vk := createVK(t, vkSpec{Name: "qual-expired", ExpiresAt: time.Now().Add(2 * time.Second).UTC().Format(time.RFC3339)})
	time.Sleep(3 * time.Second)
	before := mockRequests(t)
	r := chat(t, vk.Value, modelChat, "expired", false)
	if r.Status/100 == 2 {
		t.Errorf("expired key still infers: %d %s", r.Status, r.Body)
	}
	t.Logf("RECORD expired key → %d %s", r.Status, r.Body)
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times with an expired key", got)
	}
}

func TestAIGatewayQual_RequestRateLimit(t *testing.T) {
	requireAIGatewayE2E(t)
	one := 1
	vk := createVK(t, vkSpec{Name: "qual-rl", RateLimit: &vkRateLimit{RequestMaxLimit: &one, RequestResetDuration: "1h"}})
	if r := chat(t, vk.Value, modelChat, "first", false); r.Status != 200 {
		t.Fatalf("first call: %d %s", r.Status, r.Body)
	}
	before := mockRequests(t)
	r := chat(t, vk.Value, modelChat, "second", false)
	if r.Status != 429 {
		t.Errorf("second call → %d, want 429 (request_limited): %s", r.Status, r.Body)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times past the request limit", got)
	}
}

// Budgets are the capability the whole feature is for. Bifrost prices a request
// from its own model catalog; gpt-4o at ~20 tokens costs on the order of 1e-4
// USD, so a 1e-5 budget is exceeded by the first successful call. The SECOND
// call must be refused, and still refused after the gateway restarts — the
// embedded store, not memory, is the authority.
func TestAIGatewayQual_BudgetBlocksAndPersists(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-budget", Budgets: []vkBudget{{MaxLimit: 0.00001, ResetDuration: "1M"}}})

	if r := chat(t, vk.Value, modelChat, "budget probe one two three four five six seven eight", false); r.Status != 200 {
		t.Fatalf("first call under budget: %d %s", r.Status, r.Body)
	}
	// Spend is recorded after the response; give the gateway a moment.
	var last callResult
	poll(t, 20*time.Second, func() error {
		last = chat(t, vk.Value, modelChat, "budget probe again", false)
		if last.Status != 402 {
			return fmt.Errorf("call after limit → %d, want 402", last.Status)
		}
		return nil
	})
	t.Logf("RECORD budget exceeded → %d %s", last.Status, last.Body)
	before := mockRequests(t)
	if r := chat(t, vk.Value, modelChat, "still over", false); r.Status != 402 {
		t.Errorf("third call → %d, want 402", r.Status)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times past the budget", got)
	}

	composeAIGateway(t, "restart", "ai-gateway")
	waitAIGatewayReady(t)
	r := chat(t, vk.Value, modelChat, "after restart", false)
	if r.Status != 402 {
		t.Errorf("after gateway restart → %d, want 402: budget state was not persisted (%s)", r.Status, r.Body)
	}
	// And the key itself survived the restart (it is still known, just over budget).
	if r.Status == 401 {
		t.Errorf("after restart the key is unknown: the config store did not persist virtual keys")
	}
}

// A provider that reports no usage must produce a span WITHOUT usage
// attributes — never zeros. Plan 4 classifies that span as "usage unknown".
func TestAIGatewayQual_MissingUsageIsAbsentNotZero(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-nousage"})
	if r := chat(t, vk.Value, modelChat, "no usage [[nousage]]", false); r.Status != 200 {
		t.Fatalf("chat: %d %s", r.Status, r.Body)
	}
	spans := waitSpans(t, vk.ID, 1)
	s := spans[0]
	t.Logf("RECORD missing-usage span status=%q attrs=%v", s.Status, s.Attrs)
	if s.HasUsage && s.OutputTokens == 0 {
		t.Errorf("usage reported as ZERO for a call that reported none — plan 4 would count it as free")
	}
}

// One client call, one provider failure, one retry: the mock counts two
// requests; usage must be counted for the ONE that succeeded — never twice.
func TestAIGatewayQual_RetryDoesNotDoubleCount(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-retry"})
	before := mockRequests(t)
	r := chat(t, vk.Value, modelChat, "retry me [[failonce]]", false)
	attempts := mockRequests(t) - before
	t.Logf("RECORD failonce → client %d, provider attempts %d", r.Status, attempts)

	spans := waitSpans(t, vk.ID, 1)
	time.Sleep(3 * time.Second) // let a second span land if one is coming
	spans = gatewaySpans(t, vk.ID)
	total := 0
	for _, s := range spans {
		total += s.OutputTokens
	}
	t.Logf("RECORD retry produced %d spans, summed output tokens %d", len(spans), total)
	switch r.Status {
	case 200:
		if attempts != 2 {
			t.Errorf("client saw success but provider attempts = %d, want 2 (max_retries: 1)", attempts)
		}
		if total != 7 {
			t.Errorf("summed output tokens across attempts = %d, want exactly 7 (one success)", total)
		}
	default:
		// The gateway did not retry: acceptable, but then no usage may be counted.
		if total != 0 {
			t.Errorf("failed call yet %d output tokens recorded", total)
		}
	}
}

// A stream the client abandons: exactly one span, and whatever usage it carries
// is recorded so plan 4 can decide how to classify it.
func TestAIGatewayQual_CancelledStreamProducesOneSpan(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-cancel"})
	body := fmt.Sprintf(`{"model":%q,"stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"slow one [[slow]]"}]}`, modelChat)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, aigwURL+"/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-bf-vk", vk.Value)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	buf := make([]byte, 256)
	if _, err := resp.Body.Read(buf); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	cancel()
	resp.Body.Close()

	spans := waitSpans(t, vk.ID, 1)
	time.Sleep(5 * time.Second)
	spans = gatewaySpans(t, vk.ID)
	if len(spans) != 1 {
		t.Errorf("cancelled stream produced %d spans, want 1", len(spans))
	}
	for _, s := range spans {
		t.Logf("RECORD cancelled-stream span status=%q msg=%q hasUsage=%v output=%d", s.Status, s.StatusMessage, s.HasUsage, s.OutputTokens)
	}
}

// The availability contract: an Obs outage does not stop configured inference.
// In this plan the hub is not in the gateway's path at all, so this is the
// baseline; plan 2 re-asserts it with the attribution processor resolving keys
// through the hub (stale-grace must carry it), and plan 3 with the hub as the
// key manager. All three must hold.
func TestAIGatewayQual_InferenceSurvivesHubOutage(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-hubdown"})
	composeAIGateway(t, "stop", "hub")
	t.Cleanup(func() {
		composeAIGateway(t, "start", "hub")
		poll(t, 60*time.Second, func() error {
			resp, err := http.Get(hubURL + "/healthz")
			if err != nil {
				return err
			}
			resp.Body.Close()
			if resp.StatusCode != 200 {
				return fmt.Errorf("hub %s", resp.Status)
			}
			return nil
		})
	})
	if r := chat(t, vk.Value, modelChat, "hub is down", false); r.Status != 200 {
		t.Errorf("inference with the hub stopped → %d %s", r.Status, r.Body)
	}
	if r := chat(t, "", modelChat, "hub is down, no key", false); r.Status != 401 {
		t.Errorf("enforcement with the hub stopped → %d, want 401 — controls must not relax during an outage", r.Status)
	}
}
