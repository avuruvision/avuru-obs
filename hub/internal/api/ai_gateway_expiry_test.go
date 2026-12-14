package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

// A rotation renews: the replacement gets the old key's LIFETIME from the
// moment of rotation, never its deadline — a key rotated because it is about
// to expire must not inherit the expiry, and an expired key must still be
// rotatable (the gateway refuses to create a key that is already expired).
func TestAIGatewayKeyRotateKeepsTheLifetimeNotTheDeadline(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := t0
	clock := func() time.Time { return now }
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	gw.Clock = clock
	mux, c := aiGatewayMuxAt(t, fake, gw, clock)
	seedWorkload(fake, "payments", "wl1")

	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod","expiresInDays":30}`)
	var first keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &first)
	if w.Code != 201 || first.ExpiresAt == nil || !first.ExpiresAt.Equal(t0.Add(30*24*time.Hour)) {
		t.Fatalf("create: %d %s, want expiry t0+30d", w.Code, w.Body)
	}

	// Rotated a day before it lapses: the new key runs 30 days from now.
	now = t0.Add(29 * 24 * time.Hour)
	w = aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys/"+first.ID+"/rotate", c["padmin"], "payments", "")
	var second keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &second)
	if want := now.Add(30 * 24 * time.Hour); w.Code != 201 || second.ExpiresAt == nil || !second.ExpiresAt.Equal(want) {
		t.Fatalf("rotate before expiry: %d %s, want expiry %v", w.Code, w.Body, want)
	}
	if up := gw.Keys["vk-2"]; up == nil || up.ExpiresAt == nil || !up.ExpiresAt.Equal(now.Add(30*24*time.Hour)) {
		t.Fatalf("upstream key expiry = %+v", up)
	}

	// Rotated after it lapsed: still possible, and renewed the same way.
	now = now.Add(31 * 24 * time.Hour)
	w = aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys/"+second.ID+"/rotate", c["padmin"], "payments", "")
	var third keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &third)
	if want := now.Add(30 * 24 * time.Hour); w.Code != 201 || third.ExpiresAt == nil || !third.ExpiresAt.Equal(want) {
		t.Fatalf("rotate an expired key: %d %s, want 201 and expiry %v", w.Code, w.Body, want)
	}
}

func TestAIGatewayKeyRotateWithoutExpiryStaysWithout(t *testing.T) {
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMux(t, fake, gw)
	seedWorkload(fake, "payments", "wl1")
	w := aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"prod"}`)
	var first keyResp
	_ = json.Unmarshal(w.Body.Bytes(), &first)
	w = aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys/"+first.ID+"/rotate", c["padmin"], "payments", "")
	if w.Code != 201 || strings.Contains(w.Body.String(), "expiresAt") || gw.Keys["vk-2"].ExpiresAt != nil {
		t.Fatalf("rotate a key without expiry: %d %s", w.Code, w.Body)
	}
}

// An expired key is still state "active" in the hub (the gateway refuses it;
// the row stays revocable and rotatable), so the list and the usage say
// "expired" in so many words rather than leaving the screen to show it live.
func TestAIGatewayKeyListAndUsageFlagExpiredKeys(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := t0
	clock := func() time.Time { return now }
	fake := &storagetest.Fake{}
	gw := aigateway.NewFake()
	mux, c := aiGatewayMuxAt(t, fake, gw, clock)
	seedWorkload(fake, "payments", "wl1")
	aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"short","expiresInDays":1}`)
	aiDo(mux, "POST", "/api/v1/ai/workloads/wl1/keys", c["padmin"], "payments", `{"name":"forever"}`)

	if w := aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/keys", c["pviewer"], "payments", ""); strings.Contains(w.Body.String(), `"expired":true`) {
		t.Fatalf("nothing has expired yet: %s", w.Body)
	}
	now = t0.Add(25 * time.Hour)
	var list struct {
		Keys []struct {
			Name    string `json:"name"`
			State   string `json:"state"`
			Expired bool   `json:"expired"`
		} `json:"keys"`
	}
	w := aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/keys", c["pviewer"], "payments", "")
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	got := map[string]bool{}
	for _, k := range list.Keys {
		got[k.Name] = k.Expired
		if k.State != "active" {
			t.Errorf("%s: state %q — expiry does not change the hub state", k.Name, k.State)
		}
	}
	if !got["short"] || got["forever"] {
		t.Fatalf("list expired flags = %v (%s)", got, w.Body)
	}
	var usage struct {
		Keys []struct {
			Name    string `json:"name"`
			Expired bool   `json:"expired"`
		} `json:"keys"`
	}
	w = aiDo(mux, "GET", "/api/v1/ai/workloads/wl1/usage", c["pviewer"], "payments", "")
	_ = json.Unmarshal(w.Body.Bytes(), &usage)
	got = map[string]bool{}
	for _, k := range usage.Keys {
		got[k.Name] = k.Expired
	}
	if !got["short"] || got["forever"] {
		t.Fatalf("usage expired flags = %v (%s)", got, w.Body)
	}
}
