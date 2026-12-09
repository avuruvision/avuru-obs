package cryptoinv

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var cbomMeta = CBOMMeta{ToolVersion: "test", Now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}

// inventory is the fixture cluster with one API missing, so every format has
// to show a skip as well as the items.
func inventory(t *testing.T) Result {
	t.Helper()
	r := &fakeRunner{t: t, fail: map[string]error{
		"gateways.gateway.networking.k8s.io": kubectlSays(`error: the server doesn't have a resource type "gateways"`),
	}}
	res, err := Collect(context.Background(), r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func render(t *testing.T, format string, res Result) []byte {
	t.Helper()
	var buf bytes.Buffer
	var err error
	switch format {
	case "table":
		err = RenderTable(&buf, res)
	case "csv":
		err = RenderCSV(&buf, res)
	case "json":
		err = RenderJSON(&buf, res)
	case "cyclonedx":
		err = RenderCBOM(&buf, res, cbomMeta)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The golden files are what the docs page shows and what CI validates against
// the CycloneDX schema. Run `go test ./internal/cryptoinv -update` to rewrite
// them, then READ the diff.
func TestRenderMatchesGolden(t *testing.T) {
	res := inventory(t)
	for format, file := range map[string]string{
		"table": "golden.txt", "csv": "golden.csv", "json": "golden.json", "cyclonedx": "golden.cdx.json",
	} {
		got := render(t, format, res)
		path := filepath.Join("testdata", file)
		if *update {
			if err := os.WriteFile(path, got, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v (run with -update to create it)", format, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s output differs from %s:\n%s", format, path, got)
		}
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	for _, format := range []string{"table", "csv", "json", "cyclonedx"} {
		if a, b := render(t, format, inventory(t)), render(t, format, inventory(t)); !bytes.Equal(a, b) {
			t.Errorf("%s: two runs over the same cluster state differ", format)
		}
	}
}

// The footer is the command's honesty about its own reach. It prints on every
// run, including an empty one.
func TestTableAlwaysSaysWhatItDidNotInspect(t *testing.T) {
	for name, res := range map[string]Result{"full": inventory(t), "empty": {Inspected: []Count{{"ingresses.networking.k8s.io", 0}}}} {
		// The footer is wrapped for an 80-column terminal, so compare on words.
		out := strings.Join(strings.Fields(string(render(t, "table", res))), " ")
		for _, want := range []string{"Not inspected by this command", "Secrets", "SSH", "IPsec", "It is not an assessment."} {
			if !strings.Contains(out, want) {
				t.Errorf("%s table lacks %q:\n%s", name, want, out)
			}
		}
	}
	out := string(render(t, "table", inventory(t)))
	if !strings.Contains(out, "gateways.gateway.networking.k8s.io (API not installed)") {
		t.Errorf("the skipped API is not named in the footer:\n%s", out)
	}
	if !strings.Contains(out, NotDeclared) {
		t.Errorf("an undeclared key must be shown as a value, not a blank:\n%s", out)
	}
}

func TestCSVHasOneRowPerItemUnderAFixedHeader(t *testing.T) {
	res := inventory(t)
	rows, err := csv.NewReader(bytes.NewReader(render(t, "csv", res))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rows[0], ","); got != "role,kind,namespace,name,hosts,key_algorithm,key_size,issuer,not_after,min_tls_version,cipher_suites,tls_mode,declared_by,note" {
		t.Fatalf("header = %s", got)
	}
	if len(rows)-1 != len(res.Items) {
		t.Fatalf("%d rows for %d items", len(rows)-1, len(res.Items))
	}
}

func TestJSONCarriesItemsSkipsAndLimits(t *testing.T) {
	var doc struct {
		Items        []Item    `json:"items"`
		Skipped      []Skipped `json:"skipped"`
		NotInspected []string  `json:"not_inspected"`
	}
	res := inventory(t)
	if err := json.Unmarshal(render(t, "json", res), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Items) != len(res.Items) || len(doc.Skipped) != 1 || len(doc.NotInspected) != len(NotInspected) {
		t.Fatalf("items=%d skipped=%d not_inspected=%d", len(doc.Items), len(doc.Skipped), len(doc.NotInspected))
	}
}

// Structural checks on the CBOM; CI validates the golden file against the
// published CycloneDX 1.6 schema as well.
func TestCBOMIsAWellFormedCycloneDXDocument(t *testing.T) {
	var bom struct {
		BomFormat    string `json:"bomFormat"`
		SpecVersion  string `json:"specVersion"`
		SerialNumber string `json:"serialNumber"`
		Components   []struct {
			Type             string `json:"type"`
			BomRef           string `json:"bom-ref"`
			Name             string `json:"name"`
			CryptoProperties struct {
				AssetType string `json:"assetType"`
			} `json:"cryptoProperties"`
		} `json:"components"`
		Dependencies []struct {
			Ref       string   `json:"ref"`
			DependsOn []string `json:"dependsOn"`
		} `json:"dependencies"`
		Properties []struct{ Name, Value string } `json:"properties"`
	}
	res := inventory(t)
	if err := json.Unmarshal(render(t, "cyclonedx", res), &bom); err != nil {
		t.Fatal(err)
	}
	if bom.BomFormat != "CycloneDX" || bom.SpecVersion != "1.6" {
		t.Fatalf("format %q version %q", bom.BomFormat, bom.SpecVersion)
	}
	if !regexp.MustCompile(`^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`).MatchString(bom.SerialNumber) {
		t.Fatalf("serialNumber %q does not match the schema's pattern", bom.SerialNumber)
	}
	refs := map[string]bool{}
	kinds := map[string]int{}
	for _, c := range bom.Components {
		if c.Type != "cryptographic-asset" || c.Name == "" || c.BomRef == "" {
			t.Fatalf("component %+v", c)
		}
		if refs[c.BomRef] {
			t.Fatalf("duplicate bom-ref %s", c.BomRef)
		}
		refs[c.BomRef] = true
		kinds[c.CryptoProperties.AssetType]++
	}
	// 3 certificates; RSA-2048, ECDSA-384 as algorithms; every TLS endpoint and
	// mesh policy as a protocol.
	if kinds["certificate"] != 3 || kinds["algorithm"] != 2 || kinds["protocol"] == 0 {
		t.Fatalf("asset types = %v", kinds)
	}
	for _, d := range bom.Dependencies {
		if !refs[d.Ref] {
			t.Fatalf("dependency from unknown ref %s", d.Ref)
		}
		for _, on := range d.DependsOn {
			if !refs[on] {
				t.Fatalf("%s depends on unknown ref %s", d.Ref, on)
			}
		}
	}
	// Plaintext entry points are an absence of cryptography: they cannot be
	// components, and they must not be dropped.
	plain := 0
	for _, it := range res.Items {
		if it.Role == RolePlaintextEndpoint {
			plain++
		}
	}
	got := 0
	for _, p := range bom.Properties {
		if p.Name == "avuruobs:plaintext-endpoint" {
			got++
		}
	}
	if plain == 0 || got != plain {
		t.Fatalf("%d plaintext endpoints in the inventory, %d in the CBOM", plain, got)
	}
}
