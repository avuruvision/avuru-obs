package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/modules"
	"github.com/avuru/avuru-obs/hub/internal/storage"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

func TestAIGatewayPolicyRoundTripAndUsage(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod","policy":{"allowedModels":["gpt-4o"]}}`)
	var k keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &k)
	path := "/api/v1/ai/workloads/wl1/keys/" + k.ID + "/policy"

	w = aiDo(mux, "GET", path, c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"allowedModels":["gpt-4o"]`) {
		t.Fatalf("get policy: %d %s", w.Code, w.Body)
	}
	if w := aiDo(mux, "PUT", path, c["pviewer"], "payments", `{"allowedModels":[]}`); w.Code != 403 {
		t.Fatalf("viewer put: %d", w.Code)
	}
	w = aiDo(mux, "PUT", path, c["padmin"], "payments", `{"allowedModels":["gpt-4o-mini"],"monthlyBudgetUsd":10,"requestsPerMinute":30}`)
	if w.Code != 200 {
		t.Fatalf("put policy: %d %s", w.Code, w.Body)
	}
	if p := gw.Keys["vk-1"].Policy; p.AllowedModels[0] != "gpt-4o-mini" || *p.MonthlyBudgetUSD != 10 || *p.RequestsPerMinute != 30 {
		t.Fatalf("upstream policy = %+v", p)
	}
	if w := aiDo(mux, "PUT", path, c["padmin"], "payments", `{"monthlyBudgetUsd":-1}`); w.Code != 400 {
		t.Errorf("negative budget: %d", w.Code)
	}
	if w := aiDo(mux, "PUT", path, c["sviewer"], "staging", `{"allowedModels":[]}`); w.Code != 403 && w.Code != 404 {
		t.Errorf("cross-project put: %d", w.Code)
	}

	gw.Keys["vk-1"].Usage = aigateway.Usage{SpentUSD: 3.5, BudgetUSD: gw.Keys["vk-1"].Policy.MonthlyBudgetUSD}
	w = aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/usage", c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"spentUsd":3.5`) || !strings.Contains(w.Body.String(), `"budgetUsd":10`) || !strings.Contains(w.Body.String(), `"source":"gateway"`) {
		t.Fatalf("usage: %d %s", w.Code, w.Body)
	}
	// A gateway outage does not hide the key list: each entry reports its error.
	gw.Err = aigateway.ErrUnavailable
	w = aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/usage", c["pviewer"], "payments", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"error":"`) {
		t.Fatalf("usage with gateway down: %d %s", w.Code, w.Body)
	}
}

func TestCapabilitiesAIGateway(t *testing.T) {
	for _, tc := range []struct {
		name string
		gw   aigateway.Adapter
		mods string
		want bool
	}{
		{"adapter + ai module", aigateway.NewFake(), "core,ai", true},
		{"no adapter", nil, "core,ai", false},
		{"adapter, ai off", aigateway.NewFake(), "core", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set, _ := modules.Parse(tc.mods)
			mux := http.NewServeMux()
			Register(mux, func() storage.Store { return &storagetest.Fake{} }, Config{Modules: set, AIGateway: tc.gw})
			var resp struct {
				AIGateway bool `json:"aiGateway"`
			}
			rec := get(t, mux, "/api/v1/capabilities")
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			if resp.AIGateway != tc.want {
				t.Errorf("aiGateway = %v, want %v", resp.AIGateway, tc.want)
			}
		})
	}
}

// The PUT answers with the policy the GATEWAY holds after the write, read
// back from it — here a gateway that normalises the model order.
func TestAIGatewayPolicyPutReturnsWhatTheGatewayHolds(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	gw.ApplyPolicy = func(_, sent aigateway.Policy) aigateway.Policy {
		sent.AllowedModels = append([]string(nil), sent.AllowedModels...)
		sort.Strings(sent.AllowedModels)
		return sent
	}
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod"}`)
	var k keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &k)
	w = aiDo(mux, "PUT", "/api/v1/ai/workloads/wl1/keys/"+k.ID+"/policy", c["padmin"], "payments", `{"allowedModels":["gpt-4o-mini","gpt-4o"]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"allowedModels":["gpt-4o","gpt-4o-mini"]`) {
		t.Fatalf("put: %d %s, want the gateway's order (read back), not the request's", w.Code, w.Body)
	}
	if gw.Calls[len(gw.Calls)-1] != "GetPolicy" {
		t.Errorf("the answer must come from a read-back after the write: calls %v", gw.Calls)
	}
}

// A gateway that did not apply the write as sent is reported, never answered
// with a 200 echo of the request: Bifrost v2.2.1 kept an omitted budget.
func TestAIGatewayPolicyPutReportsAPolicyTheGatewayDidNotApply(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	gw.ApplyPolicy = aigateway.PartialUpdate
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod","policy":{"monthlyBudgetUsd":10}}`)
	var k keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &k)
	w = aiDo(mux, "PUT", "/api/v1/ai/workloads/wl1/keys/"+k.ID+"/policy", c["padmin"], "payments", `{"allowedModels":[]}`)
	if w.Code != 502 || !strings.Contains(w.Body.String(), "10 USD") {
		t.Fatalf("clearing a budget the gateway kept: %d %s, want 502 naming what the gateway holds", w.Code, w.Body)
	}
}

// PUT replaces the whole policy: a body without allowedModels must not widen a
// restricted key to "any model".
func TestAIGatewayPolicyPutRequiresAllowedModels(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod","policy":{"allowedModels":["gpt-4o"]}}`)
	var k keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &k)
	path := "/api/v1/ai/workloads/wl1/keys/" + k.ID + "/policy"

	for _, body := range []string{`{"monthlyBudgetUsd":5}`, `{}`, `{"allowedModels":null}`} {
		w = aiDo(mux, "PUT", path, c["padmin"], "payments", body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "allowedModels is required; [] means any model") {
			t.Errorf("PUT %s: %d %s", body, w.Code, w.Body)
		}
	}
	if got := gw.Keys["vk-1"].Policy.AllowedModels; len(got) != 1 || got[0] != "gpt-4o" {
		t.Errorf("a refused PUT changed the allowlist: %v", got)
	}
	if w = aiDo(mux, "PUT", path, c["padmin"], "payments", `{"allowedModels":[]}`); w.Code != 200 {
		t.Errorf("explicit [] must stay valid: %d %s", w.Code, w.Body)
	}
}

func TestAIGatewayPolicyRejectsWildcardModel(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod","policy":{"allowedModels":["gpt-4o"]}}`)
	var k keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &k)
	path := "/api/v1/ai/workloads/wl1/keys/" + k.ID + "/policy"
	if w = aiDo(mux, "PUT", path, c["padmin"], "payments", `{"allowedModels":["gpt-4o","*"]}`); w.Code != 400 {
		t.Errorf("PUT wildcard: %d %s", w.Code, w.Body)
	}
	if w = aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"x","policy":{"allowedModels":["*"]}}`); w.Code != 400 {
		t.Errorf("mint wildcard: %d %s", w.Code, w.Body)
	}
}
