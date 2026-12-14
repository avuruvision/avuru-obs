package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

// aiGatewayMux builds an authenticated mux with three identities:
//
//	padmin  — admin on payments (a PROJECT admin, not a global one)
//	pviewer — viewer on payments
//	sviewer — viewer on staging
//	sadmin — admin on staging
//
// and returns their session cookies by name.
func aiGatewayMux(t *testing.T, fake *storagetest.Fake, gw aigateway.Adapter) (*http.ServeMux, map[string]*http.Cookie) {
	t.Helper()
	return aiGatewayMuxAt(t, fake, gw, nil)
}

// aiGatewayMuxAt is aiGatewayMux with the hub's clock injected (nil = real).
func aiGatewayMuxAt(t *testing.T, fake *storagetest.Fake, gw aigateway.Adapter, clock func() time.Time) (*http.ServeMux, map[string]*http.Cookie) {
	t.Helper()
	if fake == nil {
		fake = &storagetest.Fake{}
	}
	fake.Tenants = []string{"payments", "staging"}
	svc := auth.NewService(func() storage.Store { return fake }, time.Hour)
	h, _ := auth.HashPassword("pw")
	cookies := map[string]*http.Cookie{}
	for _, u := range []struct {
		id, scope string
		role      auth.Role
	}{
		{"padmin", "payments", auth.RoleAdmin}, {"pviewer", "payments", auth.RoleViewer}, {"sviewer", "staging", auth.RoleViewer},
		{"sadmin", "staging", auth.RoleAdmin},
	} {
		_ = fake.SaveAuthUser(context.Background(), storage.AuthUser{ID: u.id, Email: u.id + "@x.io", Name: u.id, PasswordHash: h, Origin: "local"})
		_ = fake.ReplaceAuthGrants(context.Background(), u.id, []storage.AuthGrant{{UserID: u.id, Scope: u.scope, Role: string(u.role)}})
		token, _, err := svc.Login(context.Background(), u.id+"@x.io", "pw", "test")
		if err != nil {
			t.Fatal(err)
		}
		cookies[u.id] = &http.Cookie{Name: sessionCookieName, Value: token}
	}
	mux := http.NewServeMux()
	Register(mux, func() storage.Store { return fake }, Config{Auth: svc, AIGateway: gw, AIGatewayInferenceURL: "http://ai-gateway:8080", Clock: clock})
	return mux, cookies
}

func aiDo(mux *http.ServeMux, method, path string, cookie *http.Cookie, tenant, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if tenant != "" {
		req.Header.Set("X-Avuru-Tenant", tenant)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestAIGatewayRoutesAbsentWithoutAdapter(t *testing.T) {
	mux := newMux(&storagetest.Fake{})
	if w := get(t, mux, "/api/v1/ai/gateway"); w.Code != http.StatusNotFound {
		t.Fatalf("no adapter: %d, want 404", w.Code)
	}
	if w := get(t, mux, "/api/v1/ai/workloads"); w.Code != http.StatusNotFound {
		t.Fatalf("no adapter: %d, want 404", w.Code)
	}
}

func TestAIGatewayStatus(t *testing.T) {
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, nil, gw)
	w := aiDo(mux, "GET", "/api/v1/ai/gateway", c["pviewer"], "payments", "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var resp struct {
		Kind          string `json:"kind"`
		Reachable     bool   `json:"reachable"`
		InferenceURL  string `json:"inferenceUrl"`
		SingleReplica bool   `json:"singleReplica"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Kind != "fake" || !resp.Reachable || resp.InferenceURL != "http://ai-gateway:8080" || !resp.SingleReplica {
		t.Errorf("status = %+v", resp)
	}
	gw.Err = aigateway.ErrUnavailable
	w = aiDo(mux, "GET", "/api/v1/ai/gateway", c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"reachable":false`) {
		t.Errorf("down gateway must be REPORTED, not 5xx: %d %s", w.Code, w.Body)
	}
}

func TestAIWorkloadCRUDAndProjectIsolation(t *testing.T) {
	fake := &storagetest.Fake{}
	mux, c := aiGatewayMux(t, fake, aigateway.NewFake())

	// A viewer cannot create; a project admin can.
	if w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["pviewer"], "payments", `{"name":"checkout","kind":"application"}`); w.Code != 403 {
		t.Fatalf("viewer create: %d", w.Code)
	}
	w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["padmin"], "payments", `{"name":"checkout","kind":"application","owner":"team-pay","environment":"prod"}`)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var created struct {
		ID, Project, Name, Kind string
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.ID == "" || created.Project != "payments" || created.Kind != "application" {
		t.Fatalf("created = %+v", created)
	}

	// The payments admin, forging staging in the header, is refused: the grant
	// is on payments, and project() checks the HEADER's project.
	if w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["padmin"], "staging", `{"name":"x","kind":"agent"}`); w.Code != 403 {
		t.Fatalf("forged tenant: %d, want 403", w.Code)
	}
	// The staging viewer sees nothing of payments.
	w = aiDo(mux, "GET", "/api/v1/ai/workloads", c["sviewer"], "staging", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "checkout") {
		t.Fatalf("staging list leaks payments: %d %s", w.Code, w.Body)
	}
	if w := aiDo(mux, "GET", "/api/v1/ai/workloads", c["sviewer"], "payments", ""); w.Code != 403 {
		t.Fatalf("staging viewer reading payments: %d", w.Code)
	}
	// The payments viewer sees it.
	w = aiDo(mux, "GET", "/api/v1/ai/workloads", c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"checkout"`) {
		t.Fatalf("payments list: %d %s", w.Code, w.Body)
	}

	// Validation.
	for _, body := range []string{`{"name":"","kind":"agent"}`, `{"name":"x","kind":"robot"}`, `{"name":"` + strings.Repeat("n", 201) + `","kind":"agent"}`} {
		if w := aiDo(mux, "POST", "/api/v1/ai/workloads", c["padmin"], "payments", body); w.Code != 400 {
			t.Errorf("body %s → %d, want 400", body, w.Code)
		}
	}

	// Update keeps the id, changes the fields; a staging id is 404 from payments.
	w = aiDo(mux, "PUT", "/api/v1/ai/workloads/"+created.ID, c["padmin"], "payments", `{"name":"checkout-v2","kind":"agent","owner":"team-pay","environment":"prod"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"checkout-v2"`) {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	if w := aiDo(mux, "PUT", "/api/v1/ai/workloads/"+created.ID, c["sviewer"], "staging", `{"name":"pwned","kind":"agent"}`); w.Code != 403 && w.Code != 404 {
		t.Fatalf("cross-project update: %d", w.Code)
	}

	// Delete is refused while a live key exists, then allowed.
	fake.AIGatewayKeys = map[string]storage.AIGatewayKey{"k1": {ID: "k1", Project: "payments", WorkloadID: created.ID, State: storage.AIGatewayKeyActive, UpstreamID: "vk-1"}}
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/"+created.ID, c["padmin"], "payments", ""); w.Code != 409 {
		t.Fatalf("delete with a live key: %d, want 409", w.Code)
	}
	fake.AIGatewayKeys["k1"] = storage.AIGatewayKey{ID: "k1", Project: "payments", WorkloadID: created.ID, State: storage.AIGatewayKeyRevoked, UpstreamID: "vk-1"}
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/"+created.ID, c["padmin"], "payments", ""); w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := aiDo(mux, "DELETE", "/api/v1/ai/workloads/"+created.ID, c["padmin"], "payments", ""); w.Code != 404 {
		t.Fatalf("second delete: %d", w.Code)
	}
}
