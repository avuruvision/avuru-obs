package aigateway

import (
	"context"
	"fmt"
	"sync"
)

// FakeKey is one key the Fake holds.
type FakeKey struct {
	ID     string
	Name   string
	Secret string
	Active bool
	Policy Policy
	Usage  Usage
}

// Fake is an in-memory Adapter for handler tests. Err, when set, is returned
// by every call — the "gateway down" case. Calls records method names.
type Fake struct {
	mu   sync.Mutex
	Keys map[string]*FakeKey
	Err  error
	// RevokeErr, when it has an entry for an upstream id, fails RevokeKey for that id only.
	RevokeErr map[string]error
	Calls     []string
	next      int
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
	f.next++
	id := fmt.Sprintf("vk-%d", f.next)
	secret := fmt.Sprintf("sk-bf-fake-%d-%s", f.next, req.Name)
	f.Keys[id] = &FakeKey{ID: id, Name: req.Name, Secret: secret, Active: true, Policy: req.Policy}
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

func (f *Fake) ListKeys(context.Context) ([]UpstreamKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("ListKeys"); err != nil {
		return nil, err
	}
	out := make([]UpstreamKey, 0, len(f.Keys))
	for _, k := range f.Keys {
		out = append(out, UpstreamKey{UpstreamID: k.ID, Name: k.Name, Active: k.Active})
	}
	return out, nil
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
