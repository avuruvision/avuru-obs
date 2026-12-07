package cryptoinv

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var testOpts = Options{MeshRootNamespace: DefaultMeshRootNamespace}

func find(t *testing.T, items []Item, ns, name string) Item {
	t.Helper()
	for _, it := range items {
		if it.Namespace == ns && it.Name == name {
			return it
		}
	}
	t.Fatalf("no item %s/%s in %+v", ns, name, items)
	return Item{}
}

func TestParseCertificatesReadsDeclaredKeyIssuerAndExpiry(t *testing.T) {
	items, n, err := parseCertificates(fixture(t, "certificates.json"), testOpts)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 || len(items) != 3 {
		t.Fatalf("objects=%d items=%d, want 3 and 3", n, len(items))
	}
	shop := find(t, items, "shop", "shop-tls")
	want := Item{Role: RoleCertificate, Kind: "Certificate", Namespace: "shop", Name: "shop-tls",
		Hosts: []string{"shop.example.com"}, KeyAlgorithm: "RSA", KeySize: 2048,
		Issuer: "ClusterIssuer/letsencrypt-prod", NotAfter: "2027-02-11T09:00:00Z",
		DeclaredBy: "Certificate shop/shop-tls", secretNS: "shop", secretName: "shop-tls"}
	if !reflect.DeepEqual(shop, want) {
		t.Fatalf("shop-tls:\n got %+v\nwant %+v", shop, want)
	}
	edge := find(t, items, "istio-system", "edge-cert")
	if edge.KeyAlgorithm != "ECDSA" || edge.KeySize != 384 {
		t.Fatalf("edge-cert key = %s %d, want ECDSA 384", edge.KeyAlgorithm, edge.KeySize)
	}
}

// A Certificate that sets no privateKey gets cert-manager's defaults. The line
// must say that the values are defaults: nobody wrote "RSA 2048" down.
func TestParseCertificatesSaysWhenTheKeyIsADefault(t *testing.T) {
	items, _, err := parseCertificates(fixture(t, "certificates.json"), testOpts)
	if err != nil {
		t.Fatal(err)
	}
	api := find(t, items, "payments", "api-cert")
	if api.KeyAlgorithm != "RSA" || api.KeySize != 2048 {
		t.Fatalf("default key = %s %d, want RSA 2048", api.KeyAlgorithm, api.KeySize)
	}
	if api.Note == "" {
		t.Fatal("a defaulted key carries no note saying it is a default")
	}
	if api.Issuer != "Issuer/internal-ca" {
		t.Fatalf("issuer = %q, want the default kind Issuer", api.Issuer)
	}
	if api.NotAfter != "" {
		t.Fatalf("not_after = %q for a Certificate with no status", api.NotAfter)
	}
	if !reflect.DeepEqual(api.Hosts, []string{"api.payments.svc"}) {
		t.Fatalf("hosts = %v: the common name must not be listed twice", api.Hosts)
	}
}

func TestParseIngressesSplitsTLSFromPlaintextHosts(t *testing.T) {
	items, n, err := parseIngresses(fixture(t, "ingresses.json"), testOpts)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("objects = %d, want 3", n)
	}
	var tlsShop, plainShop, wiki Item
	for _, it := range items {
		switch {
		case it.Namespace == "shop" && it.Role == RoleTLSEndpoint:
			tlsShop = it
		case it.Namespace == "shop" && it.Role == RolePlaintextEndpoint:
			plainShop = it
		case it.Namespace == "tools":
			wiki = it
		}
	}
	if !reflect.DeepEqual(tlsShop.Hosts, []string{"shop.example.com"}) || tlsShop.secretName != "shop-tls" || tlsShop.secretNS != "shop" {
		t.Fatalf("shop TLS endpoint: %+v", tlsShop)
	}
	if tlsShop.KeyAlgorithm != NotDeclared {
		t.Fatalf("before the join an endpoint's key is %q, want %q", tlsShop.KeyAlgorithm, NotDeclared)
	}
	// legacy.example.com has a rule and no TLS block covering it.
	if !reflect.DeepEqual(plainShop.Hosts, []string{"legacy.example.com"}) {
		t.Fatalf("shop plaintext hosts = %v, want only legacy.example.com", plainShop.Hosts)
	}
	if wiki.Role != RolePlaintextEndpoint || !reflect.DeepEqual(wiki.Hosts, []string{"wiki.internal"}) || wiki.Note == "" {
		t.Fatalf("wiki: %+v", wiki)
	}
}

