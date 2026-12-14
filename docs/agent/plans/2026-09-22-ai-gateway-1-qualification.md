# AI Gateway — Plan 1: Gateway Qualification

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Prove, with executable checks against a pinned Bifrost image and a local mock provider, that Bifrost OSS delivers every capability v1 needs — and record the exact API and span shapes plans 2–4 build on.

**Architecture:** An opt-in compose overlay boots Bifrost (by digest), a stdlib Go mock provider that speaks the OpenAI and Anthropic wire formats, and the existing gateway collector with content redaction *switched off* so Bifrost's own content controls are what is under test. A Go e2e suite (build tag `e2e`, gated by `AVURUOBS_E2E_AIGATEWAY=1`) drives the virtual-key API, calls inference through the gateway, and reads the exported spans back out of ClickHouse. The result is a capability matrix in a runbook; a gap **blocks** the integration and is reported — it never starts a fork.

**Tech Stack:** Bifrost `maximhq/bifrost:v2.2.1` (pinned by manifest-list digest), Go 1.26 stdlib (mock provider + e2e), docker compose overlays (`-p avuru-obs-aigateway-e2e`), ClickHouse HTTP interface for assertions.

**Spec:** `design/2026-09-22-ai-gateway.md`

## Global Constraints

- Bifrost image pinned **by digest**; RTK pinned by release tag (both recorded in `agent_docs/tech_stack.md`).
- The hub stays out of model traffic and out of the telemetry byte-path.
- Content persistence is OFF at the gateway's log store (`client.disable_content_logging: true`) **and** at its OTel plugin (`disable_content_logging: true`) — two independent upstream controls, both verified.
- `client.enforce_auth_on_inference: true` — no virtual key, no inference.
- Single replica; embedded SQLite store on a volume; no extra database service.
- A capability gap blocks rather than forks: the runbook records it and the plan stops at the gate.
- Compose e2e runs under an isolated project name and remapped host ports so a shared dev machine never loses an unrelated stack (`agent_docs/testing.md`).
- No `Co-Authored-By` trailers on commits (AI_POLICY.md); commits are signed.

---

## File Structure

| Path | Responsibility |
|---|---|
| `tools/mockllm/go.mod`, `tools/mockllm/main.go`, `tools/mockllm/main_test.go`, `tools/mockllm/Dockerfile` | Stdlib mock provider: OpenAI chat (streaming + non-streaming), embeddings, Responses; Anthropic Messages; `/__stats` and `/__reset`; behaviour driven by `[[directive]]` tokens in the prompt so control survives the gateway |
| `deploy/compose/aigateway/bifrost.config.json` | Bifrost config for qualification: auth enforced, content off at both controls, providers → mock, OTel plugin → gateway collector `:4318` |
| `deploy/compose/aigateway/bifrost.config.content-on.json` | Same, with both content controls ON — proves the suppression assertion is not vacuous |
| `deploy/compose/gateway/config.aigateway-qual.yaml` | Collector config WITHOUT `transform/genai`, so Bifrost's suppression is what is measured |
| `deploy/compose/docker-compose.aigateway-e2e.yaml` | Opt-in overlay: `ai-gateway` (Bifrost by digest, PVC-like named volume), `mockllm`, remapped ports |
| `Makefile` | `e2e-aigateway` and `e2e-aigateway-content-on` targets; `tools/mockllm` added to `check` |
| `e2e/aigateway_helpers_test.go` | Virtual-key admin client, inference helpers, mock stats, ClickHouse span reader, compose control |
| `e2e/aigateway_qual_test.go` | The qualification suite (`TestAIGatewayQual_*`) |
| `docs/runbooks/ai-gateway-qualification.md` | Capability matrix + recorded shapes + gate decision |
| `agent_docs/tech_stack.md` | Bifrost and RTK pins |

---

### Task 1: Pin Bifrost and RTK

**Files:**
- Modify: `agent_docs/tech_stack.md` (the "Components we REUSE" table)

**Interfaces:**
- Produces: the digest string every later task copies verbatim (`BIFROST_DIGEST` below), and the RTK tag plan 4 installs.

- [ ] **Step 1: Resolve the manifest-list digest (arch-independent — local docker is arm64, CI is amd64)**

Run:
```bash
docker buildx imagetools inspect maximhq/bifrost:v2.2.1 | head -5
```
Expected: a `Digest: sha256:…` line under `Name: docker.io/maximhq/bifrost:v2.2.1` with `MediaType: application/vnd.oci.image.index.v1+json` (or the Docker manifest list). Copy that top-level digest — NOT one of the per-platform digests listed below it. If the tag does not exist, stop: the version pinned in the spec has moved and the spec must be corrected first.

- [ ] **Step 2: Resolve the newest RTK release tag**

Run:
```bash
gh release list -R rtk-ai/rtk --limit 1
```
Expected: one line, e.g. `v0.x.y  Latest  …`. Copy the tag.

- [ ] **Step 3: Record both pins**

Add two rows to the REUSE table in `agent_docs/tech_stack.md`, directly under the Kepler row:

```markdown
| Bifrost (AI gateway, OSS) | **`v2.2.1`** by digest `sha256:<BIFROST_DIGEST>` (`deploy/compose/docker-compose.aigateway-e2e.yaml`; chart `aiGateway.image.digest`) | One replica with its own embedded SQLite store on a PVC — OSS multi-node governance is not offered, and the product says so. Management API shares the inference port (8080) and is never routed by the chart's Ingress. Qualified against `tools/mockllm` by `make e2e-aigateway`; the capability matrix is `docs/runbooks/ai-gateway-qualification.md`. A version bump re-runs that matrix — the exported span attribute names are a contract plans 2–4 build on (`design/2026-09-22-ai-gateway.md`) |
| RTK (`rtk-ai/rtk`) | **`<RTK_TAG>`** | Local CLI whose `rtk gain --all --format json` the opt-in exporter polls (plan 4). Tokens are a bytes/4 ESTIMATE and the product labels them so. Its history store is global per machine (`~/.local/share/rtk/history.db`, 90-day retention), which is why v1 binds an exporter to one project and one runner |
```

Replace `<BIFROST_DIGEST>` and `<RTK_TAG>` with the values from steps 1–2.

- [ ] **Step 4: Commit**

```bash
git add agent_docs/tech_stack.md
git commit -S -m "docs(ai-gateway): pin Bifrost by digest and RTK by tag"
```

---

### Task 2: Mock provider — OpenAI chat, streaming and directives

**Files:**
- Create: `tools/mockllm/go.mod`
- Create: `tools/mockllm/main.go`
- Test: `tools/mockllm/main_test.go`

**Interfaces:**
- Produces: HTTP server on `:8089` with `POST /v1/chat/completions` (SSE when `stream: true`; usage in a trailing chunk when `stream_options.include_usage` is true), `GET /__stats` → `{"requests": N, "byPath": {...}}`, `POST /__reset`.
- Prompt directives (anywhere in the last user message): `[[nousage]]` omit the usage object; `[[fail:503]]` answer with that status; `[[failonce]]` fail the FIRST request carrying that exact prompt with 503, succeed afterwards; `[[slow]]` sleep 500 ms between streamed chunks.
- Token rule (deterministic, asserted by later tasks): `prompt_tokens` = number of whitespace-separated words across all message contents; `completion_tokens` = **7** (the reply is seven words).

- [ ] **Step 1: Write the failing tests**

`tools/mockllm/main_test.go`:

```go
package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postJSON(t *testing.T, srv *httptest.Server, path, body string) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		buf.WriteString(sc.Text())
		buf.WriteString("\n")
	}
	return resp, []byte(buf.String())
}

func TestChatCountsTokensDeterministically(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	resp, body := postJSON(t, srv, "/v1/chat/completions",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"one two three"}]}`)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v\n%s", err, body)
	}
	if out.Model != "gpt-4o" {
		t.Errorf("model = %q", out.Model)
	}
	if out.Usage.PromptTokens != 3 || out.Usage.CompletionTokens != 7 || out.Usage.TotalTokens != 10 {
		t.Errorf("usage = %+v, want 3/7/10", out.Usage)
	}
	if len(out.Choices) != 1 || len(strings.Fields(out.Choices[0].Message.Content)) != 7 {
		t.Errorf("reply must be seven words: %+v", out.Choices)
	}
}

