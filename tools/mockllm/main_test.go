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
