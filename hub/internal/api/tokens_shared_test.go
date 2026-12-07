package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
	"github.com/avuru/avuru-obs/hub/internal/storage/storagetest"
)

// sharedTokensMux is a public-showcase install: anonymous visitors are Viewer
// on `demo`, the shared demo account exists, and one ordinary user is signed
// in beside them. The two shared identities are used by everyone at once,
// which is exactly why neither may hold a personal credential.
func sharedTokensMux(t *testing.T) (mux *http.ServeMux, f *storagetest.Fake, demoCookie, ownerCookie *http.Cookie) {
	t.Helper()
	ctx := context.Background()
	f = &storagetest.Fake{Tenants: []string{"demo"}}
	svc := auth.NewService(func() storage.Store { return f }, time.Hour)
	if err := svc.EnsureDemoUser(ctx, "demo@avuru.obs", "demo-pw"); err != nil {
		t.Fatal(err)
	}
	h, err := auth.HashPassword("pw")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SaveAuthUser(ctx, storage.AuthUser{
		ID: "owner", Email: "owner@x.io", Name: "Owner", PasswordHash: h, Origin: "local"}); err != nil {
		t.Fatal(err)
	}
	demoToken, _, err := svc.Login(ctx, "demo@avuru.obs", "demo-pw", "test")
	if err != nil {
		t.Fatal(err)
	}
	ownerToken, _, err := svc.Login(ctx, "owner@x.io", "pw", "test")
	if err != nil {
		t.Fatal(err)
	}
	anon := &auth.Identity{Name: "Anonymous", Anonymous: true,
		Grants: []auth.Grant{{Scope: "demo", Role: auth.RoleViewer}}}
	mux = http.NewServeMux()
	Register(mux, func() storage.Store { return f }, Config{Auth: svc, AnonymousIdentity: anon})
	return mux, f,
		&http.Cookie{Name: sessionCookieName, Value: demoToken},
		&http.Cookie{Name: sessionCookieName, Value: ownerToken}
}

// TestCreateAPITokenRefusedForDemoViewer: the demo account is one login shared
// by every visitor. A token minted on it would be a long-lived credential that
// outlives the visit and that no one owns, so the route refuses and nothing is
// stored.
func TestCreateAPITokenRefusedForDemoViewer(t *testing.T) {
	mux, f, demo, _ := sharedTokensMux(t)

	w := doBody(mux, "POST", "/api/v1/tokens", demo, `{"name":"kept-after-the-visit"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("demo viewer minted a token: status = %d body=%s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "avurut_") {
		t.Fatalf("a refused request still returned a secret: %s", w.Body)
	}
	toks, err := f.ListAuthTokens(context.Background(), auth.DemoViewerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(toks) != 0 {
		t.Fatalf("%d token(s) stored for the demo account, want none", len(toks))
	}
}

// TestCreateAPITokenRefusedForAnonymous: with no credential at all the request
// still reaches the handler as the anonymous identity on an install that
// configures one. It has no user row to own a token.
func TestCreateAPITokenRefusedForAnonymous(t *testing.T) {
	mux, f, _, _ := sharedTokensMux(t)

	w := doBody(mux, "POST", "/api/v1/tokens", nil, `{"name":"no-one-owns-this"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("anonymous minted a token: status = %d body=%s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "avurut_") {
		t.Fatalf("a refused request still returned a secret: %s", w.Body)
	}
	toks, err := f.ListAuthTokens(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(toks) != 0 {
		t.Fatalf("%d token(s) stored with no owner, want none", len(toks))
	}
}

// TestCreateAPITokenStillWorksBesideSharedIdentities: the refusal is about the
// two shared identities, not about the install. An ordinary user on the same
// showcase keeps the feature.
func TestCreateAPITokenStillWorksBesideSharedIdentities(t *testing.T) {
	mux, _, _, owner := sharedTokensMux(t)

	w := doBody(mux, "POST", "/api/v1/tokens", owner, `{"name":"ci-script"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("ordinary user: status = %d body=%s", w.Code, w.Body)
	}
}
