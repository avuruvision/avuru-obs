package aigateway

import (
	"context"
	"reflect"
	"testing"
)

// The policy write against Bifrost v2.2.1's partial-update semantics (see
// applyV221Update): a policy the hub sends must become the policy the gateway
// holds, whatever the key held before. Each case is a transition the old
// omit-when-empty body could not express.

func TestBifrostSetPolicyRestrictsAnUnrestrictedKey(t *testing.T) {
	srv, _ := bifrostFake(t)
	defer srv.Close()
	b := NewBifrost(srv.URL, "avuru", "pw", []string{"openai", "anthropic"})
	ctx := context.Background()
	c, err := b.CreateKey(ctx, CreateKeyRequest{Name: "open"}) // allow_all_providers: true
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SetPolicy(ctx, c.UpstreamID, Policy{AllowedModels: []string{"gpt-4o-mini"}}); err != nil {
		t.Fatal(err)
	}
	got, err := b.GetPolicy(ctx, c.UpstreamID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.AllowedModels, []string{"gpt-4o-mini"}) {
		t.Fatalf("allowlist after restricting an unrestricted key = %v, want [gpt-4o-mini] (allow_all_providers must be sent false)", got.AllowedModels)
	}
}

// At v2.2.1 provider_configs "remain optional overrides" under
// allow_all_providers: true, so lifting an allowlist must also send [] — and
// the read side must report models a provider config still restricts to.
func TestBifrostSetPolicyLiftsAnAllowlist(t *testing.T) {
	srv, _ := bifrostFake(t)
	defer srv.Close()
	b := NewBifrost(srv.URL, "avuru", "pw", []string{"openai"})
	ctx := context.Background()
	c, _ := b.CreateKey(ctx, CreateKeyRequest{Name: "restricted", Policy: Policy{AllowedModels: []string{"gpt-4o"}}})
	if err := b.SetPolicy(ctx, c.UpstreamID, Policy{}); err != nil {
		t.Fatal(err)
	}
	got, _ := b.GetPolicy(ctx, c.UpstreamID)
	if len(got.AllowedModels) != 0 {
		t.Fatalf("allowlist after lifting = %v, want none", got.AllowedModels)
	}
}

func TestBifrostSetPolicyClearsBudgetAndRateLimits(t *testing.T) {
	srv, _ := bifrostFake(t)
	defer srv.Close()
	b := NewBifrost(srv.URL, "avuru", "pw", []string{"openai"})
	ctx := context.Background()
	budget, rpm, tpm := 10.0, 30, 1000
	c, _ := b.CreateKey(ctx, CreateKeyRequest{Name: "limited"})
	if err := b.SetPolicy(ctx, c.UpstreamID, Policy{MonthlyBudgetUSD: &budget, RequestsPerMinute: &rpm, TokensPerMinute: &tpm}); err != nil {
		t.Fatal(err)
	}
	got, _ := b.GetPolicy(ctx, c.UpstreamID)
	if got.MonthlyBudgetUSD == nil || *got.MonthlyBudgetUSD != 10 || got.RequestsPerMinute == nil || got.TokensPerMinute == nil {
		t.Fatalf("set = %+v", got)
	}
	// Drop only the token limit: the request limit stays, the token one goes.
	if err := b.SetPolicy(ctx, c.UpstreamID, Policy{MonthlyBudgetUSD: &budget, RequestsPerMinute: &rpm}); err != nil {
		t.Fatal(err)
	}
	got, _ = b.GetPolicy(ctx, c.UpstreamID)
	if got.TokensPerMinute != nil || got.RequestsPerMinute == nil || *got.RequestsPerMinute != 30 {
		t.Fatalf("after dropping the token limit = rpm %v tpm %v", got.RequestsPerMinute, got.TokensPerMinute)
	}
	// Clear everything.
	if err := b.SetPolicy(ctx, c.UpstreamID, Policy{}); err != nil {
		t.Fatal(err)
	}
	got, _ = b.GetPolicy(ctx, c.UpstreamID)
	if got.MonthlyBudgetUSD != nil || got.RequestsPerMinute != nil || got.TokensPerMinute != nil {
		t.Fatalf("after clearing = budget %v rpm %v tpm %v, want all nil", got.MonthlyBudgetUSD, got.RequestsPerMinute, got.TokensPerMinute)
	}
}

// The request bodies themselves: every governance field is present on every
// PUT, with the empty value that clears it rather than an omission.
func TestBifrostSetPolicyBodiesAreExplicit(t *testing.T) {
	srv, _, puts := bifrostFakeWithPuts(t)
	defer srv.Close()
	b := NewBifrost(srv.URL, "avuru", "pw", []string{"openai", "anthropic"})
	ctx := context.Background()
	c, _ := b.CreateKey(ctx, CreateKeyRequest{Name: "k"})
	budget, rpm := 2.5, 60
	_ = b.SetPolicy(ctx, c.UpstreamID, Policy{AllowedModels: []string{"gpt-4o"}, MonthlyBudgetUSD: &budget, RequestsPerMinute: &rpm})
	_ = b.SetPolicy(ctx, c.UpstreamID, Policy{})
	if len(*puts) != 2 {
		t.Fatalf("puts = %d", len(*puts))
	}
	set, clear := (*puts)[0], (*puts)[1]
	for _, f := range []string{"allow_all_providers", "provider_configs", "budgets", "rate_limit"} {
		if _, ok := set[f]; !ok {
			t.Errorf("restricting PUT omits %q: %v", f, set)
		}
		if v, ok := clear[f]; !ok || v == nil {
			t.Errorf("clearing PUT omits %q (absent or null means unchanged at v2.2.1): %v", f, clear)
		}
	}
	setCfgs, _ := set["provider_configs"].([]any)
	if set["allow_all_providers"] != false || len(setCfgs) != 2 {
		t.Fatalf("restricting PUT = %v", set)
	}
	pc := setCfgs[0].(map[string]any)
	if pc["key_ids"].([]any)[0] != "*" || pc["allowed_models"].([]any)[0] != "gpt-4o" {
		t.Errorf("provider config = %v", pc)
	}
	bg := set["budgets"].([]any)[0].(map[string]any)
	rl := set["rate_limit"].(map[string]any)
	if bg["max_limit"] != 2.5 || bg["reset_duration"] != "1M" || rl["request_max_limit"] != 60.0 || rl["request_reset_duration"] != "1m" {
		t.Errorf("budget %v rate limit %v", bg, rl)
	}
	if _, ok := rl["token_max_limit"]; ok {
		t.Errorf("an unset token limit must be absent from a rate_limit that sets one field: %v", rl)
	}
	cfgs, _ := clear["provider_configs"].([]any)
	bgs, _ := clear["budgets"].([]any)
	rls, isMap := clear["rate_limit"].(map[string]any)
	if clear["allow_all_providers"] != true || cfgs == nil || len(cfgs) != 0 || bgs == nil || len(bgs) != 0 || !isMap || len(rls) != 0 {
		t.Errorf("clearing PUT = %v, want allow_all true, [] configs, [] budgets, {} rate_limit", clear)
	}
}
