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
			"budgets": []any{map[string]any{"max_limit": 5.0, "current_usage": 1.25, "reset_duration": "1M"}}}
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
	if pcs[0].(map[string]any)["key_ids"].([]any)[0] != "*" {
		t.Errorf("provider_configs[0].key_ids = %v, want [\"*\"]", pcs[0].(map[string]any)["key_ids"])
	}
	budgets := body["budgets"].([]any)
	if len(budgets) != 1 {
		t.Fatalf("budgets = %v, want 1 entry", budgets)
	}
	bgt := budgets[0].(map[string]any)
	if bgt["max_limit"] != 5.0 || bgt["reset_duration"] != "1M" {
		t.Errorf("budgets[0] = %v", bgt)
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