func TestChatNoUsageDirective(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	_, body := postJSON(t, srv, "/v1/chat/completions",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi [[nousage]]"}]}`)
	if strings.Contains(string(body), `"usage"`) {
		t.Fatalf("usage must be absent: %s", body)
	}
}

func TestChatFailDirectives(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	resp, _ := postJSON(t, srv, "/v1/chat/completions",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"[[fail:503]] x"}]}`)
	if resp.StatusCode != 503 {
		t.Fatalf("fail:503 → %d", resp.StatusCode)
	}
	body := `{"model":"gpt-4o","messages":[{"role":"user","content":"[[failonce]] retry me"}]}`
	first, _ := postJSON(t, srv, "/v1/chat/completions", body)
	second, _ := postJSON(t, srv, "/v1/chat/completions", body)
	if first.StatusCode != 503 || second.StatusCode != 200 {
		t.Fatalf("failonce → %d then %d, want 503 then 200", first.StatusCode, second.StatusCode)
	}
}

func TestChatStreamUsageInFinalChunk(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	resp, body := postJSON(t, srv, "/v1/chat/completions",
		`{"model":"gpt-4o","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"a b"}]}`)
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type %q", ct)
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if lines[len(lines)-1] != "data: [DONE]" {
		t.Fatalf("last line %q", lines[len(lines)-1])
	}
	var usageChunks, contentChunks int
	for _, l := range lines {
		if !strings.HasPrefix(l, "data: {") {
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct{ Content string } `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(l, "data: ")), &c); err != nil {
			t.Fatalf("chunk %q: %v", l, err)
		}
		if c.Usage != nil {
			usageChunks++
			if c.Usage.CompletionTokens != 7 || len(c.Choices) != 0 {
				t.Errorf("usage chunk = %s", l)
			}
		}
		for _, ch := range c.Choices {
			if ch.Delta.Content != "" {
				contentChunks++
			}
		}
	}
	if usageChunks != 1 || contentChunks != 7 {
		t.Fatalf("usage chunks %d (want 1), content chunks %d (want 7)", usageChunks, contentChunks)
	}
}

func TestChatStreamWithoutIncludeUsageHasNoUsage(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	_, body := postJSON(t, srv, "/v1/chat/completions",
		`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"a b"}]}`)
	if strings.Contains(string(body), `"usage"`) {
		t.Fatalf("usage must be absent without stream_options.include_usage:\n%s", body)
	}
}

func TestStatsAndReset(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	postJSON(t, srv, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"x"}]}`)
	resp, err := http.Get(srv.URL + "/__stats")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Requests int            `json:"requests"`
		ByPath   map[string]int `json:"byPath"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	if s.Requests != 1 || s.ByPath["/v1/chat/completions"] != 1 {
		t.Fatalf("stats = %+v", s)
	}
	postJSON(t, srv, "/__reset", "")
	resp, _ = http.Get(srv.URL + "/__stats")
	_ = json.NewDecoder(resp.Body).Decode(&s)
	if s.Requests != 0 {
		t.Fatalf("after reset = %+v", s)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd tools/mockllm && go test ./...`
Expected: compile failure — `newHandler` undefined (and no `go.mod`).

- [ ] **Step 3: Write the module and the server**

`tools/mockllm/go.mod`:

```
module github.com/avuru/avuru-obs/tools/mockllm

go 1.26
```

`tools/mockllm/main.go`:

```go
// mockllm is a deterministic model provider for the AI-gateway qualification
// (design/2026-09-22-ai-gateway.md, plan 1). It speaks the OpenAI wire formats
// (chat completions incl. SSE streaming, embeddings, Responses) and Anthropic
// Messages, counts every request it receives, and takes its instructions from
// [[directive]] tokens in the prompt — the only channel that survives a gateway
// untouched. Stdlib only; never a dependency of the hub.
//
// Token rule: prompt_tokens = words across all message contents;
// completion_tokens = 7 (the reply is seven words). The e2e suite asserts
// those exact numbers on the spans the gateway exports.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const reply = "This is a mock reply from mockllm"

const completionTokens = 7

type server struct {
	mu       sync.Mutex
	requests int
	byPath   map[string]int
	// failedOnce records prompts whose [[failonce]] has already fired.
	failedOnce map[string]bool
}

func main() {
	addr := flag.String("addr", ":8089", "listen address")
	flag.Parse()
	log.Printf("mockllm listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, newHandler()))
}

func newHandler() http.Handler {
	s := &server{byPath: map[string]int{}, failedOnce: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", s.count(s.chat))
	mux.HandleFunc("POST /v1/embeddings", s.count(s.embeddings))
	mux.HandleFunc("POST /v1/responses", s.count(s.responses))
	mux.HandleFunc("POST /v1/messages", s.count(s.messages))
	mux.HandleFunc("GET /v1/models", s.count(s.models))
	mux.HandleFunc("GET /__stats", s.stats)
	mux.HandleFunc("POST /__reset", s.reset)
	return mux
}

func (s *server) count(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests++
		s.byPath[r.URL.Path]++
		s.mu.Unlock()
		next(w, r)
	}
}

func (s *server) stats(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"requests": s.requests, "byPath": s.byPath})
}

func (s *server) reset(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.requests = 0
	s.byPath = map[string]int{}
	s.failedOnce = map[string]bool{}
	s.mu.Unlock()
	w.WriteHeader(204)
}

// directives parsed out of the prompt text.
type directives struct {
	noUsage  bool
	failWith int
	failOnce bool
	slow     bool
}

var (
	failRe = regexp.MustCompile(`\[\[fail:(\d{3})\]\]`)
)

func parseDirectives(prompt string) directives {
	d := directives{
		noUsage:  strings.Contains(prompt, "[[nousage]]"),
		failOnce: strings.Contains(prompt, "[[failonce]]"),
		slow:     strings.Contains(prompt, "[[slow]]"),
	}
	if m := failRe.FindStringSubmatch(prompt); m != nil {
		d.failWith, _ = strconv.Atoi(m[1])
	}
	return d
}

// apply answers with the directed failure (returns true) or lets the handler
// continue. [[failonce]] is keyed by the exact prompt so a gateway retry of the
// same request is the one that succeeds.
func (s *server) apply(w http.ResponseWriter, prompt string, d directives) bool {
	if d.failWith != 0 {
		writeJSON(w, d.failWith, map[string]any{"error": map[string]any{
			"message": fmt.Sprintf("mockllm: directed failure %d", d.failWith), "type": "server_error"}})
		return true
	}
	if d.failOnce {
		s.mu.Lock()
		fired := s.failedOnce[prompt]
		s.failedOnce[prompt] = true
		s.mu.Unlock()
		if !fired {
			writeJSON(w, 503, map[string]any{"error": map[string]any{
				"message": "mockllm: failing once", "type": "server_error"}})
			return true
		}
	}
	return false
}

func words(s string) int { return len(strings.Fields(s)) }

// --- OpenAI chat completions -------------------------------------------------

type chatRequest struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	StreamOptions struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
}

// contentText flattens a string or an OpenAI content-part array to text.
func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
			b.WriteString(" ")
		}
		return b.String()
	}
	return string(raw)
}

func (s *server) chat(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}
	var prompt, all strings.Builder
	for _, m := range req.Messages {
		t := contentText(m.Content)
		all.WriteString(t)
		all.WriteString(" ")
		if m.Role == "user" {
			prompt.Reset()
			prompt.WriteString(t)
		}
	}
	d := parseDirectives(prompt.String())
	if s.apply(w, prompt.String(), d) {
		return
	}
	promptTokens := words(all.String())
	id := "chatcmpl-mock-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	usage := map[string]int{
		"prompt_tokens": promptTokens, "completion_tokens": completionTokens,
		"total_tokens": promptTokens + completionTokens,
	}
	if !req.Stream {
		out := map[string]any{
			"id": id, "object": "chat.completion", "created": time.Now().Unix(), "model": req.Model,
			"choices": []map[string]any{{
				"index": 0, "finish_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": reply},
			}},
		}
		if !d.noUsage {
			out["usage"] = usage
		}
		writeJSON(w, 200, out)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(200)
	fl, _ := w.(http.Flusher)
	send := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
		if d.slow {
			time.Sleep(500 * time.Millisecond)
		}
	}
	chunk := func(delta map[string]any, finish any) map[string]any {
		return map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": req.Model,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
		}
	}
	send(chunk(map[string]any{"role": "assistant", "content": ""}, nil))
	for _, wd := range strings.Fields(reply) {
		send(chunk(map[string]any{"content": wd + " "}, nil))
	}
	send(chunk(map[string]any{}, "stop"))
	if req.StreamOptions.IncludeUsage && !d.noUsage {
		send(map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": req.Model,
			"choices": []any{}, "usage": usage,
		})
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	if fl != nil {
		fl.Flush()
	}
}

// --- OpenAI embeddings -------------------------------------------------------

func (s *server) embeddings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}
	var inputs []string
	var one string
	if json.Unmarshal(req.Input, &one) == nil {
		inputs = []string{one}
	} else {
		_ = json.Unmarshal(req.Input, &inputs)
	}
	data := make([]map[string]any, 0, len(inputs))
	tokens := 0
	for i, in := range inputs {
		tokens += words(in)
		data = append(data, map[string]any{"object": "embedding", "index": i, "embedding": []float64{0.1, 0.2, 0.3}})
	}
	writeJSON(w, 200, map[string]any{
		"object": "list", "model": req.Model, "data": data,
		"usage": map[string]int{"prompt_tokens": tokens, "total_tokens": tokens},
	})
}

// --- OpenAI Responses --------------------------------------------------------

func (s *server) responses(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}
	prompt := contentText(req.Input)
	if s.apply(w, prompt, parseDirectives(prompt)) {
		return
	}
	in := words(prompt)
	writeJSON(w, 200, map[string]any{
		"id": "resp-mock", "object": "response", "model": req.Model, "status": "completed",
		"output": []map[string]any{{
			"type": "message", "role": "assistant", "id": "msg-mock", "status": "completed",
			"content": []map[string]any{{"type": "output_text", "text": reply, "annotations": []any{}}},
		}},
		"usage": map[string]int{"input_tokens": in, "output_tokens": completionTokens, "total_tokens": in + completionTokens},
	})
}

// --- Anthropic Messages ------------------------------------------------------

func (s *server) messages(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model    string `json:"model"`
		Stream   bool   `json:"stream"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": err.Error()}})
		return
	}
	var prompt, all strings.Builder
	for _, m := range req.Messages {
		t := contentText(m.Content)
		all.WriteString(t)
		all.WriteString(" ")
		if m.Role == "user" {
			prompt.Reset()
			prompt.WriteString(t)
		}
	}
	d := parseDirectives(prompt.String())
	if s.apply(w, prompt.String(), d) {
		return
	}
	in := words(all.String())
	if !req.Stream {
		out := map[string]any{
			"id": "msg-mock", "type": "message", "role": "assistant", "model": req.Model,
			"content":     []map[string]any{{"type": "text", "text": reply}},
			"stop_reason": "end_turn", "stop_sequence": nil,
		}
		if !d.noUsage {
			out["usage"] = map[string]int{"input_tokens": in, "output_tokens": completionTokens}
		}
		writeJSON(w, 200, out)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(200)
	fl, _ := w.(http.Flusher)
	ev := func(name string, v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
		if fl != nil {
			fl.Flush()
		}
		if d.slow {
			time.Sleep(500 * time.Millisecond)
		}
	}
	ev("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": "msg-mock", "type": "message", "role": "assistant", "model": req.Model, "content": []any{},
		"usage": map[string]int{"input_tokens": in, "output_tokens": 0}}})
	ev("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
	for _, wd := range strings.Fields(reply) {
		ev("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": wd + " "}})
	}
	ev("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
	delta := map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil}}
	if !d.noUsage {
		delta["usage"] = map[string]int{"output_tokens": completionTokens}
	}
	ev("message_delta", delta)
	ev("message_stop", map[string]any{"type": "message_stop"})
}

