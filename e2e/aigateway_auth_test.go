//go:build e2e

// The chart's management mode (governance auth ON), end to end (final review
// I6). Bifrost's management API shares the inference port, so "only the hub
// can manage the gateway" rests entirely on its admin authentication: every
// management route must refuse a caller without the admin credentials.
// OPT-IN: make e2e-aigateway-auth (AVURUOBS_E2E_AIGATEWAY_ADMIN set).
package e2e

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func requireAIGatewayAuthE2E(t *testing.T) {
	t.Helper()
	requireAIGatewayE2E(t)
	if aigwAdmin == "" {
		t.Skip("set AVURUOBS_E2E_AIGATEWAY_ADMIN (make e2e-aigateway-auth)")
	}
}

// managementRoutes is one or more routes per management handler Bifrost
// v2.2.1 registers on the API router (transports/bifrost-http/server/
// server.go, RegisterAPIRoutes). Writes carry a body that is not JSON, so a
// route that does NOT check credentials answers 400 instead of changing
// anything — and still shows up here as not refusing.
var managementRoutes = []struct{ method, path string }{
	{"GET", "/api/governance/virtual-keys"},
	{"POST", "/api/governance/virtual-keys"},
	{"POST", "/api/governance/virtual-keys/rotate"},
	{"GET", "/api/governance/virtual-keys/probe-id"},
	{"PUT", "/api/governance/virtual-keys/probe-id"},
	{"DELETE", "/api/governance/virtual-keys/probe-id"},
	{"POST", "/api/governance/virtual-keys/probe-id/rotate"},
	{"GET", "/api/governance/budgets"},
	{"GET", "/api/governance/rate-limits"},
	{"GET", "/api/governance/teams"},
	{"GET", "/api/governance/customers"},
	{"GET", "/api/governance/model-configs"},
	{"GET", "/api/governance/providers"},
	{"GET", "/api/governance/pricing-overrides"},
	{"GET", "/api/providers"},
	{"POST", "/api/providers"},
	{"GET", "/api/providers/openai"},
	{"PUT", "/api/providers/openai"},
	{"GET", "/api/providers/openai/keys"},
	{"GET", "/api/keys"},
	{"GET", "/api/models"},
	{"PUT", "/api/models/catalog"},
	{"GET", "/api/config"},
	{"PUT", "/api/config"},
	{"POST", "/api/config/metadata"},
	{"GET", "/api/proxy-config"},
	{"PUT", "/api/proxy-config"},
	{"POST", "/api/pricing/force-sync"},
	{"GET", "/api/plugins"},
	{"GET", "/api/plugins/loaded"},
	{"GET", "/api/plugins/otel"},
	{"POST", "/api/plugins"},
	{"PUT", "/api/plugins/otel"},
	{"DELETE", "/api/plugins/probe-plugin"},
	{"GET", "/api/logs"},
	{"GET", "/api/logs/stats"},
	{"DELETE", "/api/logs"},
	{"GET", "/api/mcp-logs"},
	{"GET", "/api/mcp/clients"},
	{"POST", "/api/mcp/client"},
	{"GET", "/api/mcp/sessions"},
	{"GET", "/api/oauth2/sessions"},
	{"GET", "/api/prompt-repo/prompts"},
	{"GET", "/api/feature-flags"},
	{"GET", "/api/notifications"},
	{"POST", "/api/session/ws-ticket"},
	{"DELETE", "/api/cache/clear/probe"},
	{"GET", "/metrics"},
}

type probeResult struct {
	status int
	body   string
}