func TestParseGatewaysReadsEachListener(t *testing.T) {
	items, n, err := parseGateways(fixture(t, "gateways.json"), testOpts)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || len(items) != 2 {
		t.Fatalf("objects=%d items=%d, want 1 object and 2 lines (TCP is not an HTTP or TLS entry point)", n, len(items))
	}
	https := find(t, items, "edge", "public-gw/https")
	if https.Role != RoleTLSEndpoint || https.TLSMode != "Terminate" || https.secretName != "wildcard-tls" || https.secretNS != "edge" ||
		!reflect.DeepEqual(https.Hosts, []string{"*.example.com"}) {
		t.Fatalf("https listener: %+v", https)
	}
	http := find(t, items, "edge", "public-gw/http")
	if http.Role != RolePlaintextEndpoint || !reflect.DeepEqual(http.Hosts, []string{"*"}) {
		t.Fatalf("http listener: %+v", http)
	}
}

func TestParseIstioGatewaysReadsDeclaredVersionAndCiphers(t *testing.T) {
	items, _, err := parseIstioGateways(fixture(t, "istio-gateways.json"), testOpts)
	if err != nil {
		t.Fatal(err)
	}
	tls := find(t, items, "edge", "istio-ingress:443")
	if tls.Role != RoleTLSEndpoint || tls.MinTLSVersion != "TLS 1.2" || tls.TLSMode != "SIMPLE" ||
		tls.secretName != "edge-credential" || len(tls.CipherSuites) != 2 {
		t.Fatalf("443 server: %+v", tls)
	}
	plain := find(t, items, "edge", "istio-ingress:80")
	if plain.Role != RolePlaintextEndpoint || plain.Note == "" {
		t.Fatalf("80 server must be a plaintext line that mentions the redirect: %+v", plain)
	}
}

func TestParsePeerAuthenticationsNamesTheScope(t *testing.T) {
	items, _, err := parsePeerAuthentications(fixture(t, "peerauthentications.json"), testOpts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ ns, name, mode, scope string }{
		{"istio-system", "default", "STRICT", "mesh-wide"},
		{"payments", "default", "PERMISSIVE", "namespace"},
		{"payments", "legacy", "DISABLE", "workload"},
		{"shop", "inherit", "UNSET", "namespace"},
	} {
		it := find(t, items, tc.ns, tc.name)
		if it.Role != RoleMTLSPolicy || it.TLSMode != tc.mode || it.Note != "scope: "+tc.scope {
			t.Fatalf("%s/%s: mode=%q note=%q, want %s and scope %s", tc.ns, tc.name, it.TLSMode, it.Note, tc.mode, tc.scope)
		}
	}
}

func TestParseDestinationRulesKeepsOnlyThoseThatDeclareTLS(t *testing.T) {
	items, n, err := parseDestinationRules(fixture(t, "destinationrules.json"), testOpts)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(items) != 1 {
		t.Fatalf("objects=%d items=%d, want 2 read and 1 kept", n, len(items))
	}
	it := items[0]
	if it.Role != RoleClientTLSPolicy || it.TLSMode != "ISTIO_MUTUAL" || !reflect.DeepEqual(it.Hosts, []string{"ledger.payments.svc.cluster.local"}) {
		t.Fatalf("ledger: %+v", it)
	}
}

func TestParseRejectsWhatIsNotAList(t *testing.T) {
	if _, _, err := parseCertificates([]byte("not json"), testOpts); err == nil {
		t.Fatal("garbage parsed without an error")
	}
}
