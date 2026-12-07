// Package cryptoinv lists the cryptography a Kubernetes cluster DECLARES:
// certificates, TLS entry points and mesh TLS policies, read through the
// user's own kubectl. It never reads a Secret, installs nothing, and gives no
// verdict — see design/2026-12-07-crypto-inventory-command.md.
package cryptoinv

import (
	"sort"
	"strings"
)

// Roles an inventory line can play. The order here is the output order.
const (
	RoleCertificate       = "certificate"
	RoleTLSEndpoint       = "tls-endpoint"
	RolePlaintextEndpoint = "plaintext-endpoint"
	RoleMTLSPolicy        = "mtls-policy"
	RoleClientTLSPolicy   = "client-tls-policy"
)

// NotDeclared is a VALUE, not a blank: an endpoint whose key lives in a Secret
// no Certificate describes has an algorithm, we just refuse to read it. An
// empty cell would read as "none".
const NotDeclared = "not declared (Secret not read)"

var roleOrder = map[string]int{
	RoleCertificate: 0, RoleTLSEndpoint: 1, RolePlaintextEndpoint: 2,
	RoleMTLSPolicy: 3, RoleClientTLSPolicy: 4,
}

// Item is one line of the inventory. The JSON names are the CSV headers and
// the fields a --fail-on predicate can name.
type Item struct {
	Role          string   `json:"role"`
	Kind          string   `json:"kind"`
	Namespace     string   `json:"namespace"`
	Name          string   `json:"name"`
	Hosts         []string `json:"hosts"`
	KeyAlgorithm  string   `json:"key_algorithm"`
	KeySize       int      `json:"key_size"`
	Issuer        string   `json:"issuer"`
	NotAfter      string   `json:"not_after"`
	MinTLSVersion string   `json:"min_tls_version"`
	CipherSuites  []string `json:"cipher_suites"`
	TLSMode       string   `json:"tls_mode"`
	DeclaredBy    string   `json:"declared_by"`
	Note          string   `json:"note"`

	// The Secret an endpoint names. It is only ever used as a join key against
	// Certificate.spec.secretName — nothing in this package fetches it.
	secretNS, secretName string
	// certRef is the joined Certificate ("namespace/name"), for the CBOM graph.
	certRef string
}

// Row is the item as the generic map the table and predicate code reads.
// key_size is a float so `--fail-on 'key_size<3072'` compares as a number.
func (it Item) Row() map[string]any {
	row := map[string]any{
		"role": it.Role, "kind": it.Kind, "namespace": it.Namespace, "name": it.Name,
		"hosts": strings.Join(it.Hosts, " "), "key_algorithm": it.KeyAlgorithm,
		"issuer": it.Issuer, "not_after": it.NotAfter, "min_tls_version": it.MinTLSVersion,
		"cipher_suites": strings.Join(it.CipherSuites, " "), "tls_mode": it.TLSMode,
		"declared_by": it.DeclaredBy, "note": it.Note,
	}
	if it.KeySize > 0 {
		row["key_size"] = float64(it.KeySize)
	}
	return row
}

// sortItems gives the same bytes for the same cluster state: role, then
// namespace, name and hosts.
func sortItems(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if roleOrder[a.Role] != roleOrder[b.Role] {
			return roleOrder[a.Role] < roleOrder[b.Role]
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return strings.Join(a.Hosts, " ") < strings.Join(b.Hosts, " ")
	})
}
