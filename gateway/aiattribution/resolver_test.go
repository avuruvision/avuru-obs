package aiattribution

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// fakeHub answers the resolve call for k-pay and k-stg; fail flips it to 500.
func fakeHub(t *testing.T, calls *int32, fail *atomic.Bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		if fail.Load() {
			w.WriteHeader(500)
			return
		}
		var req resolveRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		resp := resolveResponse{Keys: map[string]owner{}}
		for _, id := range req.IDs {
			switch id {
			case "k-pay":
				resp.Keys[id] = owner{Project: "payments", Workload: "wl-a", Key: "key-1"}
			case "k-stg":
				resp.Keys[id] = owner{Project: "staging", Workload: "wl-b", Key: "key-2"}
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func newTestResolver(url string) (*resolver, *time.Time) {
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	r := newResolver(&Config{HubResolveURL: url, InternalToken: "tok", CacheTTL: 30 * time.Second, StaleGrace: 5 * time.Minute, Timeout: time.Second})
	r.now = func() time.Time { return now }
	return r, &now
}

func TestResolveBatchesAndCachesBothVerdicts(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	hub := fakeHub(t, &calls, &fail)
	defer hub.Close()
	r, now := newTestResolver(hub.URL)

	owners, reasons := r.resolve(context.Background(), []string{"k-pay", "k-stg", "k-unknown"})
	if owners["k-pay"].Project != "payments" || owners["k-stg"].Workload != "wl-b" {
		t.Fatalf("owners = %+v", owners)
	}
	if reasons["k-unknown"] != reasonUnknown {
		t.Fatalf("reasons = %+v", reasons)
	}
	if calls != 1 {
		t.Fatalf("hub calls = %d, want 1 batched call", calls)
	}

	// Within TTL: nothing is asked again — the negative verdict is cached too.
	*now = now.Add(10 * time.Second)
	owners, reasons = r.resolve(context.Background(), []string{"k-pay", "k-unknown"})
	if calls != 1 || owners["k-pay"].Key != "key-1" || reasons["k-unknown"] != reasonUnknown {
		t.Fatalf("cached: calls=%d owners=%+v reasons=%+v", calls, owners, reasons)
	}
}

func TestResolveServesStaleThroughHubOutageThenGivesUp(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	hub := fakeHub(t, &calls, &fail)
	defer hub.Close()
	r, now := newTestResolver(hub.URL)
	r.resolve(context.Background(), []string{"k-pay", "k-unknown"})

	fail.Store(true)
	*now = now.Add(60 * time.Second) // past TTL, within grace
	owners, reasons := r.resolve(context.Background(), []string{"k-pay", "k-unknown", "k-new"})
	if owners["k-pay"].Project != "payments" {
		t.Errorf("stale positive verdict must keep serving: %+v", owners)
	}
	if reasons["k-unknown"] != reasonUnknown {
		t.Errorf("stale negative verdict must keep serving: %+v", reasons)
	}
	if reasons["k-new"] != reasonUnavailable {
		t.Errorf("never-seen id during an outage → unavailable, got %+v", reasons)
	}

	*now = now.Add(10 * time.Minute) // past grace
	owners, reasons = r.resolve(context.Background(), []string{"k-pay"})
	if _, ok := owners["k-pay"]; ok || reasons["k-pay"] != reasonUnavailable {
		t.Errorf("past stale grace the verdict must expire: owners=%+v reasons=%+v", owners, reasons)
	}
}

func TestResolveEmptyInputMakesNoCall(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	hub := fakeHub(t, &calls, &fail)
	defer hub.Close()
	r, _ := newTestResolver(hub.URL)
	owners, reasons := r.resolve(context.Background(), nil)
	if calls != 0 || len(owners) != 0 || len(reasons) != 0 {
		t.Fatalf("calls=%d owners=%v reasons=%v", calls, owners, reasons)
	}
}

func TestConfigValidate(t *testing.T) {
	good := createDefaultConfig().(*Config)
	good.HubResolveURL = "http://hub/internal/v1/ai/gateway-keys/resolve"
	if err := good.Validate(); err != nil {
		t.Fatalf("default + url must validate: %v", err)
	}
	bad := *good
	bad.HubResolveURL = ""
	if bad.Validate() == nil {
		t.Error("empty hub_resolve_url must fail")
	}
	bad = *good
	bad.KeyAttribute = ""
	if bad.Validate() == nil {
		t.Error("empty key_attribute must fail")
	}
	bad = *good
	bad.StaleGrace = time.Second
	if bad.Validate() == nil {
		t.Error("stale_grace below cache_ttl must fail")
	}
}
