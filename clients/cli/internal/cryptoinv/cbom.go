package cryptoinv

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CBOMMeta is what the CBOM says about how it was made. Now is injected so the
// rest of the document is a pure function of the cluster state.
type CBOMMeta struct {
	ToolVersion string
	Now         time.Time
}

type cdxProperty struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type cdxCrypto struct {
	AssetType   string          `json:"assetType"`
	Algorithm   *cdxAlgorithm   `json:"algorithmProperties,omitempty"`
	Certificate *cdxCertificate `json:"certificateProperties,omitempty"`
	Protocol    *cdxProtocol    `json:"protocolProperties,omitempty"`
}

type cdxAlgorithm struct {
	Primitive              string `json:"primitive"`
	ParameterSetIdentifier string `json:"parameterSetIdentifier,omitempty"`
	Curve                  string `json:"curve,omitempty"`
}

type cdxCertificate struct {
	SubjectName       string `json:"subjectName,omitempty"`
	IssuerName        string `json:"issuerName,omitempty"`
	NotValidAfter     string `json:"notValidAfter,omitempty"`
	CertificateFormat string `json:"certificateFormat"`
}

type cdxCipherSuite struct {
	Name string `json:"name"`
}

type cdxProtocol struct {
	Type         string           `json:"type"`
	Version      string           `json:"version,omitempty"`
	CipherSuites []cdxCipherSuite `json:"cipherSuites,omitempty"`
}

type cdxComponent struct {
	Type       string        `json:"type"`
	BomRef     string        `json:"bom-ref"`
	Name       string        `json:"name"`
	Version    string        `json:"version,omitempty"`
	Crypto     *cdxCrypto    `json:"cryptoProperties,omitempty"`
	Properties []cdxProperty `json:"properties,omitempty"`
}

type cdxDependency struct {
	Ref       string   `json:"ref"`
	DependsOn []string `json:"dependsOn,omitempty"`
}

type cdxBody struct {
	Components   []cdxComponent  `json:"components"`
	Dependencies []cdxDependency `json:"dependencies"`
	Properties   []cdxProperty   `json:"properties"`
}

