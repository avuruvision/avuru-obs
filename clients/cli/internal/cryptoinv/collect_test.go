package cryptoinv

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeRunner answers `kubectl get <resource> ...` from fixtures and records
// every argument list it was handed.
type fakeRunner struct {
	t     *testing.T
	fail  map[string]error // by resource
	calls [][]string
}

var fixtureFor = map[string]string{
	"certificates.cert-manager.io":          "certificates.json",
	"ingresses.networking.k8s.io":           "ingresses.json",
	"gateways.gateway.networking.k8s.io":    "gateways.json",
	"gateways.networking.istio.io":          "istio-gateways.json",
	"peerauthentications.security.istio.io": "peerauthentications.json",
	"destinationrules.networking.istio.io":  "destinationrules.json",
}

func (f *fakeRunner) Run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	resource := args[1]
	if err, ok := f.fail[resource]; ok {
		return nil, err
	}
	name, ok := fixtureFor[resource]
	if !ok {
		f.t.Fatalf("unexpected resource %q", resource)
	}
	return fixture(f.t, name), nil
}

func kubectlSays(stderr string) error {
	return &RunError{Stderr: stderr, Err: errors.New("exit status 1")}
}

func TestCollectJoinsEndpointsToTheCertificateThatWritesTheirSecret(t *testing.T) {
	res, err := Collect(context.Background(), &fakeRunner{t: t}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var shop, manual, istio, gwapi Item
	for _, it := range res.Items {
		if it.Role != RoleTLSEndpoint {
			continue
		}
		switch it.Name {
		case "shop":
			shop = it
		case "manual":
			manual = it
		case "istio-ingress:443":
			istio = it
		case "public-gw/https":
			gwapi = it
		}
	}
	if shop.KeyAlgorithm != "RSA" || shop.KeySize != 2048 || shop.Issuer != "ClusterIssuer/letsencrypt-prod" || shop.NotAfter != "2027-02-11T09:00:00Z" {
		t.Fatalf("shop endpoint did not take its Certificate's key, issuer and expiry: %+v", shop)
	}
	// No Certificate declares manual-tls or wildcard-tls, and we do not read Secrets.
	if manual.KeyAlgorithm != NotDeclared || manual.Issuer != "" {
		t.Fatalf("manual: %+v", manual)
	}
	if gwapi.KeyAlgorithm != NotDeclared {
		t.Fatalf("gateway listener: %+v", gwapi)
	}
	// The Istio gateway's credential lives in the mesh root namespace, not in
	// the Gateway's own.
	if istio.KeyAlgorithm != "ECDSA" || istio.KeySize != 384 {
		t.Fatalf("istio gateway did not join through the mesh root namespace: %+v", istio)
	}
}

func TestCollectOrdersByRoleThenNamespace(t *testing.T) {
	res, err := Collect(context.Background(), &fakeRunner{t: t}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, it := range res.Items {
		if roleOrder[it.Role] < last {
			t.Fatalf("role %s appears after a later role", it.Role)
		}
		last = roleOrder[it.Role]
	}
	if res.Items[0].Role != RoleCertificate || res.Items[0].Namespace != "istio-system" {
		t.Fatalf("first item = %s %s/%s", res.Items[0].Role, res.Items[0].Namespace, res.Items[0].Name)
	}
}

func TestCollectSkipsWhatIsAbsentOrForbiddenAndStillSucceeds(t *testing.T) {
	r := &fakeRunner{t: t, fail: map[string]error{
		"gateways.gateway.networking.k8s.io":    kubectlSays(`error: the server doesn't have a resource type "gateways"`),
		"peerauthentications.security.istio.io": kubectlSays(`Error from server (Forbidden): peerauthentications.security.istio.io is forbidden: User "auditor" cannot list resource "peerauthentications" in API group "security.istio.io" at the cluster scope`),
	}}
	res, err := Collect(context.Background(), r, Options{})
	if err != nil {
		t.Fatalf("an absent API failed the whole run: %v", err)
	}
	want := map[string]string{
		"gateways.gateway.networking.k8s.io":    "API not installed",
		"peerauthentications.security.istio.io": "forbidden",
	}
	if len(res.Skipped) != len(want) {
		t.Fatalf("skipped = %+v", res.Skipped)
	}
	for _, s := range res.Skipped {
		if want[s.Resource] != s.Reason {
			t.Fatalf("%s skipped for %q, want %q", s.Resource, s.Reason, want[s.Resource])
		}
	}
	if len(res.Inspected) != 4 {
		t.Fatalf("inspected %d resources, want 4", len(res.Inspected))
	}
}

// A cluster we cannot reach is not "a cluster with nothing in it".
func TestCollectStopsWhenTheClusterCannotBeReached(t *testing.T) {
	r := &fakeRunner{t: t, fail: map[string]error{
		"certificates.cert-manager.io": kubectlSays("Unable to connect to the server: dial tcp 10.0.0.1:6443: i/o timeout"),
	}}
	if _, err := Collect(context.Background(), r, Options{}); err == nil || !strings.Contains(err.Error(), "Unable to connect") {
		t.Fatalf("err = %v, want the connection failure", err)
	}
}

func TestCollectFailsWhenNothingAtAllCouldBeRead(t *testing.T) {
	fail := map[string]error{}
	for resource := range fixtureFor {
		fail[resource] = kubectlSays("Error from server (Forbidden): forbidden")
	}
	if _, err := Collect(context.Background(), &fakeRunner{t: t, fail: fail}, Options{}); err == nil {
		t.Fatal("six refusals out of six printed an empty inventory instead of an error")
	}
}

// The promise the whole command rests on: a TLS Secret holds the private key
// next to the certificate, so no call may ever name one.
func TestCollectNeverAsksForASecret(t *testing.T) {
	r := &fakeRunner{t: t}
	if _, err := Collect(context.Background(), r, Options{}); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != len(sources) {
		t.Fatalf("%d calls for %d sources", len(r.calls), len(sources))
	}
	for _, args := range append(r.calls, Commands(Options{Namespace: "shop"})...) {
		if strings.Contains(strings.ToLower(strings.Join(args, " ")), "secret") {
			t.Fatalf("a kubectl call names a Secret: %v", args)
		}
		if args[0] != "get" {
			t.Fatalf("a kubectl call is not a read: %v", args)
		}
	}
}

func TestCollectScopesToANamespaceWhenAsked(t *testing.T) {
	all, one := &fakeRunner{t: t}, &fakeRunner{t: t}
	if _, err := Collect(context.Background(), all, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Collect(context.Background(), one, Options{Namespace: "shop"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(all.calls[0], " "); !strings.HasSuffix(got, "--all-namespaces") {
		t.Fatalf("default call = %q", got)
	}
	if got := strings.Join(one.calls[0], " "); !strings.HasSuffix(got, "--namespace shop") {
		t.Fatalf("scoped call = %q", got)
	}
}
