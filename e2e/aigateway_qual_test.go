//go:build e2e

// AI-gateway qualification (design/2026-09-22-ai-gateway.md, plan 1).
//
// OPT-IN: runs only under docker-compose.aigateway-e2e.yaml with
// AVURUOBS_E2E_AIGATEWAY=1 (make e2e-aigateway). Every test here is one row of
// the capability matrix in docs/runbooks/ai-gateway-qualification.md; a red row
// blocks the integration, it does not start a fork.
package e2e

import (
	"encoding/json"
	"strings"
	"testing"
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
