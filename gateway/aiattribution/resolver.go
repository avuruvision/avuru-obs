package aiattribution

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// owner is what a gateway key id resolves to. The mapping is immutable on the
// hub side (a key's project and workload are set at creation), which is what
// makes caching it safe.
type owner struct {
	Project  string `json:"project"`
	Workload string `json:"workload"`
	Key      string `json:"key"`
}

type resolveRequest struct {
	IDs []string `json:"ids"`
}

type resolveResponse struct {
	Keys map[string]owner `json:"keys"`
}

// Drop reasons — the `reason` label on avuru_ai_attribution_dropped_total.
const (
	// reasonMissing: the span carried no key attribute at all.
	reasonMissing = "missing"
	// reasonUnknown: the hub does not know this key id.
	reasonUnknown = "unknown"
	// reasonUnavailable: the hub could not be asked and nothing was cached
	// within the stale grace window.
	reasonUnavailable = "unavailable"
)

// verdict is one hub answer plus when it was fetched. known=false is a cached
// NEGATIVE — an unknown id is a normal answer, and caching it keeps a flood of
// bad ids from becoming a hub DDoS.
type verdict struct {
	owner   owner
	known   bool
	fetched time.Time
}

type resolver struct {
	client *http.Client
	url    string
	token  string
	ttl    time.Duration
	grace  time.Duration
	now    func() time.Time

	mu    sync.Mutex
	cache map[string]verdict
}

func newResolver(cfg *Config) *resolver {
	return &resolver{
		client: &http.Client{Timeout: cfg.Timeout},
		url:    cfg.HubResolveURL,
		token:  string(cfg.InternalToken),
		ttl:    cfg.CacheTTL,
		grace:  cfg.StaleGrace,
		now:    time.Now,
		cache:  map[string]verdict{},
	}
}

// resolve answers for every id: owners carries the mapped ones, reasons the
// rest (why each was not mapped). Every id lands in exactly one of the two.
func (r *resolver) resolve(ctx context.Context, ids []string) (owners map[string]owner, reasons map[string]string) {
	owners = map[string]owner{}
	reasons = map[string]string{}
	if len(ids) == 0 {
		return owners, reasons
	}
	now := r.now()

	var fetch []string
	r.mu.Lock()
	for _, id := range ids {
		v, ok := r.cache[id]
		if ok && now.Sub(v.fetched) < r.ttl {
			if v.known {
				owners[id] = v.owner
			} else {
				reasons[id] = reasonUnknown
			}
			continue
		}
		fetch = append(fetch, id)
	}
	r.mu.Unlock()
	if len(fetch) == 0 {
		return owners, reasons
	}

	fresh, err := r.callHub(ctx, fetch)

	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range fetch {
		if err != nil {
			// Stale beats dropping through a hub blip — for both verdicts.
			if v, ok := r.cache[id]; ok && now.Sub(v.fetched) < r.grace {
				if v.known {
					owners[id] = v.owner
				} else {
					reasons[id] = reasonUnknown
				}
				continue
			}
			reasons[id] = reasonUnavailable
			continue
		}
		o, known := fresh[id]
		r.cache[id] = verdict{owner: o, known: known, fetched: now}
		if known {
			owners[id] = o
		} else {
			reasons[id] = reasonUnknown
		}
	}
	return owners, reasons
}

func (r *resolver) callHub(ctx context.Context, ids []string) (map[string]owner, error) {
	body, err := json.Marshal(resolveRequest{IDs: ids})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hub resolve: %s", resp.Status)
	}
	var out resolveResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("hub resolve: decode: %w", err)
	}
	if out.Keys == nil {
		out.Keys = map[string]owner{}
	}
	return out.Keys, nil
}
