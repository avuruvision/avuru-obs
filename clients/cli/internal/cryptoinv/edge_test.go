package cryptoinv

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Cases the shared fixtures do not carry. They stay inline so the golden files
// keep describing one small, readable cluster.

func TestParseCertificatesNotesACertificateThatIsNotReady(t *testing.T) {
	raw := []byte(`{"items":[
	 {"metadata":{"namespace":"shop","name":"pending"},
	  "spec":{"secretName":"pending-tls","dnsNames":["new.example.com"],"issuerRef":{"name":"ca","kind":"ClusterIssuer"},"privateKey":{"algorithm":"ECDSA","size":256}},
	  "status":{"conditions":[{"type":"Issuing","status":"True","reason":"DoesNotExist"},{"type":"Ready","status":"False","reason":"DoesNotExist"}]}},
	 {"metadata":{"namespace":"shop","name":"issued"},
	  "spec":{"secretName":"issued-tls","dnsNames":["ok.example.com"],"issuerRef":{"name":"ca","kind":"ClusterIssuer"},"privateKey":{"algorithm":"ECDSA","size":256}},
	  "status":{"notAfter":"2027-03-01T00:00:00Z","conditions":[{"type":"Ready","status":"True","reason":"Ready"}]}},
	 {"metadata":{"namespace":"shop","name":"pending-default-key"},
	  "spec":{"secretName":"p2-tls","dnsNames":["p2.example.com"],"issuerRef":{"name":"ca"}},
	  "status":{"conditions":[{"type":"Ready","status":"False","reason":"Pending"}]}}
	]}`)
	items, _, err := parseCertificates(raw, testOpts)
	if err != nil {
		t.Fatal(err)
	}
	// The declared key of a Certificate that was never issued may not be the
	// key an endpoint serves, so the line has to say it.
	if got, want := find(t, items, "shop", "pending").Note, "not Ready according to cert-manager (DoesNotExist)"; got != want {
		t.Fatalf("pending note = %q, want %q", got, want)
	}
	if got := find(t, items, "shop", "issued").Note; got != "" {
		t.Fatalf("a Ready certificate carries the note %q", got)
	}
	both := find(t, items, "shop", "pending-default-key").Note
	if !strings.Contains(both, defaultedKeyNote) || !strings.Contains(both, "not Ready according to cert-manager (Pending)") {
		t.Fatalf("a defaulted key on a pending certificate must keep both notes, got %q", both)
	}
}

func TestParseIngressesNotesATLSBlockThatNamesNoSecret(t *testing.T) {
	raw := []byte(`{"items":[{"metadata":{"namespace":"edge","name":"bare"},
	  "spec":{"tls":[{"hosts":["bare.example.com"]}],"rules":[{"host":"bare.example.com"}]}}]}`)
	items, _, err := parseIngresses(raw, testOpts)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Role != RoleTLSEndpoint || items[0].Note != defaultCertTLSNote || items[0].secretName != "" {
		t.Fatalf("items = %+v", items)
	}
}

func TestParseGatewaysReadsPassthroughAndACertificateInAnotherNamespace(t *testing.T) {
	raw := []byte(`{"items":[{"metadata":{"namespace":"edge","name":"gw"},"spec":{"listeners":[
	  {"name":"through","hostname":"db.example.com","protocol":"TLS","tls":{"mode":"Passthrough"}},
	  {"name":"shared","hostname":"app.example.com","protocol":"HTTPS","tls":{"certificateRefs":[{"name":"wild-tls","namespace":"certs"}]}}]}}]}`)
	items, _, err := parseGateways(raw, testOpts)
	if err != nil {
		t.Fatal(err)
	}
	through := find(t, items, "edge", "gw/through")
	if through.TLSMode != "Passthrough" || !strings.Contains(through.Note, "passed through") {
		t.Fatalf("passthrough listener: %+v", through)
	}
	shared := find(t, items, "edge", "gw/shared")
	if shared.TLSMode != "Terminate" || shared.secretNS != "certs" || shared.secretName != "wild-tls" {
		t.Fatalf("a listener with no mode terminates, and its reference keeps its namespace: %+v", shared)
	}
}

