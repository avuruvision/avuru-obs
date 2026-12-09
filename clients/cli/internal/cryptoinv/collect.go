package cryptoinv

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Options narrow a collection.
type Options struct {
	Namespace         string // empty reads every namespace
	MeshRootNamespace string // where a PeerAuthentication is mesh-wide
}

// DefaultMeshRootNamespace is Istio's default root namespace.
const DefaultMeshRootNamespace = "istio-system"

// Count is how many objects of one resource were read.
type Count struct {
	Resource string `json:"resource"`
	Objects  int    `json:"objects"`
}

// Skipped is a resource that could not be read, and why. It never fails the
// command: a cluster without cert-manager still has an inventory.
type Skipped struct {
	Resource string `json:"resource"`
	Reason   string `json:"reason"`
}

// Result is one inventory run.
type Result struct {
	Items     []Item    `json:"items"`
	Inspected []Count   `json:"inspected"`
	Skipped   []Skipped `json:"skipped"`
}

// NotInspected is printed with every run, in every format. It is what makes
// the output safe to forward: a reader who was not at the keyboard still
// learns what the list does not cover.
var NotInspected = []string{
	"Secrets",
	"the control plane's certificates",
	"SSH",
	"IPsec",
	"traffic outside the objects listed under inspected",
	"what is negotiated on the wire",
}

type source struct {
	resource string // fully qualified, so a CRD and a core kind never collide
	parse    func(raw []byte, opts Options) (items []Item, objects int, err error)
}

// sources is the complete list of what this command reads. There is no
// "secrets" here and a test keeps it that way.
var sources = []source{
	{"certificates.cert-manager.io", parseCertificates},
	{"ingresses.networking.k8s.io", parseIngresses},
	{"gateways.gateway.networking.k8s.io", parseGateways},
	{"gateways.networking.istio.io", parseIstioGateways},
	{"peerauthentications.security.istio.io", parsePeerAuthentications},
	{"destinationrules.networking.istio.io", parseDestinationRules},
}

func getArgs(resource string, opts Options) []string {
	args := []string{"get", resource, "-o", "json"}
	if opts.Namespace == "" {
		return append(args, "--all-namespaces")
	}
	return append(args, "--namespace", opts.Namespace)
}

// Commands lists the kubectl argument lists Collect would run, for --dry-run.
func Commands(opts Options) [][]string {
	out := make([][]string, 0, len(sources))
	for _, s := range sources {
		out = append(out, getArgs(s.resource, opts))
	}
	return out
}

// Collect reads every source through r, joins endpoints to the Certificates
// that describe their keys, and returns a sorted inventory.
func Collect(ctx context.Context, r Runner, opts Options) (Result, error) {
	if opts.MeshRootNamespace == "" {
		opts.MeshRootNamespace = DefaultMeshRootNamespace
	}
	res := Result{Items: []Item{}, Inspected: []Count{}, Skipped: []Skipped{}}
	for _, s := range sources {
		raw, err := r.Run(ctx, getArgs(s.resource, opts)...)
		if err != nil {
			reason, skip := skipReason(err)
			if !skip {
				return Result{}, fmt.Errorf("reading %s: %w", s.resource, err)
			}
			res.Skipped = append(res.Skipped, Skipped{Resource: s.resource, Reason: reason})
			continue
		}
		items, objects, err := s.parse(raw, opts)
		if err != nil {
			return Result{}, fmt.Errorf("parsing %s: %w", s.resource, err)
		}
		res.Inspected = append(res.Inspected, Count{Resource: s.resource, Objects: objects})
		res.Items = append(res.Items, items...)
	}
	// Six skips out of six is not an inventory, it is a cluster we could not
	// read: say so instead of printing an empty table that looks like "clean".
	if len(res.Inspected) == 0 {
		return Result{}, fmt.Errorf("nothing could be read (%s: %s). Check `kubectl auth can-i list ingresses --all-namespaces`",
			res.Skipped[0].Resource, res.Skipped[0].Reason)
	}
	joinCertificates(res.Items, opts.MeshRootNamespace)
	sortItems(res.Items)
	return res, nil
}

// skipReason tells a resource that is absent or forbidden (skip it, name it in
// the footer) from a failure of the run itself (stop).
func skipReason(err error) (string, bool) {
	var re *RunError
	if !errors.As(err, &re) {
		return "", false
	}
	msg := strings.ToLower(re.Stderr)
	switch {
	case strings.Contains(msg, "doesn't have a resource type"), strings.Contains(msg, "no matches for kind"):
		return "API not installed", true
	case strings.Contains(msg, "forbidden"):
		return "forbidden", true
	}
	return "", false
}
