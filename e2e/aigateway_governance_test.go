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
	// The hub-outage test restarts the hub in a cleanup; wait for it.
	var admin *http.Client
	poll(t, 60*time.Second, func() (err error) {
		admin, err = loginAs("admin", adminPassword)
		return err
	})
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
	if err := json.Unmarshal(raw, &wl); err != nil || wl.ID == "" {
		t.Fatalf("workload decode: id=%q err=%v body=%s", wl.ID, err, raw)
	}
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
	if err := json.Unmarshal(raw, &key); err != nil || key.ID == "" || key.Key == "" {
		t.Fatalf("key decode: id=%q key-empty=%v err=%v", key.ID, key.Key == "", err)
	}
	if r := chat(t, key.Key, modelChat, "hub-issued key one two three four five six", false); r.Status != 200 {
		t.Fatalf("inference with a hub-issued key: %d %s", r.Status, r.Body)
	}
	if r := chat(t, key.Key, modelChatMini, "disallowed", false); r.Status != 403 {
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
		if r := chat(t, key.Key, modelChat, "over budget", false); r.Status != 402 {
			return fmt.Errorf("got %d, want 402", r.Status)
		}
		return nil
	})
	// The read-back (GET /api/governance/virtual-keys/{id} ->
	// virtual_key.budgets[].current_usage) is confirmed here. Bifrost enforces
	// from memory but the read model lags the 402 by a few seconds, so poll.
	poll(t, 45*time.Second, func() error {
		code, raw := hubJSON(t, pay, "GET", "/api/v1/ai/workloads/"+wl.ID+"/usage", "payments", nil)
		var u struct {
			Source string
			Keys   []struct {
				KeyID    string
				SpentUsd float64
			}
		}
		if code != 200 || json.Unmarshal(raw, &u) != nil || u.Source != "gateway" || len(u.Keys) != 1 {
			return fmt.Errorf("usage: %d %s", code, raw)
		}
		if u.Keys[0].KeyID != key.ID || u.Keys[0].SpentUsd <= 0 {
			return fmt.Errorf("no spend yet: %s", raw)
		}
		return nil
	})

	// Revocation, proven on a second key that has no budget: it infers first,
	// then the hub revokes it, then the same call is refused before the
	// provider (the budget-exhausted key above cannot show this).
	code, raw = hubJSON(t, pay, "POST", "/api/v1/ai/workloads/"+wl.ID+"/keys", "payments", map[string]any{
		"name": "revoke-me", "policy": map[string]any{"allowedModels": []string{"gpt-4o"}},
	})
	if code != 201 {
		t.Fatalf("create second key: %d %s", code, raw)
	}
	var key2 struct{ ID, Key string }
	if err := json.Unmarshal(raw, &key2); err != nil || key2.ID == "" || key2.Key == "" {
		t.Fatalf("second key decode: id=%q key-empty=%v err=%v", key2.ID, key2.Key == "", err)
	}
	if r := chat(t, key2.Key, modelChat, "before revoke", false); r.Status/100 != 2 {
		t.Fatalf("second key before revoke: %d %s", r.Status, r.Body)
	}
	if code, raw := hubJSON(t, pay, "DELETE", "/api/v1/ai/workloads/"+wl.ID+"/keys/"+key2.ID, "payments", nil); code != 204 {
		t.Fatalf("revoke: %d %s", code, raw)
	}
	before := mockRequests(t)
	if r := chat(t, key2.Key, modelChat, "after revoke", false); r.Status != 403 {
		t.Errorf("revoked key: %d, want 403: %s", r.Status, r.Body)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times with a revoked key", got)
	}

	// Gateway restart: persistence is proven by the GATEWAY still refusing the
	// exhausted key with 402 (budget survived) and the revoked key with 403,
	// never reaching the provider; the hub's rows are intact too.
	composeAIGateway(t, "restart", "ai-gateway")
	waitAIGatewayReady(t)
	before = mockRequests(t)
	if r := chat(t, key.Key, modelChat, "after restart", false); r.Status != 402 {
		t.Errorf("exhausted key after restart: %d, want 402: %s", r.Status, r.Body)
	}
	if r := chat(t, key2.Key, modelChat, "revoked after restart", false); r.Status != 403 {
		t.Errorf("revoked key after restart: %d, want 403: %s", r.Status, r.Body)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times after restart", got)
	}
	code, raw = hubJSON(t, pay, "GET", "/api/v1/ai/workloads/"+wl.ID+"/keys", "payments", nil)
	if code != 200 || !bytes.Contains(raw, []byte(`"state":"revoked"`)) {
		t.Fatalf("keys after restart: %d %s", code, raw)
	}
}

func attributedCountByWorkload(t *testing.T, tenant, workload string) int {
	t.Helper()
	return chCount(t, fmt.Sprintf(`ResourceAttributes['avuru.tenant'] = '%s' AND SpanAttributes['avuru.ai.workload'] = '%s'`, tenant, workload))
}
