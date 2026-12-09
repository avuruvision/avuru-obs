package cryptoinv

import (
	"encoding/json"
	"fmt"
	"strings"
)

type objectMeta struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type list[T any] struct {
	Items []T `json:"items"`
}

func decode[T any](raw []byte) ([]T, error) {
	var l list[T]
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, fmt.Errorf("kubectl did not return a JSON list: %w", err)
	}
	return l.Items, nil
}

type certificate struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		SecretName string   `json:"secretName"`
		CommonName string   `json:"commonName"`
		DNSNames   []string `json:"dnsNames"`
		IssuerRef  struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"issuerRef"`
		PrivateKey *struct {
			Algorithm string `json:"algorithm"`
			Size      int    `json:"size"`
		} `json:"privateKey"`
	} `json:"spec"`
	Status struct {
		NotAfter   string `json:"notAfter"`
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"conditions"`
	} `json:"status"`
}

const defaultedKeyNote = "key algorithm or size not set on the Certificate: cert-manager's default"

// parseCertificates reads cert-manager Certificates. What a Certificate does
// not set, cert-manager defaults (RSA, 2048 bits; 256 bits for ECDSA), and the
// line says so: nobody wrote those values down. A Certificate that cert-manager
// reports as not Ready is noted too: its declared key may not be the one served.
func parseCertificates(raw []byte, _ Options) ([]Item, int, error) {
	certs, err := decode[certificate](raw)
	if err != nil {
		return nil, 0, err
	}
	items := make([]Item, 0, len(certs))
	for _, c := range certs {
		it := Item{
			Role: RoleCertificate, Kind: "Certificate",
			Namespace: c.Metadata.Namespace, Name: c.Metadata.Name,
			Hosts:      hostsOf(c.Spec.DNSNames, c.Spec.CommonName),
			NotAfter:   c.Status.NotAfter,
			DeclaredBy: "Certificate " + c.Metadata.Namespace + "/" + c.Metadata.Name,
			secretNS:   c.Metadata.Namespace, secretName: c.Spec.SecretName,
		}
		if c.Spec.IssuerRef.Name != "" {
			kind := c.Spec.IssuerRef.Kind
			if kind == "" {
				kind = "Issuer"
			}
			it.Issuer = kind + "/" + c.Spec.IssuerRef.Name
		}
		alg, size := "", 0
		if c.Spec.PrivateKey != nil {
			alg, size = c.Spec.PrivateKey.Algorithm, c.Spec.PrivateKey.Size
		}
		defaulted := false
		if alg == "" {
			alg, defaulted = "RSA", true
		}
		if size == 0 {
			switch alg {
			case "RSA":
				size, defaulted = 2048, true
			case "ECDSA":
				size, defaulted = 256, true
			}
		}
		it.KeyAlgorithm, it.KeySize = alg, size
		var notes []string
		if defaulted {
			notes = append(notes, defaultedKeyNote)
		}
		for _, cond := range c.Status.Conditions {
			if cond.Type == "Ready" && cond.Status != "True" {
				note := "not Ready according to cert-manager"
				if cond.Reason != "" {
					note += " (" + cond.Reason + ")"
				}
				notes = append(notes, note)
			}
		}
		it.Note = strings.Join(notes, "; ")
		items = append(items, it)
	}
	return items, len(certs), nil
}

func hostsOf(dnsNames []string, commonName string) []string {
	hosts := append([]string{}, dnsNames...)
	if commonName == "" {
		return hosts
	}
	for _, h := range hosts {
		if h == commonName {
			return hosts
		}
	}
	return append(hosts, commonName)
}

type ingress struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		TLS []struct {
			Hosts      []string `json:"hosts"`
			SecretName string   `json:"secretName"`
		} `json:"tls"`
		Rules []struct {
			Host string `json:"host"`
		} `json:"rules"`
	} `json:"spec"`
}

const (
	noTLSBlockNote     = "no TLS declared here; the controller may still serve its own default certificate"
	defaultCertTLSNote = "TLS block names no Secret: the controller's default certificate is served"
)

