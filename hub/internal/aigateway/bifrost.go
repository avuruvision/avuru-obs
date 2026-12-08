package aigateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Bifrost manages keys through Bifrost's governance API
// (/api/governance/virtual-keys). Field names below are the ones plan 1's
// qualification recorded; a rename upstream is a qualification change.
type Bifrost struct {
	base      string
	username  string
	password  string
	providers []string
	client    *http.Client
}

// NewBifrost points at the in-cluster Service. providers is the list the chart
// configured (aiGateway.providers keys); a model allowlist is expressed per
// provider, so this is what an allowlist fans out over.
func NewBifrost(baseURL, username, password string, providers []string) *Bifrost {
	return &Bifrost{
		base: strings.TrimSuffix(baseURL, "/"), username: username, password: password,
		providers: providers, client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (b *Bifrost) Kind() string { return "bifrost" }

// Providers configured on the gateway (for the handler's allowlist validation).
func (b *Bifrost) Providers() []string { return b.providers }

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

// --- HTTP ---------------------------------------------------------------------

// maxUpstreamErrorBody bounds what an error carries of a refusal's body: the
// screen shows it and handle() may log it.
const maxUpstreamErrorBody = 2048

// statusProbe is a name search that matches no key: proof the gateway answers
// and accepts the hub's credentials, without pulling any key (or its value).
const statusProbe = "avuru-hub-status-probe"

// keyReadQuery asks for masked values. redact_values arrived in Bifrost v2.8.0;
// v2.2.1 ignores it and returns values unmasked, which is why nothing here
// decodes a value outside a create. Sent now so a bump needs no change.
const keyReadQuery = "redact_values=true"

func (b *Bifrost) do(ctx context.Context, method, path string, in any) ([]byte, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// Admin authentication: the mechanism plan 1 recorded (row 22) is HTTP
	// Basic against governance.auth_config.admin_username/admin_password.
	if b.username != "" {
		req.SetBasicAuth(b.username, b.password)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode/100 != 2:
		msg := strings.TrimSpace(string(raw))
		if len(msg) > maxUpstreamErrorBody {
			msg = msg[:maxUpstreamErrorBody] + "…"
		}
		return nil, &UpstreamError{Status: resp.StatusCode, Body: msg}
	}
	return raw, nil
}

// errShape reports a 2xx body the client cannot read. It names the size,
// NEVER the body: a successful key response carries a live secret.
func errShape(what string, raw []byte) error {
	return fmt.Errorf("ai gateway: unrecognised %s response (%d bytes)", what, len(raw))
}

// decodeVK accepts the object at the top level or under "virtual_key".
func decodeVK(raw []byte) (vkObject, error) {
	var wrapped struct {
		VK *vkObject `json:"virtual_key"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.VK != nil && wrapped.VK.ID != "" {
		return *wrapped.VK, nil
	}
	var o vkObject
	if err := json.Unmarshal(raw, &o); err != nil || o.ID == "" {
		return vkObject{}, errShape("virtual key", raw)
	}
	return o, nil
}

// vkCreated is the one response whose value the hub reads: the create, where
// the secret is shown to the caller once.
type vkCreated struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

func decodeCreated(raw []byte) (vkCreated, error) {
	var wrapped struct {
		VK *vkCreated `json:"virtual_key"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.VK != nil && wrapped.VK.ID != "" {
		return *wrapped.VK, nil
	}
	var o vkCreated
	if err := json.Unmarshal(raw, &o); err != nil || o.ID == "" {
		return vkCreated{}, errShape("virtual key", raw)
	}
	return o, nil
}

// search is a bounded name search (the paginated list: LIKE on the name).
func (b *Bifrost) search(ctx context.Context, term string, limit int) ([]vkObject, error) {
	q := url.Values{"search": {term}, "limit": {fmt.Sprint(limit)}, "redact_values": {"true"}}
	raw, err := b.do(ctx, http.MethodGet, "/api/governance/virtual-keys?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Keys []vkObject `json:"virtual_keys"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, errShape("virtual key list", raw)
	}
	return wrapped.Keys, nil
}

func (b *Bifrost) Status(ctx context.Context) (Status, error) {
	if _, err := b.search(ctx, statusProbe, 1); err != nil {
		return Status{Kind: "bifrost", Reachable: false, Message: err.Error()}, err
	}
	return Status{Kind: "bifrost", Reachable: true}, nil
}

func (b *Bifrost) CreateKey(ctx context.Context, req CreateKeyRequest) (CreatedKey, error) {
	body := b.createBody(req.Policy)
	body.Name = req.Name
	if req.ExpiresAt != nil {
		body.ExpiresAt = req.ExpiresAt.UTC().Format(time.RFC3339)
	}
	raw, err := b.do(ctx, http.MethodPost, "/api/governance/virtual-keys", body)
	if err != nil {
		return CreatedKey{}, err
	}
	o, err := decodeCreated(raw)
	if err != nil {
		return CreatedKey{}, err
	}
	if o.Value == "" {
		return CreatedKey{}, errors.New("ai gateway: create response carried no key value")
	}
	return CreatedKey{UpstreamID: o.ID, Secret: o.Value}, nil
}

func (b *Bifrost) RevokeKey(ctx context.Context, id string) error {
	f := false
	_, err := b.do(ctx, http.MethodPut, "/api/governance/virtual-keys/"+url.PathEscape(id), vkBody{IsActive: &f})
	return err
}

// FindKeyByName looks one key up by its exact upstream name. The search is a
// LIKE, so a longer name can match too; only the exact one counts. Our names
// are unique (they end in the hub's random key id), so a handful is plenty.
func (b *Bifrost) FindKeyByName(ctx context.Context, name string) (UpstreamKey, error) {
	list, err := b.search(ctx, name, 10)
	if err != nil {
		return UpstreamKey{}, err
	}
	for _, o := range list {
		if o.Name == name {
			return UpstreamKey{UpstreamID: o.ID, Name: o.Name, Active: o.IsActive}, nil
		}
	}
	return UpstreamKey{}, ErrNotFound
}

func (b *Bifrost) get(ctx context.Context, id string) (vkObject, error) {
	raw, err := b.do(ctx, http.MethodGet, "/api/governance/virtual-keys/"+url.PathEscape(id)+"?"+keyReadQuery, nil)
	if err != nil {
		return vkObject{}, err
	}
	return decodeVK(raw)
}

func (b *Bifrost) GetPolicy(ctx context.Context, id string) (Policy, error) {
	o, err := b.get(ctx, id)
	if err != nil {
		return Policy{}, err
	}
	return policyFromObject(o), nil
}

func (b *Bifrost) SetPolicy(ctx context.Context, id string, p Policy) error {
	_, err := b.do(ctx, http.MethodPut, "/api/governance/virtual-keys/"+url.PathEscape(id), b.updateBody(p))
	return err
}

func (b *Bifrost) Usage(ctx context.Context, id string) (Usage, error) {
	o, err := b.get(ctx, id)
	if err != nil {
		return Usage{}, err
	}
	u := Usage{}
	if len(o.Budgets) > 0 {
		u.SpentUSD = o.Budgets[0].CurrentUsage
		max := o.Budgets[0].MaxLimit
		u.BudgetUSD = &max
	}
	return u, nil
}