func TestParseIstioGatewaysNotesAMaximumVersionAndPassthrough(t *testing.T) {
	raw := []byte(`{"items":[{"metadata":{"namespace":"edge","name":"gw"},"spec":{"servers":[
	  {"hosts":["old.example.com"],"port":{"number":443,"protocol":"HTTPS"},
	   "tls":{"mode":"SIMPLE","credentialName":"old","minProtocolVersion":"TLSV1_0","maxProtocolVersion":"TLSV1_2"}},
	  {"hosts":["db.example.com"],"port":{"number":8443,"protocol":"TLS"},"tls":{"mode":"PASSTHROUGH"}},
	  {"hosts":["auto.example.com"],"port":{"number":9443,"protocol":"HTTPS"},"tls":{"mode":"MUTUAL","credentialName":"m","minProtocolVersion":"TLS_AUTO"}},
	  {"hosts":["tcp.example.com"],"port":{"number":9000,"protocol":"TCP"}}]}}]}`)
	items, _, err := parseIstioGateways(raw, testOpts)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("%d lines, want 3: a TCP server is neither a TLS nor an HTTP entry point", len(items))
	}
	old := find(t, items, "edge", "gw:443")
	if old.MinTLSVersion != "TLS 1.0" || old.Note != "maximum TLS 1.2" {
		t.Fatalf("443: min=%q note=%q", old.MinTLSVersion, old.Note)
	}
	if through := find(t, items, "edge", "gw:8443"); !strings.Contains(through.Note, "passed through") {
		t.Fatalf("8443: %+v", through)
	}
	// TLS_AUTO is Istio's "nothing declared": it must not be printed as a version.
	if auto := find(t, items, "edge", "gw:9443"); auto.MinTLSVersion != "" || auto.TLSMode != "MUTUAL" {
		t.Fatalf("9443: %+v", auto)
	}
}

// The reference names a namespace, so the join follows it there and nowhere
// else: a Secret of the same name in the endpoint's own namespace is another
// Secret.
func TestJoinFollowsACertificateReferenceIntoAnotherNamespace(t *testing.T) {
	items := []Item{
		{Role: RoleCertificate, Namespace: "certs", Name: "wild", KeyAlgorithm: "ECDSA", KeySize: 256,
			Issuer: "ClusterIssuer/ca", NotAfter: "2027-05-01T00:00:00Z", secretNS: "certs", secretName: "wild-tls"},
		{Role: RoleTLSEndpoint, Namespace: "edge", Name: "gw/shared", KeyAlgorithm: NotDeclared, secretNS: "certs", secretName: "wild-tls"},
		{Role: RoleTLSEndpoint, Namespace: "edge", Name: "gw/local", KeyAlgorithm: NotDeclared, secretNS: "edge", secretName: "wild-tls"},
	}
	joinCertificates(items, DefaultMeshRootNamespace)
	if got := items[1]; got.KeyAlgorithm != "ECDSA" || got.KeySize != 256 || got.Issuer != "ClusterIssuer/ca" || got.certRef != "certs/wild" {
		t.Fatalf("cross-namespace reference not joined: %+v", got)
	}
	if got := items[2]; got.KeyAlgorithm != NotDeclared || got.certRef != "" {
		t.Fatalf("an endpoint took a certificate from a namespace it does not reference: %+v", got)
	}
}

// A missing kubectl is a failure of the run, with a message that says what to
// do. It must never be read as "this API is not installed".
func TestKubectlMissingStopsTheRunAndSaysHowToFixIt(t *testing.T) {
	k := Kubectl{Path: filepath.Join(t.TempDir(), "kubectl")}
	_, err := k.Run(context.Background(), "get", "ingresses.networking.k8s.io")
	if err == nil || !strings.Contains(err.Error(), "Install kubectl or pass --kubectl") {
		t.Fatalf("err = %v", err)
	}
	if _, skip := skipReason(err); skip {
		t.Fatal("a missing kubectl was classified as a resource to skip")
	}
	if _, err := Collect(context.Background(), k, Options{}); err == nil {
		t.Fatal("Collect returned an inventory without kubectl")
	}
}

func TestCommandLineShowsTheContextBeforeTheVerb(t *testing.T) {
	got := Kubectl{Context: "staging"}.CommandLine("get", "ingresses.networking.k8s.io", "-o", "json")
	if want := "kubectl --context staging get ingresses.networking.k8s.io -o json"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if args := (Kubectl{}).full([]string{"get", "x"}); !reflect.DeepEqual(args, []string{"get", "x"}) {
		t.Fatalf("no context must add no flag, got %v", args)
	}
}
