//go:build e2e

// The trusted attribution path end to end (design/2026-09-22-ai-gateway.md,
// plan 2). OPT-IN: AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION=1 under the aigateway
// overlay with the attributed Bifrost config (make e2e-aigateway-attribution).
//
// Four properties:
//  1. a key the hub knows lands its spans under ITS project and workload;
//  2. a key the hub does not know is dropped — never stored under a guess;
//  3. a sender that forges avuru.tenant on the trusted receiver is overwritten
//     by the key's project, and one without the bearer token is refused;
//  4. the hub being down does not stop attribution (stale grace).
package e2e

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func requireAIGatewayAttributionE2E(t *testing.T) {
	t.Helper()
	requireAIGatewayE2E(t)
	if os.Getenv("AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION") != "1" {
		t.Skip("set AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION=1 (make e2e-aigateway-attribution)")
	}
}

var aiCollectorURL = envOr("AVURUOBS_E2E_AI_COLLECTOR_URL", "http://localhost:4358")

func chExec(t *testing.T, query string) {
	t.Helper()
	resp, err := http.Post(chURL+"/?user=avuru&password=avuru", "text/plain", strings.NewReader(query))
	if err != nil {
		t.Fatalf("clickhouse exec: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		buf := make([]byte, 4096)
		n, _ := resp.Body.Read(buf)
		t.Fatalf("clickhouse exec %s: %s\n%s", resp.Status, query, buf[:n])
	}
}

// registerKey writes what plan 3's API will write: a workload and an ACTIVE
// key row whose UpstreamId is the Bifrost virtual key id.
func registerKey(t *testing.T, project, workloadID, keyID, upstreamID string) {
	t.Helper()
	chExec(t, fmt.Sprintf(`INSERT INTO otel.ai_workload (Id, Project, Name, Kind, Owner, Environment, CreatedBy)
VALUES ('%s', '%s', 'e2e-agent', 'agent', 'e2e', 'test', 'e2e')`, workloadID, project))
	chExec(t, fmt.Sprintf(`INSERT INTO otel.ai_gateway_key (Id, Project, WorkloadId, Name, UpstreamName, UpstreamId, Prefix, State, CreatedBy)
VALUES ('%s', '%s', '%s', 'e2e', 'avuru:%s:%s:%s', '%s', 'sk-bf-e2e', 'active', 'e2e')`,
		keyID, project, workloadID, project, workloadID, keyID, upstreamID))
}

// attributedCount counts spans landed under the attributed path: the span
// carries the gateway-validated key id under bifrost.virtual_key.id — the
// live Bifrost attribute name (Task 6's boot probe), not the
// virtual_key_id the design doc originally assumed — and the aiattribution
// processor has stamped the resource with the key's project and the span
// with its workload.
func attributedCount(t *testing.T, vkID, tenant, workload string) int {
	t.Helper()
	return chCount(t, fmt.Sprintf(`SpanAttributes['bifrost.virtual_key.id'] = '%s'
		AND ResourceAttributes['avuru.tenant'] = '%s'
		AND ResourceAttributes['avuru.ai.managed'] = 'true'
		AND SpanAttributes['avuru.ai.workload'] = '%s'`, vkID, tenant, workload))
}

func TestAIGatewayAttribution_KnownKeyLandsUnderItsProject(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	vk := createVK(t, vkSpec{Name: "attr-known"})
	registerKey(t, "payments", "wl-pay", "key-pay", vk.ID)

	if r := chat(t, vk.Value, modelChat, "attributed call", false); r.Status != 200 {
		t.Fatalf("chat: %d %s", r.Status, r.Body)
	}
	poll(t, 45*time.Second, func() error {
		if n := attributedCount(t, vk.ID, "payments", "wl-pay"); n < 1 {
			return fmt.Errorf("no span attributed to payments/wl-pay yet")
		}
		return nil
	})
	// Nothing from this key under any other tenant.
	if n := chCount(t, fmt.Sprintf(`SpanAttributes['bifrost.virtual_key.id'] = '%s' AND ResourceAttributes['avuru.tenant'] != 'payments'`, vk.ID)); n != 0 {
		t.Errorf("%d spans for the key landed outside payments", n)
	}
	if n := chCount(t, fmt.Sprintf(`SpanAttributes['bifrost.virtual_key.id'] = '%s' AND SpanAttributes['avuru.ai.key'] != 'key-pay'`, vk.ID)); n != 0 {
		t.Errorf("%d spans carry the wrong avuru.ai.key", n)
	}
}

func TestAIGatewayAttribution_UnknownKeyIsDropped(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	known := createVK(t, vkSpec{Name: "attr-canary"})
	registerKey(t, "payments", "wl-canary", "key-canary", known.ID)
	unknown := createVK(t, vkSpec{Name: "attr-unknown"}) // never registered with the hub

	if r := chat(t, unknown.Value, modelChat, "unknown key", false); r.Status != 200 {
		t.Fatalf("inference itself must work (the gateway does not know the hub): %d", r.Status)
	}
	// A canary AFTER the unknown call: once it has landed, the unknown span
	// has had every chance to land too.
	if r := chat(t, known.Value, modelChat, "canary", false); r.Status != 200 {
		t.Fatalf("canary: %d", r.Status)
	}
	poll(t, 45*time.Second, func() error {
		if attributedCount(t, known.ID, "payments", "wl-canary") < 1 {
			return fmt.Errorf("canary not landed")
		}
		return nil
	})
	time.Sleep(3 * time.Second)
	if n := chCount(t, fmt.Sprintf(`SpanAttributes['bifrost.virtual_key.id'] = '%s'`, unknown.ID)); n != 0 {
		t.Errorf("%d spans stored for a key the hub does not know — they must be dropped, not guessed", n)
	}
}

// otlpJSON builds a minimal OTLP/JSON trace export: one resource claiming
// avuru.tenant=<claimed>, one span carrying the given key id under the
// attribute the aiattribution processor actually reads
// (bifrost.virtual_key.id — see attributedCount).
func otlpJSON(claimed, vkID, spanName string) string {
	return fmt.Sprintf(`{"resourceSpans":[{"resource":{"attributes":[
{"key":"service.name","value":{"stringValue":"forger"}},
{"key":"avuru.tenant","value":{"stringValue":"%s"}}]},
"scopeSpans":[{"scope":{"name":"e2e"},"spans":[{"traceId":"%s","spanId":"%s","name":"%s","kind":1,
"startTimeUnixNano":"%d","endTimeUnixNano":"%d",
"attributes":[{"key":"bifrost.virtual_key.id","value":{"stringValue":"%s"}}]}]}]}]}`,
		claimed, strings.Repeat("ab", 16), strings.Repeat("cd", 8), spanName,
		time.Now().Add(-time.Second).UnixNano(), time.Now().UnixNano(), vkID)
}

func TestAIGatewayAttribution_ForgedTenantIsOverwrittenAndUnkeyedSenderRefused(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	vk := createVK(t, vkSpec{Name: "attr-forge"})
	registerKey(t, "payments", "wl-forge", "key-forge", vk.ID)

	// No bearer token → the receiver refuses before any processor runs.
	resp, err := http.Post(aiCollectorURL+"/v1/traces", "application/json", strings.NewReader(otlpJSON("attacker", vk.ID, "unkeyed")))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("unauthenticated export to the AI receiver → %d, want 401", resp.StatusCode)
	}

	// With the token but a forged tenant → stored under the key's project.
	req, _ := http.NewRequest(http.MethodPost, aiCollectorURL+"/v1/traces", strings.NewReader(otlpJSON("attacker", vk.ID, "forged-tenant")))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer e2e-aigateway-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("authenticated export → %d", resp.StatusCode)
	}
	poll(t, 45*time.Second, func() error {
		if chCount(t, fmt.Sprintf(`SpanName = 'forged-tenant' AND SpanAttributes['bifrost.virtual_key.id'] = '%s' AND ResourceAttributes['avuru.tenant'] = 'payments'`, vk.ID)) < 1 {
			return fmt.Errorf("forged span not yet stored under payments")
		}
		return nil
	})
	if n := chCount(t, `SpanName = 'forged-tenant' AND ResourceAttributes['avuru.tenant'] = 'attacker'`); n != 0 {
		t.Errorf("%d spans stored under the claimed tenant", n)
	}
}