// RenderCBOM writes the inventory as a CycloneDX 1.6 cryptography bill of
// materials. Certificates, their key algorithms and the declared TLS
// configurations are cryptographic-asset components; an endpoint depends on
// its certificate, a certificate on its algorithm. A plaintext entry point is
// the absence of an asset, so it travels as a document property instead of
// being dropped.
func RenderCBOM(w io.Writer, res Result, meta CBOMMeta) error {
	body := cbomBody(res)
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	doc := struct {
		BomFormat    string `json:"bomFormat"`
		SpecVersion  string `json:"specVersion"`
		SerialNumber string `json:"serialNumber"`
		Version      int    `json:"version"`
		Metadata     struct {
			Timestamp string `json:"timestamp"`
			Tools     struct {
				Components []cdxComponent `json:"components"`
			} `json:"tools"`
		} `json:"metadata"`
		cdxBody
	}{BomFormat: "CycloneDX", SpecVersion: "1.6", SerialNumber: serialFor(raw), Version: 1, cdxBody: body}
	doc.Metadata.Timestamp = meta.Now.UTC().Format(time.RFC3339)
	doc.Metadata.Tools.Components = []cdxComponent{{Type: "application", BomRef: "tool/avuruobs", Name: "avuruobs", Version: meta.ToolVersion}}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

// serialFor derives the serial number from the content, so the same cluster
// state gives the same document. Formatted as a UUID because the schema asks.
func serialFor(content []byte) string {
	sum := sha256.Sum256(content)
	h := []byte(hex.EncodeToString(sum[:16]))
	h[12], h[16] = '5', '8'
	s := string(h)
	return "urn:uuid:" + s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
}

func cbomBody(res Result) cdxBody {
	body := cdxBody{Components: []cdxComponent{}, Dependencies: []cdxDependency{}, Properties: []cdxProperty{}}
	deps := map[string][]string{}
	algorithms := map[string]bool{}
	seen := map[string]int{}
	add := func(c cdxComponent, dependsOn ...string) {
		body.Components = append(body.Components, c)
		deps[c.BomRef] = append(deps[c.BomRef], dependsOn...)
	}
	uniqueRef := func(base string) string {
		seen[base]++
		if seen[base] == 1 {
			return base
		}
		return base + "#" + strconv.Itoa(seen[base])
	}
	for _, it := range res.Items {
		where := it.Namespace + "/" + it.Name
		switch it.Role {
		case RoleCertificate:
			algRef, alg := algorithmComponent(it)
			if !algorithms[algRef] {
				algorithms[algRef] = true
				add(alg)
			}
			cert := &cdxCertificate{IssuerName: it.Issuer, NotValidAfter: it.NotAfter, CertificateFormat: "X.509"}
			if len(it.Hosts) > 0 {
				cert.SubjectName = "CN=" + it.Hosts[0]
			}
			add(cdxComponent{Type: "cryptographic-asset", BomRef: "certificate/" + where, Name: it.Name,
				Crypto: &cdxCrypto{AssetType: "certificate", Certificate: cert}, Properties: itemProperties(it)}, algRef)
		case RoleTLSEndpoint, RoleMTLSPolicy, RoleClientTLSPolicy:
			proto := &cdxProtocol{Type: "tls", Version: strings.TrimPrefix(it.MinTLSVersion, "TLS ")}
			for _, cs := range it.CipherSuites {
				proto.CipherSuites = append(proto.CipherSuites, cdxCipherSuite{Name: cs})
			}
			c := cdxComponent{Type: "cryptographic-asset", BomRef: uniqueRef(it.Role + "/" + it.Kind + "/" + where),
				Name: protocolName(it), Crypto: &cdxCrypto{AssetType: "protocol", Protocol: proto}, Properties: itemProperties(it)}
			if it.certRef != "" {
				add(c, "certificate/"+it.certRef)
			} else {
				add(c)
			}
		case RolePlaintextEndpoint:
			body.Properties = append(body.Properties, cdxProperty{"avuruobs:plaintext-endpoint",
				it.DeclaredBy + ": " + strings.Join(it.Hosts, " ")})
		}
	}
	for _, s := range res.Skipped {
		body.Properties = append(body.Properties, cdxProperty{"avuruobs:skipped", s.Resource + " (" + s.Reason + ")"})
	}
	for _, n := range NotInspected {
		body.Properties = append(body.Properties, cdxProperty{"avuruobs:not-inspected", n})
	}
	for _, c := range body.Components {
		on := deps[c.BomRef]
		sort.Strings(on)
		body.Dependencies = append(body.Dependencies, cdxDependency{Ref: c.BomRef, DependsOn: on})
	}
	return body
}

// algorithmComponent describes a certificate's key algorithm. CycloneDX wants
// a primitive: RSA is filed as public-key encryption, ECDSA and Ed25519 as
// signature schemes, anything else as unknown — never guessed.
func algorithmComponent(it Item) (string, cdxComponent) {
	name := it.KeyAlgorithm
	props := &cdxAlgorithm{Primitive: "unknown"}
	if it.KeySize > 0 {
		name += "-" + strconv.Itoa(it.KeySize)
		props.ParameterSetIdentifier = strconv.Itoa(it.KeySize)
	}
	switch it.KeyAlgorithm {
	case "RSA":
		props.Primitive = "pke"
	case "ECDSA":
		props.Primitive = "signature"
		if it.KeySize > 0 {
			props.Curve = "P-" + strconv.Itoa(it.KeySize)
		}
	case "Ed25519":
		props.Primitive = "signature"
		props.Curve = "Ed25519"
	}
	ref := "algorithm/" + name
	return ref, cdxComponent{Type: "cryptographic-asset", BomRef: ref, Name: name,
		Crypto: &cdxCrypto{AssetType: "algorithm", Algorithm: props}}
}

func protocolName(it Item) string {
	where := it.Namespace + "/" + it.Name
	switch it.Role {
	case RoleMTLSPolicy:
		return "Mutual TLS policy " + where
	case RoleClientTLSPolicy:
		return "Client TLS policy " + where
	}
	return "TLS endpoint " + where
}

// itemProperties carries the fields CycloneDX has no slot for, under the
// avuruobs: namespace, in a fixed order.
func itemProperties(it Item) []cdxProperty {
	var out []cdxProperty
	put := func(name, value string) {
		if value != "" {
			out = append(out, cdxProperty{"avuruobs:" + name, value})
		}
	}
	put("role", it.Role)
	put("namespace", it.Namespace)
	put("hosts", strings.Join(it.Hosts, " "))
	if it.Role == RoleTLSEndpoint {
		put("key-algorithm", strings.TrimSpace(it.KeyAlgorithm+" "+sizeOrEmpty(it.KeySize)))
		if it.MinTLSVersion == "" {
			put("min-tls-version", "not declared")
		}
	}
	put("tls-mode", it.TLSMode)
	put("declared-by", it.DeclaredBy)
	put("note", it.Note)
	return out
}

func sizeOrEmpty(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}