// parseIngresses emits one TLS line per spec.tls entry, and one plaintext line
// for the rule hosts no TLS entry covers.
func parseIngresses(raw []byte, _ Options) ([]Item, int, error) {
	ings, err := decode[ingress](raw)
	if err != nil {
		return nil, 0, err
	}
	var items []Item
	for _, in := range ings {
		ns, name := in.Metadata.Namespace, in.Metadata.Name
		by := "Ingress " + ns + "/" + name
		var tlsHosts []string
		for _, t := range in.Spec.TLS {
			tlsHosts = append(tlsHosts, t.Hosts...)
			it := Item{Role: RoleTLSEndpoint, Kind: "Ingress", Namespace: ns, Name: name,
				Hosts: append([]string{}, t.Hosts...), KeyAlgorithm: NotDeclared, DeclaredBy: by,
				secretNS: ns, secretName: t.SecretName}
			if t.SecretName == "" {
				it.Note = defaultCertTLSNote
			}
			items = append(items, it)
		}
		var plain []string
		for _, r := range in.Spec.Rules {
			host := r.Host
			if host == "" {
				host = "*"
			}
			if !covered(host, tlsHosts) && !contains(plain, host) {
				plain = append(plain, host)
			}
		}
		if len(in.Spec.Rules) == 0 && len(in.Spec.TLS) == 0 {
			plain = []string{"*"}
		}
		if len(plain) > 0 {
			items = append(items, Item{Role: RolePlaintextEndpoint, Kind: "Ingress", Namespace: ns, Name: name,
				Hosts: plain, DeclaredBy: by, Note: noTLSBlockNote})
		}
	}
	return items, len(ings), nil
}

// covered reports whether a TLS host list covers host, counting a wildcard for
// exactly one label, as ingress controllers do.
func covered(host string, tlsHosts []string) bool {
	for _, t := range tlsHosts {
		if t == host {
			return true
		}
		if strings.HasPrefix(t, "*.") && strings.HasSuffix(host, t[1:]) &&
			!strings.Contains(strings.TrimSuffix(host, t[1:]), ".") {
			return true
		}
	}
	return false
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

type gateway struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		Listeners []struct {
			Name     string `json:"name"`
			Hostname string `json:"hostname"`
			Protocol string `json:"protocol"`
			TLS      *struct {
				Mode            string `json:"mode"`
				CertificateRefs []struct {
					Name      string `json:"name"`
					Namespace string `json:"namespace"`
				} `json:"certificateRefs"`
			} `json:"tls"`
		} `json:"listeners"`
	} `json:"spec"`
}

// parseGateways reads Gateway API listeners. HTTPS and TLS listeners are TLS
// entry points, HTTP ones are plaintext, and TCP/UDP are neither.
func parseGateways(raw []byte, _ Options) ([]Item, int, error) {
	gws, err := decode[gateway](raw)
	if err != nil {
		return nil, 0, err
	}
	var items []Item
	for _, g := range gws {
		ns := g.Metadata.Namespace
		by := "Gateway " + ns + "/" + g.Metadata.Name
		for _, l := range g.Spec.Listeners {
			host := l.Hostname
			if host == "" {
				host = "*"
			}
			it := Item{Kind: "Gateway", Namespace: ns, Name: g.Metadata.Name + "/" + l.Name,
				Hosts: []string{host}, DeclaredBy: by}
			switch l.Protocol {
			case "HTTP":
				it.Role, it.Note = RolePlaintextEndpoint, noTLSBlockNote
			case "HTTPS", "TLS":
				it.Role, it.KeyAlgorithm, it.TLSMode = RoleTLSEndpoint, NotDeclared, "Terminate"
				if l.TLS != nil {
					if l.TLS.Mode != "" {
						it.TLSMode = l.TLS.Mode
					}
					if len(l.TLS.CertificateRefs) > 0 {
						ref := l.TLS.CertificateRefs[0]
						it.secretName, it.secretNS = ref.Name, ref.Namespace
						if it.secretNS == "" {
							it.secretNS = ns
						}
					}
				}
				if it.TLSMode == "Passthrough" {
					it.Note = "TLS is passed through: the backend holds the certificate"
				}
			default:
				continue
			}
			items = append(items, it)
		}
	}
	return items, len(gws), nil
}
