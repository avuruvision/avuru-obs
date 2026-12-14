//go:build e2e

// Policy writes through the hub take effect at the real gateway, in both
// directions (design/2026-09-22-ai-gateway.md; final review C1). Bifrost
// v2.2.1 treats an absent field as "unchanged", so restricting an open key,
// lifting an allowlist and clearing a budget or a rate limit are each a
// separate transition that has to be sent, not implied. Runs with the
// attribution overlay (make e2e-aigateway-attribution / -auth).
package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type hubPolicy struct {
	AllowedModels     []string `json:"allowedModels"`
	MonthlyBudgetUSD  *float64 `json:"monthlyBudgetUsd"`
	RequestsPerMinute *int     `json:"requestsPerMinute"`
	TokensPerMinute   *int     `json:"tokensPerMinute"`
}

func TestAIGatewayGovernance_PolicyWritesTakeEffect(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	admin := mustLogin(t)
	pay := projectAdmin(t, admin, "payments")

	code, raw := hubJSON(t, pay, "POST", "/api/v1/ai/workloads", "payments", map[string]string{"name": "policy-agent", "kind": "agent"})
	if code != 201 {
		t.Fatalf("create workload: %d %s", code, raw)
	}
	var wl struct{ ID string }
	_ = json.Unmarshal(raw, &wl)
	// An UNRESTRICTED key: no allowlist, no budget, no limits.
	code, raw = hubJSON(t, pay, "POST", "/api/v1/ai/workloads/"+wl.ID+"/keys", "payments", map[string]any{"name": "open"})
	if code != 201 {
		t.Fatalf("create key: %d %s", code, raw)
	}
	var key struct{ ID, Key string }
	if err := json.Unmarshal(raw, &key); err != nil || key.Key == "" {
		t.Fatalf("key decode: %v", err)
	}
	policyPath := "/api/v1/ai/workloads/" + wl.ID + "/keys/" + key.ID + "/policy"
	if r := chat(t, key.Key, modelChatMini, "open key", false); r.Status != 200 {
		t.Fatalf("unrestricted key on gpt-4o-mini: %d %s", r.Status, r.Body)
	}

	put := func(body map[string]any) hubPolicy {
		t.Helper()
		var code int
		var raw []byte
		// RECORD (this fix wave): right after a gateway restart (the
		// governance test restarts it) Bifrost's SQLite store can still be
		// busy with its startup writes while its reads already answer, and a
		// write fails 500 "database is locked". The hub reports that as a
		// 502 carrying the message, as designed; this test is about policy
		// semantics, so it waits that window out instead of failing on it.
		poll(t, 30*time.Second, func() error {
			code, raw = hubJSON(t, pay, "PUT", policyPath, "payments", body)
			if code == 502 && strings.Contains(string(raw), "database is locked") {
				t.Logf("RECORD gateway store busy, retrying the policy write: %s", raw)
				return fmt.Errorf("gateway store busy")
			}
			return nil
		})
		var p hubPolicy
		if code != 200 || json.Unmarshal(raw, &p) != nil {
			t.Fatalf("PUT policy %v: %d %s", body, code, raw)
		}
		return p
	}
	get := func() hubPolicy {
		t.Helper()
		code, raw := hubJSON(t, pay, "GET", policyPath, "payments", nil)
		var p hubPolicy
		if code != 200 || json.Unmarshal(raw, &p) != nil {
			t.Fatalf("GET policy: %d %s", code, raw)
		}
		return p
	}

	// 1. Restrict the open key: a disallowed model is refused BEFORE the
	// provider; the allowed one still answers.
	if p := put(map[string]any{"allowedModels": []string{"gpt-4o"}}); len(p.AllowedModels) != 1 || p.AllowedModels[0] != "gpt-4o" {
		t.Fatalf("PUT answered %+v, want the gateway's allowlist [gpt-4o]", p)
	}
	before := mockRequests(t)
	if r := chat(t, key.Key, modelChatMini, "now disallowed", false); r.Status != 403 {
		t.Errorf("disallowed model after restricting: %d, want 403: %s", r.Status, r.Body)
	}
	if got := mockRequests(t) - before; got != 0 {
		t.Errorf("provider reached %d times by a disallowed model", got)
	}
	if r := chat(t, key.Key, modelChat, "still allowed", false); r.Status != 200 {
		t.Errorf("allowed model after restricting: %d %s", r.Status, r.Body)
	}

	// 2. Lift the allowlist and set a budget and a rate limit in one write.
	budget, rpm := 5.0, 1000
	p := put(map[string]any{"allowedModels": []string{}, "monthlyBudgetUsd": budget, "requestsPerMinute": rpm})
	if len(p.AllowedModels) != 0 || p.MonthlyBudgetUSD == nil || *p.MonthlyBudgetUSD != budget || p.RequestsPerMinute == nil || *p.RequestsPerMinute != rpm {
		t.Fatalf("lift + budget + limit answered %+v", p)
	}
	if r := chat(t, key.Key, modelChatMini, "lifted", false); r.Status != 200 {
		t.Errorf("gpt-4o-mini after lifting the allowlist: %d, want 200: %s", r.Status, r.Body)
	}

	// 3. Clear the budget and the limit: the hub's GET (read from the
	// gateway) no longer shows them.
	if p := put(map[string]any{"allowedModels": []string{}}); p.MonthlyBudgetUSD != nil || p.RequestsPerMinute != nil {
		t.Fatalf("clearing answered %+v, want no budget and no limit", p)
	}
	var held hubPolicy
	poll(t, 10*time.Second, func() error {
		held = get()
		if held.MonthlyBudgetUSD != nil || held.RequestsPerMinute != nil || len(held.AllowedModels) != 0 {
			return fmt.Errorf("gateway still holds %+v", held)
		}
		return nil
	})
	t.Logf("RECORD policy after clearing, read from the gateway: %+v", held)
}

// mustLogin waits out a hub another test restarted, then signs in as admin.
func mustLogin(t *testing.T) (c *http.Client) {
	t.Helper()
	poll(t, 60*time.Second, func() (err error) {
		c, err = loginAs("admin", adminPassword)
		return err
	})
	return c
}
