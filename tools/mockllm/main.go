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
