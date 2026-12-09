package aigateway

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// FakeKey is one key the Fake holds.
type FakeKey struct {
	ID        string
	Name      string
	Secret    string
	Active    bool
	Policy    Policy
	Usage     Usage
	ExpiresAt *time.Time
}

// Fake is an in-memory Adapter for handler tests. Err, when set, is returned
// by every call — the "gateway down" case. Calls records method names.
type Fake struct {
	mu   sync.Mutex
	Keys map[string]*FakeKey
	Err  error
	// RevokeErr, when it has an entry for an upstream id, fails RevokeKey for that id only.
	RevokeErr map[string]error
	// ApplyPolicy is how this gateway turns a policy write into the policy it
	// holds; nil replaces it outright. A test sets it to model a gateway that
	// normalises a write, or applies only part of it (Bifrost v2.2.1 treats an
	// absent field as "unchanged") — the handler must report what the gateway
	// HOLDS, never echo what it sent.
	ApplyPolicy func(held, sent Policy) Policy
	// Clock, when set, makes CreateKey refuse an expiry that is not in the
	// future, as Bifrost does (400 "expires_at must be a future timestamp").
	Clock func() time.Time
	Calls []string
	next  int
}

// PartialUpdate models a gateway that keeps any field the write left empty:
// what Bifrost v2.2.1 did with the hub's first policy body, which omitted
// cleared fields. For ApplyPolicy.
func PartialUpdate(held, sent Policy) Policy {
	out := held
	if len(sent.AllowedModels) > 0 {
		out.AllowedModels = sent.AllowedModels
	}
	if sent.MonthlyBudgetUSD != nil {
		out.MonthlyBudgetUSD = sent.MonthlyBudgetUSD
	}
	if sent.RequestsPerMinute != nil {
		out.RequestsPerMinute = sent.RequestsPerMinute
	}
	if sent.TokensPerMinute != nil {
		out.TokensPerMinute = sent.TokensPerMinute
	}
	return out
}

func NewFake() *Fake { return &Fake{Keys: map[string]*FakeKey{}} }

func (f *Fake) record(name string) error {
	f.Calls = append(f.Calls, name)
	return f.Err
}

func (f *Fake) Kind() string { return "fake" }

func (f *Fake) Status(context.Context) (Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Status"); err != nil {
		return Status{Kind: "fake", Reachable: false, Message: err.Error()}, err
	}
	return Status{Kind: "fake", Reachable: true, Version: "test"}, nil
}

func (f *Fake) CreateKey(_ context.Context, req CreateKeyRequest) (CreatedKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("CreateKey"); err != nil {
		return CreatedKey{}, err
	}
	if f.Clock != nil && req.ExpiresAt != nil && !req.ExpiresAt.After(f.Clock()) {
		return CreatedKey{}, &UpstreamError{Status: 400, Body: "expires_at must be a future timestamp"}
	}
	f.next++
	id := fmt.Sprintf("vk-%d", f.next)
	secret := fmt.Sprintf("sk-bf-fake-%d-%s", f.next, req.Name)
	f.Keys[id] = &FakeKey{ID: id, Name: req.Name, Secret: secret, Active: true, Policy: req.Policy, ExpiresAt: req.ExpiresAt}
	return CreatedKey{UpstreamID: id, Secret: secret}, nil
}

func (f *Fake) RevokeKey(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("RevokeKey"); err != nil {
		return err
	}
	if err := f.RevokeErr[id]; err != nil {
		return err
	}
	k, ok := f.Keys[id]
	if !ok {
		return ErrNotFound
	}
	k.Active = false
	return nil
}

func (f *Fake) FindKeyByName(_ context.Context, name string) (UpstreamKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("FindKeyByName"); err != nil {
		return UpstreamKey{}, err
	}
	for _, k := range f.Keys {
		if k.Name == name {
			return UpstreamKey{UpstreamID: k.ID, Name: k.Name, Active: k.Active}, nil
		}
	}
	return UpstreamKey{}, ErrNotFound
}

func (f *Fake) GetPolicy(_ context.Context, id string) (Policy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("GetPolicy"); err != nil {
		return Policy{}, err
	}
	k, ok := f.Keys[id]
	if !ok {
		return Policy{}, ErrNotFound
	}
	return k.Policy, nil
}

func (f *Fake) SetPolicy(_ context.Context, id string, p Policy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("SetPolicy"); err != nil {
		return err
	}
	k, ok := f.Keys[id]
	if !ok {
		return ErrNotFound
	}
	if f.ApplyPolicy != nil {
		p = f.ApplyPolicy(k.Policy, p)
	}
	k.Policy = p
	return nil
}

func (f *Fake) Usage(_ context.Context, id string) (Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Usage"); err != nil {
		return Usage{}, err
	}
	k, ok := f.Keys[id]
	if !ok {
		return Usage{}, ErrNotFound
	}
	return k.Usage, nil
}

// Seed adds a key that exists upstream (for reconcile tests).
func (f *Fake) Seed(id, name string, active bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Keys[id] = &FakeKey{ID: id, Name: name, Secret: "sk-bf-seeded-" + id, Active: active}
}
