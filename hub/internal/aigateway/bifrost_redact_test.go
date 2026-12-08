package aigateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A raw virtual key must never reach an error (handle() logs unmapped errors
// at Error level), and the hub must not pull every key's value just to look
// for one: at v2.2.1 Bifrost's list and get return `value` unmasked
// (redact_values only arrived in v2.8.0).

const leaked = "sk-bf-LEAKED-0123456789"

func rawServer(t *testing.T, h http.HandlerFunc) (*Bifrost, func()) {
	t.Helper()
	srv := httptest.NewServer(h)
	return NewBifrost(srv.URL, "avuru", "pw", []string{"openai"}), srv.Close
}

func TestBifrostMalformedSuccessBodyNeverReachesTheError(t *testing.T) {
	b, done := rawServer(t, func(w http.ResponseWriter, _ *http.Request) {
		// 2xx, but not a shape the client knows: no id, a live key value.
		_, _ = w.Write([]byte(`{"virtual_key":{"value":"` + leaked + `"},"virtual_keys":"nope"}`))
	})
	defer done()
	ctx := context.Background()
	_, errCreate := b.CreateKey(ctx, CreateKeyRequest{Name: "k"})
	_, errFind := b.FindKeyByName(ctx, "k")
	_, errGet := b.GetPolicy(ctx, "vk-1")
	for name, err := range map[string]error{"create": errCreate, "find": errFind, "get": errGet} {
		if err == nil {
			t.Errorf("%s: a malformed success body must fail", name)
			continue
		}
		if strings.Contains(err.Error(), leaked) {
			t.Errorf("%s: error carries the raw key: %v", name, err)
		}
	}
}

func TestBifrostUpstreamErrorBodyIsCapped(t *testing.T) {
	b, done := rawServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(strings.Repeat("x", 10<<10)))
	})
	defer done()
	_, err := b.GetPolicy(context.Background(), "vk-1")
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Status != 500 {
		t.Fatalf("err = %v", err)
	}
	if len(ue.Body) > maxUpstreamErrorBody+len("…") {
		t.Errorf("upstream error body = %d bytes, want at most %d", len(ue.Body), maxUpstreamErrorBody)
	}
}

func TestBifrostReadsAskForRedactedValuesAndNeverListEverything(t *testing.T) {
	var queries []string
	b, done := rawServer(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/api/governance/virtual-keys":
			// LIKE-style search: a longer name matches too; only the exact one counts.
			_, _ = w.Write([]byte(`{"virtual_keys":[{"id":"vk-long","name":"avuru:p:w:k1x","is_active":true,"value":"` + leaked + `"},{"id":"vk-1","name":"avuru:p:w:k1","is_active":true,"value":"` + leaked + `"}]}`))
		default:
			_, _ = w.Write([]byte(`{"virtual_key":{"id":"vk-1","name":"avuru:p:w:k1","is_active":true,"value":"` + leaked + `"}}`))
		}
	})
	defer done()
	ctx := context.Background()
	got, err := b.FindKeyByName(ctx, "avuru:p:w:k1")
	if err != nil || got.UpstreamID != "vk-1" || !got.Active {
		t.Fatalf("find = %+v, %v", got, err)
	}
	if _, err := b.FindKeyByName(ctx, "avuru:p:w:other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("find with no exact match = %v, want ErrNotFound", err)
	}
	if _, err := b.GetPolicy(ctx, "vk-1"); err != nil {
		t.Fatal(err)
	}
	if st, err := b.Status(ctx); err != nil || !st.Reachable {
		t.Fatalf("status = %+v, %v", st, err)
	}
	for _, q := range queries {
		if !strings.Contains(q, "redact_values=true") {
			t.Errorf("%s: every key read asks for redacted values", q)
		}
		if strings.HasPrefix(q, "GET /api/governance/virtual-keys?") && (!strings.Contains(q, "search=") || !strings.Contains(q, "limit=")) {
			t.Errorf("%s: a list read must be a bounded name search, never every key", q)
		}
	}
	if !strings.Contains(queries[0], "search=avuru%3Ap%3Aw%3Ak1") {
		t.Errorf("find searched %q, want the exact name", queries[0])
	}
}