func TestAIGatewayAttribution_SurvivesHubOutage(t *testing.T) {
	requireAIGatewayAttributionE2E(t)
	vk := createVK(t, vkSpec{Name: "attr-hubdown"})
	registerKey(t, "payments", "wl-hubdown", "key-hubdown", vk.ID)
	// Warm the processor's cache with one attributed call.
	if r := chat(t, vk.Value, modelChat, "warm", false); r.Status != 200 {
		t.Fatalf("warm: %d", r.Status)
	}
	poll(t, 45*time.Second, func() error {
		if attributedCount(t, vk.ID, "payments", "wl-hubdown") < 1 {
			return fmt.Errorf("warm span not landed")
		}
		return nil
	})

	composeAIGateway(t, "stop", "hub")
	t.Cleanup(func() { composeAIGateway(t, "start", "hub") })
	time.Sleep(3 * time.Second) // past cache_ttl (2s): the next resolve must fail over to stale
	if r := chat(t, vk.Value, modelChat, "hub down", false); r.Status != 200 {
		t.Fatalf("inference with the hub down: %d", r.Status)
	}
	poll(t, 45*time.Second, func() error {
		if attributedCount(t, vk.ID, "payments", "wl-hubdown") < 2 {
			return fmt.Errorf("span emitted during the outage not attributed (stale grace)")
		}
		return nil
	})
}
