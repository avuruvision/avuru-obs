package aigateway

// Bifrost's governance-API wire shapes and the mapping between them and a
// Policy. Field names are the ones plan 1's qualification recorded and that
// Bifrost v2.2.1's handlers declare; a rename upstream is a qualification
// change (docs/runbooks/ai-gateway-qualification.md).

// --- wire shapes ------------------------------------------------------------

type vkProviderConfig struct {
	Provider      string   `json:"provider"`
	AllowedModels []string `json:"allowed_models,omitempty"`
	Weight        float64  `json:"weight,omitempty"`
	KeyIDs        []string `json:"key_ids,omitempty"`
}

type vkBudget struct {
	MaxLimit      float64 `json:"max_limit"`
	ResetDuration string  `json:"reset_duration"`
	CurrentUsage  float64 `json:"current_usage,omitempty"`
}

type vkRateLimit struct {
	RequestMaxLimit      *int   `json:"request_max_limit,omitempty"`
	RequestResetDuration string `json:"request_reset_duration,omitempty"`
	TokenMaxLimit        *int   `json:"token_max_limit,omitempty"`
	TokenResetDuration   string `json:"token_reset_duration,omitempty"`
}

// vkBody is the CREATE body: a new key starts from nothing, so an omitted
// field is simply "none".
type vkBody struct {
	Name              string             `json:"name,omitempty"`
	AllowAllProviders *bool              `json:"allow_all_providers,omitempty"`
	ProviderConfigs   []vkProviderConfig `json:"provider_configs,omitempty"`
	Budgets           []vkBudget         `json:"budgets,omitempty"`
	RateLimit         *vkRateLimit       `json:"rate_limit,omitempty"`
	IsActive          *bool              `json:"is_active,omitempty"`
	ExpiresAt         string             `json:"expires_at,omitempty"`
}

// vkPolicyUpdate is the PUT body for a policy. At v2.2.1 an ABSENT (or null)
// field means "leave unchanged" (UpdateVirtualKeyRequest in
// transports/bifrost-http/handlers/governance.go), so every governance field
// is always sent, with the empty value that clears it: provider_configs and
// budgets replace the stored sets ([] removes them), and a rate_limit with no
// field set removes the limit while one with any field set replaces all four.
type vkPolicyUpdate struct {
	AllowAllProviders bool               `json:"allow_all_providers"`
	ProviderConfigs   []vkProviderConfig `json:"provider_configs"`
	Budgets           []vkBudget         `json:"budgets"`
	RateLimit         vkRateLimit        `json:"rate_limit"`
}

// vkObject is a key as read back. It deliberately has no `value` field: at
// v2.2.1 list and get return every key's secret unmasked, and what is never
// decoded cannot be kept, logged or echoed. Only a create response's value
// is read (vkCreated).
type vkObject struct {
	ID              string             `json:"id"`
	Name            string             `json:"name"`
	IsActive        bool               `json:"is_active"`
	AllowAll        bool               `json:"allow_all_providers"`
	ProviderConfigs []vkProviderConfig `json:"provider_configs"`
	Budgets         []vkBudget         `json:"budgets"`
	RateLimit       *vkRateLimit       `json:"rate_limit"`
}

// providerConfigs fans an allowlist out over every provider the chart
// configured; key_ids ["*"] lets each config use all of its provider's keys
// (without it the config has no usable key at all — runbook, key_ids).
func (b *Bifrost) providerConfigs(models []string) []vkProviderConfig {
	out := make([]vkProviderConfig, 0, len(b.providers))
	for _, prov := range b.providers {
		out = append(out, vkProviderConfig{Provider: prov, AllowedModels: models, Weight: 1, KeyIDs: []string{"*"}})
	}
	return out
}

func budgetsOf(p Policy) []vkBudget {
	if p.MonthlyBudgetUSD == nil {
		return []vkBudget{}
	}
	return []vkBudget{{MaxLimit: *p.MonthlyBudgetUSD, ResetDuration: "1M"}}
}

func rateLimitOf(p Policy) vkRateLimit {
	rl := vkRateLimit{}
	if p.RequestsPerMinute != nil {
		rl.RequestMaxLimit, rl.RequestResetDuration = p.RequestsPerMinute, "1m"
	}
	if p.TokensPerMinute != nil {
		rl.TokenMaxLimit, rl.TokenResetDuration = p.TokensPerMinute, "1m"
	}
	return rl
}

func (b *Bifrost) createBody(p Policy) vkBody {
	body := vkBody{}
	if len(p.AllowedModels) == 0 {
		t := true
		body.AllowAllProviders = &t
	} else {
		body.ProviderConfigs = b.providerConfigs(p.AllowedModels)
	}
	if p.MonthlyBudgetUSD != nil {
		body.Budgets = budgetsOf(p)
	}
	if rl := rateLimitOf(p); rl != (vkRateLimit{}) {
		body.RateLimit = &rl
	}
	return body
}

// updateBody states the WHOLE policy: no allowlist is allow_all_providers true
// AND no provider configs (under allow_all a provider config still restricts
// its provider); an allowlist is allow_all_providers false and one config per
// provider.
func (b *Bifrost) updateBody(p Policy) vkPolicyUpdate {
	u := vkPolicyUpdate{AllowAllProviders: len(p.AllowedModels) == 0, ProviderConfigs: []vkProviderConfig{},
		Budgets: budgetsOf(p), RateLimit: rateLimitOf(p)}
	if !u.AllowAllProviders {
		u.ProviderConfigs = b.providerConfigs(p.AllowedModels)
	}
	return u
}

// policyFromObject reads what the gateway enforces. Models come from the
// provider configs even under allow_all_providers: true — at v2.2.1 those
// configs "remain optional overrides" and still restrict their provider, so
// ignoring them would show a restricted key as open. "*" is "any model".
func policyFromObject(o vkObject) Policy {
	p := Policy{}
	seen := map[string]bool{}
	for _, pc := range o.ProviderConfigs {
		for _, m := range pc.AllowedModels {
			if m != "*" && !seen[m] {
				seen[m] = true
				p.AllowedModels = append(p.AllowedModels, m)
			}
		}
	}
	if len(o.Budgets) > 0 {
		v := o.Budgets[0].MaxLimit
		p.MonthlyBudgetUSD = &v
	}
	if o.RateLimit != nil {
		p.RequestsPerMinute = o.RateLimit.RequestMaxLimit
		p.TokensPerMinute = o.RateLimit.TokenMaxLimit
	}
	return p
}