func (s *server) models(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"object": "list", "data": []map[string]any{
		{"id": "gpt-4o", "object": "model"}, {"id": "gpt-4o-mini", "object": "model"},
		{"id": "text-embedding-3-small", "object": "model"}, {"id": "claude-sonnet-4-5", "object": "model"},
	}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd tools/mockllm && go vet ./... && go test ./...`
Expected: `ok  github.com/avuru/avuru-obs/tools/mockllm`

- [ ] **Step 5: Commit**

```bash
git add tools/mockllm/go.mod tools/mockllm/main.go tools/mockllm/main_test.go
git commit -S -m "test(ai-gateway): add mockllm, a deterministic OpenAI/Anthropic-shaped provider"
```

---

### Task 3: Mock provider — embeddings, Responses, Messages tests + image + `make check`

**Files:**
- Modify: `tools/mockllm/main_test.go`
- Create: `tools/mockllm/Dockerfile`
- Modify: `Makefile` (`check` target)

- [ ] **Step 1: Add the failing tests for the other three surfaces**

Append to `tools/mockllm/main_test.go`:

```go
func TestEmbeddings(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	resp, body := postJSON(t, srv, "/v1/embeddings",
		`{"model":"text-embedding-3-small","input":["one two","three"]}`)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var out struct {
		Data  []struct{ Index int } `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 2 || out.Usage.PromptTokens != 3 {
		t.Fatalf("out = %+v", out)
	}
}

func TestResponses(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	_, body := postJSON(t, srv, "/v1/responses", `{"model":"gpt-4o","input":"one two three four"}`)
	var out struct {
		Output []struct{ Type string } `json:"output"`
		Usage  struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v\n%s", err, body)
	}
	if len(out.Output) != 1 || out.Output[0].Type != "message" || out.Usage.InputTokens != 4 || out.Usage.OutputTokens != 7 {
		t.Fatalf("out = %+v", out)
	}
}

func TestAnthropicMessages(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	_, body := postJSON(t, srv, "/v1/messages",
		`{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"one two"}]}`)
	var out struct {
		Type    string `json:"type"`
		Content []struct{ Type, Text string } `json:"content"`
		Usage   struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v\n%s", err, body)
	}
	if out.Type != "message" || len(out.Content) != 1 || out.Usage.InputTokens != 2 || out.Usage.OutputTokens != 7 {
		t.Fatalf("out = %+v", out)
	}

	_, stream := postJSON(t, srv, "/v1/messages",
		`{"model":"claude-sonnet-4-5","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"x"}]}`)
	for _, want := range []string{"event: message_start", "event: content_block_delta", "event: message_delta", `"output_tokens":7`, "event: message_stop"} {
		if !strings.Contains(string(stream), want) {
			t.Errorf("stream lacks %q:\n%s", want, stream)
		}
	}
}
```

- [ ] **Step 2: Run the tests**

Run: `cd tools/mockllm && go test ./...`
Expected: PASS (the handlers already exist from Task 2; this step proves the three other surfaces against their wire shapes). If any fails, fix the handler — the test encodes the shape Bifrost expects from a real provider.

- [ ] **Step 3: Add the image**

`tools/mockllm/Dockerfile` (build from the REPO ROOT, like the other Dockerfiles):

```dockerfile
# mockllm — deterministic mock model provider for the AI-gateway e2e. Stdlib
# only, so the build is a plain `go build`; distroless like the gateway.
FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY tools/mockllm/ .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /mockllm .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /mockllm /mockllm
EXPOSE 8089
ENTRYPOINT ["/mockllm"]
```

- [ ] **Step 4: Gate it in `make check`**

In `Makefile`, add after the `CLIENTS := cli grafana-datasource` line:

```make
# Test-support tools under tools/ that are their own Go module and ship as an
# image the e2e overlays build — a break there breaks an e2e, so `check` gates it.
TOOLS := mockllm
```

and in the `check` target, after the `clients` loop:

```make
	@for x in $(TOOLS); do \
		echo "== tools/$$x"; \
		( cd tools/$$x && go build ./... && go vet ./... && go test ./... ) || exit 1; \
	done
```

- [ ] **Step 5: Verify the image builds and `check` still passes on the tools half**

Run:
```bash
docker build -f tools/mockllm/Dockerfile -t avuru-obs-mockllm:local . && for x in mockllm; do (cd tools/$x && go build ./... && go vet ./... && go test ./...); done
```
Expected: image built; `ok`.

- [ ] **Step 6: Commit**

```bash
git add tools/mockllm/main_test.go tools/mockllm/Dockerfile Makefile
git commit -S -m "test(ai-gateway): mockllm embeddings/Responses/Messages, image and check gate"
```

---

### Task 4: Bifrost config, collector config, compose overlay, make targets

**Files:**
- Create: `deploy/compose/aigateway/bifrost.config.json`
- Create: `deploy/compose/aigateway/bifrost.config.content-on.json`
- Create: `deploy/compose/gateway/config.aigateway-qual.yaml`
- Create: `deploy/compose/docker-compose.aigateway-e2e.yaml`
- Modify: `Makefile`

**Interfaces:**
- Produces: host ports the e2e reads — hub `18086`, ClickHouse HTTP `18125`, collector OTLP/HTTP `4348`, Bifrost `18090`, mockllm `18091`; compose project `avuru-obs-aigateway-e2e`; env `AVURUOBS_AIGATEWAY_CONFIG` selects the Bifrost config file.

- [ ] **Step 1: Write the Bifrost config (content OFF at both controls)**

`deploy/compose/aigateway/bifrost.config.json`:

```json
{
  "client": {
    "drop_excess_requests": false,
    "enforce_auth_on_inference": true,
    "disable_content_logging": true
  },
  "providers": {
    "openai": {
      "keys": [
        { "name": "mock", "value": "env.MOCK_OPENAI_API_KEY", "models": [], "weight": 1.0 }
      ],
      "network_config": {
        "base_url": "http://mockllm:8089",
        "default_request_timeout_in_seconds": 30,
        "max_retries": 1
      }
    },
    "anthropic": {
      "keys": [
        { "name": "mock", "value": "env.MOCK_ANTHROPIC_API_KEY", "models": [], "weight": 1.0 }
      ],
      "network_config": {
        "base_url": "http://mockllm:8089",
        "default_request_timeout_in_seconds": 30,
        "max_retries": 1
      }
    }
  },
  "governance": {
    "auth_config": { "is_enabled": false }
  },
  "config_store": {
    "enabled": true,
    "type": "sqlite",
    "config": { "path": "/app/data/config.db" }
  },
  "logs_store": { "enabled": false },
  "plugins": [
    {
      "name": "otel",
      "enabled": true,
      "config": {
        "collector_url": "http://gateway:4318/v1/traces",
        "protocol": "http",
        "trace_type": "genai_extension",
        "service_name": "ai-gateway",
        "disable_content_logging": true,
        "disable_root_span_content": true,
        "metrics_enabled": false
      }
    }
  ]
}
```

Notes that the probe step below turns into recorded facts: `network_config.base_url` is the documented way to point a stock provider at a compatible endpoint; if Bifrost rejects it for `openai`/`anthropic`, the fallback is a custom provider (`custom_provider_config.base_provider_type`) — record whichever worked. `max_retries: 1` is deliberate: the retry classification test needs one retry.

- [ ] **Step 2: Write the content-ON twin**

`deploy/compose/aigateway/bifrost.config.content-on.json`: identical to the file above except
`"disable_content_logging": false` in `client` **and** `"disable_content_logging": false, "disable_root_span_content": false` in the otel plugin config. (Copy the file and change those three values — no other difference, so the two runs differ only in the controls under test.)

- [ ] **Step 3: Collector config without redaction**

`deploy/compose/gateway/config.aigateway-qual.yaml`:

```yaml
# Gateway collector config for the AI-gateway QUALIFICATION overlay.
#
# Deliberately WITHOUT transform/genai: the qualification measures Bifrost's
# own content controls, and our redaction stage would hide a failure of theirs.
# The shipped pipelines (config.yaml, the chart) keep the redaction — it is only
# absent here, only for this measurement.
receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 0.0.0.0:4317
      http:
        endpoint: 0.0.0.0:4318

processors:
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

service:
  extensions: [health_check]
  pipelines:
    traces:
      receivers: [otlp]
      processors: [batch]
      exporters: [clickhouse]
```

- [ ] **Step 4: The overlay**

`deploy/compose/docker-compose.aigateway-e2e.yaml`:

```yaml
# OPT-IN overlay: AI-gateway qualification (design/2026-09-22-ai-gateway.md,
# plan 1). The default stack is untouched — without this file nothing here
# exists. Isolated project name + remapped host ports so it can run beside a
# live stack on a shared machine (agent_docs/testing.md).
#
#   make e2e-aigateway              # content OFF at both Bifrost controls (the shipped default)
#   make e2e-aigateway-content-on   # content ON — proves the suppression assertion can fail
#
# Bifrost is pinned BY DIGEST; the value must match agent_docs/tech_stack.md.
services:
  hub:
    ports: !override
      - "18086:8080"
    environment:
      AVURUOBS_MODULES: "core,logs,infra-metrics,profiling,error-tracking,alerting,mcp,ai"

  migrate:
    environment:
      AVURUOBS_MODULES: "core,logs,infra-metrics,profiling,error-tracking,alerting,mcp,ai"

  clickhouse:
    ports: !override
      - "127.0.0.1:18125:8123"
      - "127.0.0.1:18126:9000"

  gateway:
    volumes: !override
      - ./gateway/config.aigateway-qual.yaml:/etc/avuru/config.yaml:ro
    ports: !override
      - "4347:4317"
      - "4348:4318"
      - "127.0.0.1:13153:13133"

  # HotROD is not needed here and would only add noise to otel_traces.
  demo:
    profiles: ["never"]
  ui:
    profiles: ["never"]

  mockllm:
    image: avuru-obs-mockllm:local
    build:
      context: ../..
      dockerfile: tools/mockllm/Dockerfile
    ports:
      - "127.0.0.1:18091:8089"

  ai-gateway:
    # Manifest-list digest (arch-independent) — see agent_docs/tech_stack.md.
    image: maximhq/bifrost@sha256:BIFROST_DIGEST
    environment:
      # The mock ignores credentials; these exist so Bifrost's `env.` references
      # resolve. They are the strings the "no credential in telemetry" check
      # searches for.
      MOCK_OPENAI_API_KEY: mock-openai-secret-3f1c
      MOCK_ANTHROPIC_API_KEY: mock-anthropic-secret-9b2e
    volumes:
      - ai-gateway-data:/app/data
      - ./aigateway/${AVURUOBS_AIGATEWAY_CONFIG:-bifrost.config.json}:/app/data/config.json:ro
    ports:
      - "127.0.0.1:18090:8080"
    depends_on:
      - mockllm
      - gateway

volumes:
  ai-gateway-data:
```

Replace `BIFROST_DIGEST` with the digest from Task 1 (the full `sha256:…` hex).

- [ ] **Step 5: Make targets**

Append to `Makefile` after the `e2e-compat` block:

```make
# OPT-IN AI-gateway qualification (design/2026-09-22-ai-gateway.md, plan 1):
# Bifrost by digest + mockllm + a collector WITHOUT content redaction, so the
# gateway's own content controls are what gets measured. Isolated project name
# and remapped host ports (deploy/compose/docker-compose.aigateway-e2e.yaml).
AIGATEWAY_COMPOSE := docker compose -p avuru-obs-aigateway-e2e \
	-f deploy/compose/docker-compose.yaml \
	-f deploy/compose/docker-compose.aigateway-e2e.yaml
# The same prefix, relative to e2e/ — the suite drives `docker compose restart`
# and `stop hub` itself for the persistence and outage checks.
AIGATEWAY_COMPOSE_ARGS := -p avuru-obs-aigateway-e2e \
	-f ../deploy/compose/docker-compose.yaml \
	-f ../deploy/compose/docker-compose.aigateway-e2e.yaml

e2e-aigateway: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e-aigateway:
	$(AIGATEWAY_COMPOSE) down -v --remove-orphans
	$(AIGATEWAY_COMPOSE) up -d --build --wait clickhouse hub
	$(AIGATEWAY_COMPOSE) up -d --build gateway mockllm ai-gateway
	cd e2e && AVURUOBS_E2E_AIGATEWAY=1 \
		AVURUOBS_E2E_HUB_URL=http://localhost:18086 \
		AVURUOBS_E2E_CH_URL=http://localhost:18125 \
		AVURUOBS_E2E_COMPOSE_ARGS="$(AIGATEWAY_COMPOSE_ARGS)" \
		go test -tags=e2e -count=1 -v -run 'AIGatewayQual' ./... ; rc=$$? ; \
	cd .. && $(AIGATEWAY_COMPOSE) down -v && exit $$rc

# Content ON at both controls: the sentinel MUST show up. This is the run that
# proves the suppression test in e2e-aigateway is capable of failing.
e2e-aigateway-content-on: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e-aigateway-content-on: export AVURUOBS_AIGATEWAY_CONFIG := bifrost.config.content-on.json
e2e-aigateway-content-on:
	$(AIGATEWAY_COMPOSE) down -v --remove-orphans
	$(AIGATEWAY_COMPOSE) up -d --build --wait clickhouse hub
	$(AIGATEWAY_COMPOSE) up -d --build gateway mockllm ai-gateway
	cd e2e && AVURUOBS_E2E_AIGATEWAY=1 AVURUOBS_E2E_AIGATEWAY_CONTENT_ON=1 \
		AVURUOBS_E2E_HUB_URL=http://localhost:18086 \
		AVURUOBS_E2E_CH_URL=http://localhost:18125 \
		go test -tags=e2e -count=1 -v -run 'AIGatewayQual_ContentOnIsDetectable' ./... ; rc=$$? ; \
	cd .. && $(AIGATEWAY_COMPOSE) down -v && exit $$rc
```

Add `e2e-aigateway e2e-aigateway-content-on` to the `.PHONY` line.

- [ ] **Step 6: Boot the overlay and probe — this step RECORDS facts**

Run:
```bash
AVURUOBS_AUTH_ADMIN_PASSWORD=e2e-admin-pw docker compose -p avuru-obs-aigateway-e2e \
  -f deploy/compose/docker-compose.yaml -f deploy/compose/docker-compose.aigateway-e2e.yaml \
  up -d --build --wait clickhouse hub
docker compose -p avuru-obs-aigateway-e2e -f deploy/compose/docker-compose.yaml \
  -f deploy/compose/docker-compose.aigateway-e2e.yaml up -d --build gateway mockllm ai-gateway
sleep 5
docker compose -p avuru-obs-aigateway-e2e -f deploy/compose/docker-compose.yaml \
  -f deploy/compose/docker-compose.aigateway-e2e.yaml logs ai-gateway | tail -40
curl -s -o /dev/null -w '%{http_code}\n' http://localhost:18090/api/governance/virtual-keys
curl -s -X POST http://localhost:18090/api/governance/virtual-keys -H 'Content-Type: application/json' \
  -d '{"name":"probe","allow_all_providers":true}' | tee /tmp/vk-create.json; echo
```
Expected: Bifrost logs show the config loaded from `/app/data/config.json`, the two providers registered, the otel plugin started; the GET answers `200`; the POST answers 2xx with a JSON body. **Write down** (they go in the runbook in Task 12):

1. whether Bifrost accepted the read-only bind-mounted `config.json` inside the data volume (if it refuses to start because it wants to write it, drop `:ro` and note it);
2. the create response shape — top-level `id`/`value`, or wrapped under `virtual_key`;
3. the field that carries a budget on create (`budget` object or `budgets` array) and the reset-duration format it accepted (`1M` / `1h`);
4. whether `network_config.base_url` was honoured (a probe chat call below reaches the mock: `curl -s http://localhost:18091/__stats` shows `requests: 1` after one `POST /v1/chat/completions` with `x-bf-vk: <value>`);
5. the Bifrost version string from its logs or `GET /api/version` if it exists.

Then tear down:
```bash
docker compose -p avuru-obs-aigateway-e2e -f deploy/compose/docker-compose.yaml \
  -f deploy/compose/docker-compose.aigateway-e2e.yaml down -v
```

If fact 4 fails (the provider call never reaches the mock), fix the config by switching to a custom provider before continuing — nothing below works without it. If nothing makes it work, this is a **blocking gap**: record it in Task 12 and stop.

- [ ] **Step 7: Commit**

```bash
git add deploy/compose/aigateway deploy/compose/gateway/config.aigateway-qual.yaml deploy/compose/docker-compose.aigateway-e2e.yaml Makefile
git commit -S -m "test(ai-gateway): opt-in qualification overlay (Bifrost by digest, mockllm)"
```

---

### Task 5: e2e helpers — virtual-key admin, inference, mock stats, span reader, compose control

**Files:**
- Create: `e2e/aigateway_helpers_test.go`

**Interfaces:**
- Consumes (already in package `e2e`, `dropin_test.go`): `envOr(key, def string) string`, `chURL string`, `poll(t *testing.T, d time.Duration, fn func() error)`, `hubURL string`.
- Produces: `requireAIGatewayE2E(t)`, `aigwURL`, `mockLLMURL`, `vkSpec`/`vkProviderConfig`/`vkBudget`/`vkRateLimit`, `createdVK{ID, Value}`, `createVK(t, vkSpec) createdVK`, `updateVK(t, id string, patch map[string]any)`, `deleteVK(id string) error`, `chat(t, vk, model, prompt string, stream bool) callResult`, `postJSON(t, url, vk string, body any) callResult`, `callResult{Status int; Body string}`, `mockRequests(t) int`, `resetMock(t)`, `gwSpan` + `gatewaySpans(t, vkID string) []gwSpan`, `waitSpans(t, vkID string, n int) []gwSpan`, `chCount(t, where string) int`, `composeAIGateway(t, args ...string)`, `waitAIGatewayReady(t)`.

- [ ] **Step 1: Write the helpers**

`e2e/aigateway_helpers_test.go`:

```go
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
)

func requireAIGatewayE2E(t *testing.T) {
	t.Helper()
	if os.Getenv("AVURUOBS_E2E_AIGATEWAY") != "1" {
		t.Skip("set AVURUOBS_E2E_AIGATEWAY=1 (needs docker-compose.aigateway-e2e.yaml — make e2e-aigateway)")
	}
}

// --- virtual keys ------------------------------------------------------------

type vkProviderConfig struct {
	Provider      string   `json:"provider"`
	AllowedModels []string `json:"allowed_models,omitempty"`
	Weight        float64  `json:"weight,omitempty"`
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

// vkSpec is the create body. The budget field name is the one Task 4 step 6
// recorded — `budget` per the governance docs; if the probe recorded `budgets`
// (an array), change the tag here and in plan 3's client together.
type vkSpec struct {
	Name              string             `json:"name"`
	AllowAllProviders bool               `json:"allow_all_providers,omitempty"`
	ProviderConfigs   []vkProviderConfig `json:"provider_configs,omitempty"`
	Budget            *vkBudget          `json:"budget,omitempty"`
	RateLimit         *vkRateLimit       `json:"rate_limit,omitempty"`
	IsActive          *bool              `json:"is_active,omitempty"`
	ExpiresAt         string             `json:"expires_at,omitempty"`
}

// createdVK is the two things a key is: the id the exported spans carry
// (virtual_key_id) and the raw value a client presents (x-bf-vk).
type createdVK struct{ ID, Value string }

func createVK(t *testing.T, spec vkSpec) createdVK {
	t.Helper()
	if !spec.AllowAllProviders && len(spec.ProviderConfigs) == 0 {
		spec.AllowAllProviders = true
	}
	body, _ := json.Marshal(spec)
	resp, err := http.Post(aigwURL+"/api/governance/virtual-keys", "application/json", bytes.NewReader(body))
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
// object at the top level, or wrapped under "virtual_key" — and fails with the
// raw body otherwise, so the runbook can quote what was actually met.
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
	req, _ := http.NewRequest(http.MethodPut, aigwURL+"/api/governance/virtual-keys/"+url.PathEscape(id), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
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
	req, _ := http.NewRequest(http.MethodDelete, aigwURL+"/api/governance/virtual-keys/"+url.PathEscape(id), nil)
	resp, err := http.DefaultClient.Do(req)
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
func gatewaySpans(t *testing.T, vkID string) []gwSpan {
	t.Helper()
	raw := chQuery(t, fmt.Sprintf(
		`SELECT SpanName, StatusCode, StatusMessage, SpanAttributes FROM otel.otel_traces WHERE SpanAttributes['virtual_key_id'] = '%s' ORDER BY Timestamp FORMAT JSONEachRow`, vkID))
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
		resp, err := http.Get(aigwURL + "/api/governance/virtual-keys")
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
```

- [ ] **Step 2: Compile the e2e package**

Run: `cd e2e && go vet -tags=e2e ./...`
Expected: no errors. (If `poll`'s signature differs from `poll(t, d, fn)`, read `e2e/dropin_test.go` and adapt the three call sites here — do not add a second poll.)

- [ ] **Step 3: Commit**

```bash
git add e2e/aigateway_helpers_test.go
git commit -S -m "test(ai-gateway): qualification helpers (virtual keys, inference, span reader)"
```

---

### Task 6: Native APIs and usage — chat, streaming, embeddings, Responses, Messages

**Files:**
- Create: `e2e/aigateway_qual_test.go`

- [ ] **Step 1: Write the tests**

`e2e/aigateway_qual_test.go`:

```go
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
	"net/http"
	"strings"
	"testing"
	"time"
)

// A prompt whose words are countable and whose sentinel must never be stored.
const sentinel = "SENTINEL-DO-NOT-STORE-7f3a"

func TestAIGatewayQual_ChatCompletionsWithUsage(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-chat"})
	before := mockRequests(t)

	r := chat(t, vk.Value, "gpt-4o", "one two three", false)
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
	if s.Model != "gpt-4o" {
		t.Errorf("gen_ai.request.model = %q; attrs=%v", s.Model, s.Attrs)
	}
	if s.Provider == "" {
		t.Errorf("gen_ai.provider.name missing; attrs=%v", s.Attrs)
	}
	t.Logf("RECORD span name=%q status=%q attrs=%v", s.Name, s.Status, s.Attrs)
}

func TestAIGatewayQual_StreamingUsage(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-stream"})

	r := chat(t, vk.Value, "gpt-4o", "stream one two", true)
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
		"model": "text-embedding-3-small", "input": []string{"one two", "three"},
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
		"model": "gpt-4o", "input": "one two three four",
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
		"model": "claude-sonnet-4-5", "max_tokens": 64,
		"messages": []map[string]string{{"role": "user", "content": "one two"}},
	})
	if r.Status == 404 {
		// The native Anthropic path may be mounted at /v1/messages on this line.
		r = postJSON(t, aigwURL+"/v1/messages", vk.Value, map[string]any{
			"model": "claude-sonnet-4-5", "max_tokens": 64,
			"messages": []map[string]string{{"role": "user", "content": "one two"}},
		})
		t.Log("RECORD anthropic native path is /v1/messages (not /anthropic/v1/messages)")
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
```

- [ ] **Step 2: Run the suite**

Run: `make e2e-aigateway`
Expected: the five tests above PASS; each prints `RECORD …` lines. Keep the output — Task 12 copies the span names and attribute keys into the runbook. A failure on a *shape* (an attribute key named differently) is a recorded fact, not a test to loosen: update `gatewaySpans` to the real key only if the docs were wrong about the name, and say so in the runbook.

- [ ] **Step 3: Commit**

```bash
git add e2e/aigateway_qual_test.go
git commit -S -m "test(ai-gateway): qualify native APIs, streaming usage and identity attributes"
```

---

### Task 7: Content suppression at both controls, no credential in telemetry, vacuity check

**Files:**
- Modify: `e2e/aigateway_qual_test.go`

- [ ] **Step 1: Write the tests**

Append:

```go
// sentinelRows counts stored rows that carry the sentinel anywhere a prompt or
// completion could land: span attributes, span events, resource attributes and
// the span name. The collector in this overlay runs NO redaction, so a hit here
// is Bifrost's content control failing, not ours succeeding.
func sentinelRows(t *testing.T, vkID, needle string) int {
	t.Helper()
	return chCount(t, fmt.Sprintf(`SpanAttributes['virtual_key_id'] = '%s' AND (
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
	r := chat(t, vk.Value, "gpt-4o", "please remember "+sentinel, false)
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
	_ = chat(t, vk.Value, "gpt-4o", "logs "+sentinel, false)
	resp, err := http.Get(aigwURL + "/api/logs?limit=50")
	if err != nil {
		t.Fatalf("GET /api/logs: %v", err)
	}
	defer resp.Body.Close()
	body := make([]byte, 1<<20)
	n, _ := resp.Body.Read(body)
	t.Logf("RECORD GET /api/logs -> %s", resp.Status)
	if strings.Contains(string(body[:n]), sentinel) {
		t.Errorf("gateway logs surface returned the prompt sentinel with client.disable_content_logging=true")
	}
}

func TestAIGatewayQual_NoCredentialInTelemetry(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-cred"})
	_ = chat(t, vk.Value, "gpt-4o", "credential probe", false)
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
	_ = chat(t, vk.Value, "gpt-4o", "please remember "+sentinel, false)
	waitSpans(t, vk.ID, 1)
	if n := sentinelRows(t, vk.ID, sentinel); n == 0 {
		t.Fatalf("content logging ON at both controls, yet the sentinel never reached otel_traces — the OFF assertion is vacuous")
	}
}
```

Add `"os"` to the imports of `aigateway_qual_test.go`.

- [ ] **Step 2: Run both targets**

Run: `make e2e-aigateway && make e2e-aigateway-content-on`
Expected: the OFF run passes the three suppression tests; the ON run passes `ContentOnIsDetectable`. If the ON run fails, Bifrost's `genai_extension` trace type never exports content and the OFF tests must be re-read as "no evidence" — record that honestly in Task 12; it is not a gap (less content is not a problem) but the matrix must not claim a verified control it could not observe.

- [ ] **Step 3: Commit**

```bash
git add e2e/aigateway_qual_test.go
git commit -S -m "test(ai-gateway): qualify content suppression at both controls and credential hygiene"
```

---

### Task 8: Governance — missing key, revoked, disallowed model, expired, request rate limit

**Files:**
- Modify: `e2e/aigateway_qual_test.go`

- [ ] **Step 1: Write the tests**

Append:

```go
func TestAIGatewayQual_NoKeyIsRefusedBeforeProvider(t *testing.T) {
	requireAIGatewayE2E(t)
	before := mockRequests(t)
	r := chat(t, "", "gpt-4o", "no key", false)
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
	if r := chat(t, vk.Value, "gpt-4o", "still live", false); r.Status != 200 {
		t.Fatalf("live key: %d %s", r.Status, r.Body)
	}
	updateVK(t, vk.ID, map[string]any{"is_active": false})
	before := mockRequests(t)
	r := chat(t, vk.Value, "gpt-4o", "after revoke", false)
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
	r = chat(t, vk2.Value, "gpt-4o", "after delete", false)
	if r.Status/100 == 2 {
		t.Errorf("deleted key still infers: %d", r.Status)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times with a deleted key", got)
	}
}

func TestAIGatewayQual_DisallowedModelFailsBeforeProvider(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-models", ProviderConfigs: []vkProviderConfig{
		{Provider: "openai", AllowedModels: []string{"gpt-4o-mini"}, Weight: 1},
	}})
	if r := chat(t, vk.Value, "gpt-4o-mini", "allowed", false); r.Status != 200 {
		t.Fatalf("allowed model: %d %s", r.Status, r.Body)
	}
	before := mockRequests(t)
	r := chat(t, vk.Value, "gpt-4o", "not allowed", false)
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
		"model": "claude-sonnet-4-5", "messages": []map[string]string{{"role": "user", "content": "x"}},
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
	vk := createVK(t, vkSpec{Name: "qual-expired", ExpiresAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)})
	before := mockRequests(t)
	r := chat(t, vk.Value, "gpt-4o", "expired", false)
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
	if r := chat(t, vk.Value, "gpt-4o", "first", false); r.Status != 200 {
		t.Fatalf("first call: %d %s", r.Status, r.Body)
	}
	before := mockRequests(t)
	r := chat(t, vk.Value, "gpt-4o", "second", false)
	if r.Status != 429 {
		t.Errorf("second call → %d, want 429 (request_limited): %s", r.Status, r.Body)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times past the request limit", got)
	}
}
```

- [ ] **Step 2: Run**

Run: `make e2e-aigateway`
Expected: PASS. Each `RECORD` line goes into the runbook's "rejection codes" table.

- [ ] **Step 3: Commit**

```bash
git add e2e/aigateway_qual_test.go
git commit -S -m "test(ai-gateway): qualify key revocation, expiry, model allowlist and rate limit"
```

---

### Task 9: Budgets — 402 after the limit, and persisted across a gateway restart

**Files:**
- Modify: `e2e/aigateway_qual_test.go`

- [ ] **Step 1: Write the test**

Append:

```go
// Budgets are the capability the whole feature is for. Bifrost prices a request
// from its own model catalog; gpt-4o at ~20 tokens costs on the order of 1e-4
// USD, so a 1e-5 budget is exceeded by the first successful call. The SECOND
// call must be refused, and still refused after the gateway restarts — the
// embedded store, not memory, is the authority.
func TestAIGatewayQual_BudgetBlocksAndPersists(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-budget", Budget: &vkBudget{MaxLimit: 0.00001, ResetDuration: "1M"}})

	if r := chat(t, vk.Value, "gpt-4o", "budget probe one two three four five six seven eight", false); r.Status != 200 {
		t.Fatalf("first call under budget: %d %s", r.Status, r.Body)
	}
	// Spend is recorded after the response; give the gateway a moment.
	var last callResult
	poll(t, 20*time.Second, func() error {
		last = chat(t, vk.Value, "gpt-4o", "budget probe again", false)
		if last.Status != 402 {
			return fmt.Errorf("call after limit → %d, want 402", last.Status)
		}
		return nil
	})
	t.Logf("RECORD budget exceeded → %d %s", last.Status, last.Body)
	before := mockRequests(t)
	if r := chat(t, vk.Value, "gpt-4o", "still over", false); r.Status != 402 {
		t.Errorf("third call → %d, want 402", r.Status)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times past the budget", got)
	}

	composeAIGateway(t, "restart", "ai-gateway")
	waitAIGatewayReady(t)
	r := chat(t, vk.Value, "gpt-4o", "after restart", false)
	if r.Status != 402 {
		t.Errorf("after gateway restart → %d, want 402: budget state was not persisted (%s)", r.Status, r.Body)
	}
	// And the key itself survived the restart (it is still known, just over budget).
	if r.Status == 401 {
		t.Errorf("after restart the key is unknown: the config store did not persist virtual keys")
	}
}
```

- [ ] **Step 2: Run**

Run: `make e2e-aigateway`
Expected: PASS. If the second call never turns 402, read `docker compose … logs ai-gateway` for the pricing-catalog fetch: an offline gateway that prices everything at zero cannot enforce a monetary budget. That is a recorded fact with product consequences (the chart must allow the catalog fetch, or budgets are token-only); record it in Task 12 as **G-pricing** and decide at the gate — it is blocking for monetary budgets, not for the integration.

- [ ] **Step 3: Commit**

```bash
git add e2e/aigateway_qual_test.go
git commit -S -m "test(ai-gateway): qualify budget rejection and persistence across restart"
```

---

### Task 10: Classification — missing usage, retry without double count, cancelled stream

**Files:**
- Modify: `e2e/aigateway_qual_test.go`

- [ ] **Step 1: Write the tests**

Append:

```go
// A provider that reports no usage must produce a span WITHOUT usage
// attributes — never zeros. Plan 4 classifies that span as "usage unknown".
func TestAIGatewayQual_MissingUsageIsAbsentNotZero(t *testing.T) {
	requireAIGatewayE2E(t)
	vk := createVK(t, vkSpec{Name: "qual-nousage"})
	if r := chat(t, vk.Value, "gpt-4o", "no usage [[nousage]]", false); r.Status != 200 {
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
	r := chat(t, vk.Value, "gpt-4o", "retry me [[failonce]]", false)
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
	body := `{"model":"gpt-4o","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"slow one [[slow]]"}]}`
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
```

- [ ] **Step 2: Run**

Run: `make e2e-aigateway`
Expected: PASS; three more `RECORD` lines for the runbook.

- [ ] **Step 3: Commit**

```bash
git add e2e/aigateway_qual_test.go
git commit -S -m "test(ai-gateway): qualify missing-usage, retry and cancelled-stream span shapes"
```

---

### Task 11: Availability — inference continues with the hub stopped

**Files:**
- Modify: `e2e/aigateway_qual_test.go`

- [ ] **Step 1: Write the test**

Append:

```go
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
	if r := chat(t, vk.Value, "gpt-4o", "hub is down", false); r.Status != 200 {
		t.Errorf("inference with the hub stopped → %d %s", r.Status, r.Body)
	}
	if r := chat(t, "", "gpt-4o", "hub is down, no key", false); r.Status != 401 {
		t.Errorf("enforcement with the hub stopped → %d, want 401 — controls must not relax during an outage", r.Status)
	}
}
```

- [ ] **Step 2: Run**

Run: `make e2e-aigateway`
Expected: PASS (the whole suite, end to end, twice in a row to catch state leaking between tests: run it a second time before committing).

- [ ] **Step 3: Commit**

```bash
git add e2e/aigateway_qual_test.go
git commit -S -m "test(ai-gateway): qualify inference availability during a hub outage"
```

---

### Task 12: Admin-auth probe, RTK sample, capability matrix and the gate

**Files:**
- Create: `docs/runbooks/ai-gateway-qualification.md`
- Modify: `agent_docs/tech_stack.md` (only if a probe corrected a pin note)

- [ ] **Step 1: Probe the management-API authentication (plan 3's client needs the mechanism)**

Boot the overlay by hand with a third config that turns admin auth on — do NOT commit this file; it is a probe:

```bash
jq '.governance.auth_config = {"is_enabled": true, "admin_username": "avuru", "admin_password": "probe-pw-1"}' \
  deploy/compose/aigateway/bifrost.config.json > /tmp/bifrost.auth.json
cp /tmp/bifrost.auth.json deploy/compose/aigateway/bifrost.config.auth-probe.json
AVURUOBS_AUTH_ADMIN_PASSWORD=e2e-admin-pw AVURUOBS_AIGATEWAY_CONFIG=bifrost.config.auth-probe.json \
  docker compose -p avuru-obs-aigateway-e2e -f deploy/compose/docker-compose.yaml \
  -f deploy/compose/docker-compose.aigateway-e2e.yaml up -d --build --wait clickhouse hub
AVURUOBS_AIGATEWAY_CONFIG=bifrost.config.auth-probe.json docker compose -p avuru-obs-aigateway-e2e \
  -f deploy/compose/docker-compose.yaml -f deploy/compose/docker-compose.aigateway-e2e.yaml \
  up -d --build gateway mockllm ai-gateway
sleep 5
echo '--- no credentials'; curl -s -o /dev/null -w '%{http_code}\n' http://localhost:18090/api/governance/virtual-keys
echo '--- basic';  curl -s -o /dev/null -w '%{http_code}\n' -u avuru:probe-pw-1 http://localhost:18090/api/governance/virtual-keys
echo '--- bearer'; curl -s -o /dev/null -w '%{http_code}\n' -H 'Authorization: Bearer probe-pw-1' http://localhost:18090/api/governance/virtual-keys
echo '--- inference with a VK is unaffected by admin auth'
docker compose -p avuru-obs-aigateway-e2e -f deploy/compose/docker-compose.yaml -f deploy/compose/docker-compose.aigateway-e2e.yaml down -v
rm deploy/compose/aigateway/bifrost.config.auth-probe.json
```

Record: which of the three answered 200 (that is the mechanism plan 3's client implements), whether a session endpoint (`POST /api/auth/login` or similar) exists instead, and whether inference with a virtual key still worked while the management API required admin credentials.

- [ ] **Step 2: Capture an RTK sample**

Install the pinned RTK release (`brew install rtk-ai/tap/rtk` if the tap exists at that tag, otherwise the release binary from `gh release download <RTK_TAG> -R rtk-ai/rtk`), run a couple of commands through it, then:

```bash
rtk --version
rtk gain --all --format json | head -60
```

Record the version banner and the JSON (with the field names exactly as printed — `summary.total_commands`, `summary.total_input`, `summary.total_output`, `summary.total_saved`, `summary.avg_savings_pct`, and the per-entry keys of `daily[]`). Plan 4's exporter decodes this shape. If RTK cannot be installed on this machine, record the shape from `docs/guide/analytics/gain.md` in the RTK repository at that tag and mark the row "from docs, not observed".

- [ ] **Step 3: Write the runbook**

`docs/runbooks/ai-gateway-qualification.md`:

```markdown
# AI gateway qualification — Bifrost v2.2.1

Spec: `design/2026-09-22-ai-gateway.md`. Re-run on every Bifrost bump:
`make e2e-aigateway && make e2e-aigateway-content-on`.

- Image: `maximhq/bifrost@sha256:<BIFROST_DIGEST>` (manifest list; see `agent_docs/tech_stack.md`)
- Bifrost version string reported at boot: `<from Task 4 step 6>`
- Qualified on: 2026-09-<dd>, by `<name>`, against `tools/mockllm`

## Capability matrix

| # | Capability | Required by | Result | Evidence |
|---|---|---|---|---|
| 1 | OpenAI chat completions, non-streaming, usage passed through | plan 4 usage | PASS / FAIL | `TestAIGatewayQual_ChatCompletionsWithUsage` |
| 2 | Streaming with usage in the final chunk, exported on the span | plan 4 usage | | `TestAIGatewayQual_StreamingUsage` |
| 3 | Embeddings | plan 4 usage | | `TestAIGatewayQual_Embeddings` |
| 4 | Responses API | plan 4 usage | | `TestAIGatewayQual_ResponsesAPI` |
| 5 | Anthropic Messages (native path: `<recorded>`) | plan 4 usage | | `TestAIGatewayQual_AnthropicMessages` |
| 6 | Identity attributes on exported spans (`virtual_key_id`, `gen_ai.request.model`, `gen_ai.provider.name`) | plan 2 attribution | | span attrs recorded below |
| 7 | Content OFF at the OTel plugin — no prompt/completion in `otel_traces` without our redaction | spec: content off | | `TestAIGatewayQual_ContentSuppressedAtBothControls` |
| 8 | Content OFF at the log store | spec: content off | | `TestAIGatewayQual_NoContentInGatewayLogsSurface` |
| 9 | Content ON is detectable (the OFF assertion can fail) | test validity | | `TestAIGatewayQual_ContentOnIsDetectable` |
| 10 | No provider credential or raw virtual key in telemetry | spec: no credentials | | `TestAIGatewayQual_NoCredentialInTelemetry` |
| 11 | No key → refused before the provider | spec: enforce auth | | `TestAIGatewayQual_NoKeyIsRefusedBeforeProvider` |
| 12 | Revoked / deleted key → refused before the provider | plan 3 revoke | | `TestAIGatewayQual_RevokedKeyFailsBeforeProvider` |
| 13 | Disallowed model / unlisted provider → refused before the provider | plan 3 policy | | `TestAIGatewayQual_DisallowedModelFailsBeforeProvider` |
| 14 | Expired key → refused before the provider | plan 3 expiry | | `TestAIGatewayQual_ExpiredKeyFailsBeforeProvider` |
| 15 | Request rate limit → 429 before the provider | plan 3 policy | | `TestAIGatewayQual_RequestRateLimit` |
| 16 | Monetary budget → 402 after the limit; provider not reached | plan 3 policy | | `TestAIGatewayQual_BudgetBlocksAndPersists` |
| 17 | Budget state and keys persist across a gateway restart | spec: embedded store | | same test, after `restart ai-gateway` |
| 18 | Missing provider usage → span without usage attributes (not zero) | plan 4 classification | | `TestAIGatewayQual_MissingUsageIsAbsentNotZero` |
| 19 | Retry never double-counts usage | plan 4 classification | | `TestAIGatewayQual_RetryDoesNotDoubleCount` |
| 20 | Cancelled stream → exactly one span | plan 4 classification | | `TestAIGatewayQual_CancelledStreamProducesOneSpan` |
| 21 | Inference and enforcement continue with the hub stopped | spec: availability | | `TestAIGatewayQual_InferenceSurvivesHubOutage` |
| 22 | Management API admin authentication (mechanism: `<basic | bearer | session>`) | plan 3 client | | Task 12 step 1 probe |
| 23 | Config file read-only inside the data volume | plan 2 chart (Secret subPath mount) | | Task 4 step 6 fact 1 |
| 24 | Custom `network_config.base_url` on a stock provider | plan 1 only (mock) | | Task 4 step 6 fact 4 |

## Recorded shapes (plans 2–4 build on these)

### Virtual-key create — request and response

```json
<paste the exact POST body used and the exact response from Task 4 step 6>
```

- Budget field on create: `budget` (object) | `budgets` (array) — `<recorded>`
- Reset-duration format accepted: `<recorded>`
- Usage read-back: `GET /api/governance/virtual-keys/{id}` carries `<field path>` for spent amount — `<recorded>`

### Rejection codes

| Case | HTTP | Body `error.type` / message |
|---|---|---|
| No key | 401 | `<recorded>` |
| Revoked (`is_active: false`) | `<recorded>` | |
| Deleted | `<recorded>` | |
| Disallowed model | 403 | `<recorded>` |
| Unlisted provider | `<recorded>` | |
| Expired | `<recorded>` | |
| Request limit | 429 | `<recorded>` |
| Budget exceeded | 402 | `<recorded>` |

### Exported spans (`genai_extension`)

| Surface | Span name | Attribute keys observed |
|---|---|---|
| chat | `<RECORD>` | `<RECORD>` |
| chat, streaming | | |
| embeddings | | |
| responses | | |
| messages | | |
| missing usage | | |
| retry (per attempt) | | |
| cancelled stream | | |

Resource attributes observed: `<RECORD>` (note `service.name` — plan 2 stamps `avuru.tenant` beside it).

### RTK

- Version: `<RTK_TAG>`
- `rtk gain --all --format json` sample:

```json
<paste>
```

## Gaps

| Id | Capability | Blocking? | Consequence |
|---|---|---|---|
| G-pricing | `<only if row 16 failed offline>` | for monetary budgets | chart must allow the catalog fetch, or budgets are token-only |

## Gate decision

- [ ] Every row required by plans 2–4 is PASS, or has a non-blocking gap with a stated consequence.
- [ ] Decision: **proceed to plan 2** / **stop and report** — `<name>, <date>`

A gap that would require changing Bifrost is reported here and to the spec's author. It does not start a fork.
```

Fill every `<…>` from the `RECORD` lines and the probes. Nothing stays as a placeholder in the committed file: a row that could not be observed says "not observed" and why.

- [ ] **Step 4: Commit and report**

```bash
git add docs/runbooks/ai-gateway-qualification.md agent_docs/tech_stack.md
git commit -S -m "docs(ai-gateway): qualification matrix and recorded API/span shapes for Bifrost v2.2.1"
```

Then read the gate decision aloud in the handoff: plan 2 starts only on "proceed".

---

## Self-review

- **Spec coverage.** Pin by digest + RTK (Task 1); native APIs, identity attributes, content suppression at both controls, streaming usage, persisted budgets (Tasks 6, 7, 9); revoked/expired/disallowed fail pre-provider (Task 8); streaming/cancel/retry/missing-usage classification without double counting (Task 10); no credentials or content in telemetry (Task 7); restart preserves state (Task 9); Obs outage preserves inference (Task 11); gaps block rather than fork (Task 12 gate). The admin-auth mechanism, the create-response shape and the budget field name are unknowns the spec could not pin; Tasks 4 and 12 record them for plan 3.
- **Placeholders.** `<BIFROST_DIGEST>`, `<RTK_TAG>` and the runbook's `<recorded>` cells are values the executor MUST fill from commands in the same task; none may survive into a commit.
- **Type consistency.** `createdVK{ID, Value}`, `vkSpec`, `callResult`, `gwSpan`, `chat`, `postJSON`, `createVK`, `updateVK`, `deleteVK`, `mockRequests`, `gatewaySpans`, `waitSpans`, `chCount`, `composeAIGateway`, `waitAIGatewayReady` are defined once (Task 5) and used with those exact names in Tasks 6–11. Mock directives `[[nousage]]`, `[[fail:NNN]]`, `[[failonce]]`, `[[slow]]` are defined in Task 2 and used verbatim in Task 10. Ports and env names match between the overlay (Task 4) and the helpers (Task 5).