func probe(t *testing.T, method, path string, admin bool) probeResult {
	t.Helper()
	var req *http.Request
	if method != "GET" && method != "DELETE" {
		req, _ = http.NewRequest(method, aigwURL+path, strings.NewReader("{not json"))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req, _ = http.NewRequest(method, aigwURL+path, nil)
	}
	if admin {
		if u, p, ok := strings.Cut(aigwAdmin, ":"); ok {
			req.SetBasicAuth(u, p)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return probeResult{status: resp.StatusCode, body: string(raw)}
}

func TestAIGatewayAuth_ManagementRoutesRefuseUnauthenticated(t *testing.T) {
	requireAIGatewayAuthE2E(t)
	// Bifrost's dashboard is registered last with a catch-all GET: any path
	// no handler claims answers 200 with the dashboard's HTML shell, with or
	// without credentials. A route that is not registered in this
	// configuration (the logging routes, with logs_store disabled as the
	// chart ships it) therefore answers exactly like a path that never
	// existed — which is what "not registered" is checked against.
	shell := probe(t, "GET", "/api/avuru-probe-no-such-route", false)
	// A 404/405 alone proves nothing: a handler that is registered but answers
	// 404 for an unknown id (virtual-keys/probe-id, plugins/probe-plugin,
	// cache/clear/probe) would pass as "not registered" while being reachable
	// without credentials. So the answer is compared with the SAME method on a
	// path that cannot exist; a 404 that differs from that baseline (status or
	// body, the request path normalised out) is a finding.
	const nonexistent = "/api/__avuru_nonexistent__"
	norm := func(r probeResult, path string) string {
		return strings.ReplaceAll(r.body, path, "<path>")
	}
	baseline := map[string]probeResult{}
	baselineFor := func(method string) probeResult {
		if b, ok := baseline[method]; ok {
			return b
		}
		b := probe(t, method, nonexistent, false)
		baseline[method] = b
		return b
	}
	notRegistered := func(method, path string, anon probeResult) bool {
		admin := probe(t, method, path, true)
		if admin.status != anon.status || admin.body != anon.body {
			return false
		}
		base := baselineFor(method)
		if anon.status == http.StatusNotFound || anon.status == http.StatusMethodNotAllowed {
			return anon.status == base.status && norm(anon, path) == norm(base, nonexistent)
		}
		return method == "GET" && anon.status == shell.status && anon.body == shell.body
	}
	for _, r := range managementRoutes {
		anon := probe(t, r.method, r.path, false)
		switch {
		case anon.status == http.StatusUnauthorized:
			t.Logf("RECORD %-6s %-45s no credentials -> 401", r.method, r.path)
		case notRegistered(r.method, r.path, anon):
			t.Logf("RECORD %-6s %-45s not registered here (%d, the same with credentials as for a path that does not exist)", r.method, r.path, anon.status)
		default:
			t.Errorf("FINDING %s %s answered %d WITHOUT credentials (want 401): reachable by anything that can reach the inference port", r.method, r.path, anon.status)
		}
	}
	// The admin credentials themselves work (or the 401s above prove nothing).
	if got := probe(t, "GET", "/api/governance/virtual-keys", true); got.status != 200 {
		t.Fatalf("GET /api/governance/virtual-keys WITH the admin credentials: %d, want 200", got.status)
	}
	// Inference stays keyed by the virtual key alone, never by admin auth.
	vk := createVK(t, vkSpec{Name: "auth-inference"})
	if r := chat(t, vk.Value, modelChat, "inference with auth on", false); r.Status != 200 {
		t.Errorf("inference with a virtual key and NO admin credentials: %d %s", r.Status, r.Body)
	}
}

// Routes Bifrost leaves open by design at v2.2.1 (middlewares.go
// systemWhitelistedRoutes, and the routes registered without the auth
// middleware). Recorded, not asserted: none of them manages the gateway.
func TestAIGatewayAuth_RecordPublicRoutes(t *testing.T) {
	requireAIGatewayAuthE2E(t)
	for _, r := range []struct{ method, path string }{
		{"GET", "/health"},
		{"GET", "/api/version"},
		{"GET", "/api/session/is-auth-enabled"},
		{"GET", "/api/governance/virtual-keys/quota"}, // self-service: the virtual key is the credential
		{"GET", "/.well-known/oauth-authorization-server"},
		// MCP OAuth issuance: registered with no middleware. FINDING (this fix
		// wave, runbook F-oauth2-register): a well-formed registration answers
		// 201 and writes a row to Bifrost's store without credentials, even
		// with governance auth on and OAuth discovery off. Recorded, not
		// fixed: closing it is a NetworkPolicy or a design decision.
		{"POST", "/oauth2/register"},
		{"GET", "/oauth2/authorize"},
		{"POST", "/oauth2/token"},
	} {
		t.Logf("RECORD public %-6s %-45s no credentials -> %d", r.method, r.path, probe(t, r.method, r.path, false).status)
	}
}
