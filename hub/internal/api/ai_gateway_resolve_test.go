package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/avuru/avuru-obs/hub/internal/modules"
	"github.com/avuru/avuru-obs/hub/internal/storage"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

func resolveMux(t *testing.T, fake *storagetest.Fake, token string, mods modules.Set) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	Register(mux, func() storage.Store { return fake }, Config{IngestInternalToken: token, Modules: mods})
	return mux
}

func postResolve(mux *http.ServeMux, bearer, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/ai/gateway-keys/resolve", strings.NewReader(body))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestResolveAIGatewayKeys(t *testing.T) {
	fake := &storagetest.Fake{AIGatewayKeys: map[string]storage.AIGatewayKey{
		"k1": {ID: "k1", Project: "payments", WorkloadID: "wl-a", UpstreamID: "vk-1", State: storage.AIGatewayKeyActive},
		"k2": {ID: "k2", Project: "staging", WorkloadID: "wl-b", UpstreamID: "vk-2", State: storage.AIGatewayKeyRevoked},
		"k3": {ID: "k3", Project: "payments", WorkloadID: "wl-a", UpstreamID: "", State: storage.AIGatewayKeyPending},
	}}
	mux := resolveMux(t, fake, "tok", nil)

	if w := postResolve(mux, "", `{"ids":["vk-1"]}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := postResolve(mux, "wrong", `{"ids":["vk-1"]}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", w.Code)
	}

	w := postResolve(mux, "tok", `{"ids":["vk-1","vk-2","vk-3"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("resolve: %d %s", w.Code, w.Body)
	}
	var resp struct {
		Keys map[string]struct{ Project, Workload, Key string } `json:"keys"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Keys["vk-1"].Project != "payments" || resp.Keys["vk-1"].Workload != "wl-a" || resp.Keys["vk-1"].Key != "k1" {
		t.Errorf("vk-1 = %+v", resp.Keys["vk-1"])
	}
	if resp.Keys["vk-2"].Project != "staging" {
		t.Errorf("revoked key must still resolve: %+v", resp.Keys)
	}
	if _, ok := resp.Keys["vk-3"]; ok {
		t.Errorf("unknown id must be absent: %+v", resp.Keys)
	}

	if w := postResolve(mux, "tok", `{"ids":[]}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"keys":{}`) {
		t.Errorf("empty ids: %d %s", w.Code, w.Body)
	}
	ids := make([]string, 501)
	for i := range ids {
		ids[i] = `"x"`
	}
	if w := postResolve(mux, "tok", `{"ids":[`+strings.Join(ids, ",")+`]}`); w.Code != http.StatusBadRequest {
		t.Errorf("501 ids: %d", w.Code)
	}
}

func TestResolveAIGatewayKeysRouteGates(t *testing.T) {
	fake := &storagetest.Fake{}
	// No token → route absent (404), like the ingest-key validate route.
	if w := postResolve(resolveMux(t, fake, "", nil), "", `{"ids":[]}`); w.Code != http.StatusNotFound {
		t.Errorf("no token configured: %d, want 404", w.Code)
	}
	// Module off → route absent.
	if w := postResolve(resolveMux(t, fake, "tok", mustParseModules(t, "core")), "tok", `{"ids":[]}`); w.Code != http.StatusNotFound {
		t.Errorf("ai module off: %d, want 404", w.Code)
	}
}

func mustParseModules(t *testing.T, list string) modules.Set {
	t.Helper()
	set, err := modules.Parse(list)
	if err != nil {
		t.Fatal(err)
	}
	return set
}
