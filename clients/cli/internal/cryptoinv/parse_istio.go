package cryptoinv

import (
	"strconv"
	"strings"
)

type istioGateway struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		Servers []struct {
			Hosts []string `json:"hosts"`
			Port  struct {
				Number   int    `json:"number"`
				Protocol string `json:"protocol"`
			} `json:"port"`
			TLS *struct {
				Mode               string   `json:"mode"`
				CredentialName     string   `json:"credentialName"`
				MinProtocolVersion string   `json:"minProtocolVersion"`
				MaxProtocolVersion string   `json:"maxProtocolVersion"`
				CipherSuites       []string `json:"cipherSuites"`
				HTTPSRedirect      bool     `json:"httpsRedirect"`
			} `json:"tls"`
		} `json:"servers"`
	} `json:"spec"`
}

// istioTLSVersion turns Istio's enum into the usual name. TLS_AUTO and an
// unset field both mean "nothing declared", which the caller keeps empty.
func istioTLSVersion(v string) string {
	if !strings.HasPrefix(v, "TLSV") {
		return ""
	}
	return "TLS " + strings.ReplaceAll(strings.TrimPrefix(v, "TLSV"), "_", ".")
}

// parseIstioGateways reads Istio Gateway servers. This is the one object that
// can declare a minimum TLS version and a cipher list, so both are kept.
func parseIstioGateways(raw []byte, _ Options) ([]Item, int, error) {
	gws, err := decode[istioGateway](raw)
	if err != nil {
		return nil, 0, err
	}
	var items []Item
	for _, g := range gws {
		ns := g.Metadata.Namespace
		by := "Gateway.networking.istio.io " + ns + "/" + g.Metadata.Name
		for _, s := range g.Spec.Servers {
			it := Item{Kind: "Gateway.networking.istio.io", Namespace: ns,
				Name:  g.Metadata.Name + ":" + strconv.Itoa(s.Port.Number),
				Hosts: append([]string{}, s.Hosts...), DeclaredBy: by}
			terminates := s.TLS != nil && s.TLS.Mode != ""
			switch {
			case terminates:
				it.Role, it.KeyAlgorithm, it.TLSMode = RoleTLSEndpoint, NotDeclared, s.TLS.Mode
				it.MinTLSVersion = istioTLSVersion(s.TLS.MinProtocolVersion)
				it.CipherSuites = append([]string{}, s.TLS.CipherSuites...)
				it.secretNS, it.secretName = ns, s.TLS.CredentialName
				if max := istioTLSVersion(s.TLS.MaxProtocolVersion); max != "" {
					it.Note = "maximum " + max
				}
				if strings.Contains(s.TLS.Mode, "PASSTHROUGH") {
					it.Note = "TLS is passed through: the backend holds the certificate"
				}
			case strings.EqualFold(s.Port.Protocol, "HTTP"), strings.EqualFold(s.Port.Protocol, "HTTP2"), strings.EqualFold(s.Port.Protocol, "GRPC"):
				it.Role, it.Note = RolePlaintextEndpoint, noTLSBlockNote
				if s.TLS != nil && s.TLS.HTTPSRedirect {
					it.Note = "plaintext listener that redirects to HTTPS"
				}
			default:
				continue
			}
			items = append(items, it)
		}
	}
	return items, len(gws), nil
}

type peerAuthentication struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		Selector *struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
		MTLS *struct {
			Mode string `json:"mode"`
		} `json:"mtls"`
	} `json:"spec"`
}

// parsePeerAuthentications reads the declared mutual-TLS mode and where it
// applies. It reports the declaration, not what the proxies negotiate.
func parsePeerAuthentications(raw []byte, opts Options) ([]Item, int, error) {
	pas, err := decode[peerAuthentication](raw)
	if err != nil {
		return nil, 0, err
	}
	items := make([]Item, 0, len(pas))
	for _, p := range pas {
		ns, name := p.Metadata.Namespace, p.Metadata.Name
		mode := "UNSET"
		if p.Spec.MTLS != nil && p.Spec.MTLS.Mode != "" {
			mode = p.Spec.MTLS.Mode
		}
		scope := "namespace"
		switch {
		case p.Spec.Selector != nil && len(p.Spec.Selector.MatchLabels) > 0:
			scope = "workload"
		case ns == opts.MeshRootNamespace:
			scope = "mesh-wide"
		}
		items = append(items, Item{Role: RoleMTLSPolicy, Kind: "PeerAuthentication", Namespace: ns, Name: name,
			TLSMode: mode, DeclaredBy: "PeerAuthentication " + ns + "/" + name, Note: "scope: " + scope})
	}
	return items, len(pas), nil
}

type destinationRule struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		Host          string `json:"host"`
		TrafficPolicy *struct {
			TLS *struct {
				Mode string `json:"mode"`
			} `json:"tls"`
		} `json:"trafficPolicy"`
	} `json:"spec"`
}

// parseDestinationRules keeps the rules that declare how a client talks TLS to
// a host. A rule with no tls block says nothing about cryptography.
func parseDestinationRules(raw []byte, _ Options) ([]Item, int, error) {
	drs, err := decode[destinationRule](raw)
	if err != nil {
		return nil, 0, err
	}
	var items []Item
	for _, d := range drs {
		if d.Spec.TrafficPolicy == nil || d.Spec.TrafficPolicy.TLS == nil || d.Spec.TrafficPolicy.TLS.Mode == "" {
			continue
		}
		ns, name := d.Metadata.Namespace, d.Metadata.Name
		items = append(items, Item{Role: RoleClientTLSPolicy, Kind: "DestinationRule", Namespace: ns, Name: name,
			Hosts: []string{d.Spec.Host}, TLSMode: d.Spec.TrafficPolicy.TLS.Mode,
			DeclaredBy: "DestinationRule " + ns + "/" + name})
	}
	return items, len(drs), nil
}
