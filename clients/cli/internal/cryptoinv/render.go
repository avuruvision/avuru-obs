package cryptoinv

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
)

const (
	emptyLine = "Nothing that declares cryptography was found in the objects inspected."
	dash      = "-"
)

// RenderTable writes the inventory for a person. The footer prints on every
// run, including an empty one: it is what the list does not cover, and it is
// the reason the output can be forwarded to someone who was not there.
func RenderTable(w io.Writer, res Result) error {
	if len(res.Items) == 0 {
		if _, err := fmt.Fprintln(w, emptyLine); err != nil {
			return err
		}
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		if _, err := fmt.Fprintln(tw, "ROLE\tNAMESPACE\tNAME\tHOSTS\tKEY\tISSUER\tEXPIRES\tTLS"); err != nil {
			return err
		}
		for _, it := range res.Items {
			if _, err := fmt.Fprintln(tw, strings.Join([]string{
				it.Role, it.Namespace, it.Name, orDash(strings.Join(it.Hosts, ",")),
				keyCell(it), orDash(it.Issuer), expiryCell(it), tlsCell(it),
			}, "\t")); err != nil {
				return err
			}
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	_, err := fmt.Fprint(w, "\n"+footer(res))
	return err
}

func orDash(s string) string {
	if s == "" {
		return dash
	}
	return s
}

func keyCell(it Item) string {
	switch {
	case it.KeyAlgorithm == "":
		return dash
	case it.KeySize > 0:
		return it.KeyAlgorithm + " " + strconv.Itoa(it.KeySize)
	}
	return it.KeyAlgorithm
}

func expiryCell(it Item) string {
	if len(it.NotAfter) >= 10 {
		return it.NotAfter[:10]
	}
	return orDash(it.NotAfter)
}

// tlsCell shows what the object declares about the protocol. A TLS endpoint
// that declares no minimum version says "min not declared" rather than nothing.
func tlsCell(it Item) string {
	var parts []string
	if it.TLSMode != "" {
		parts = append(parts, it.TLSMode)
	}
	switch {
	case it.MinTLSVersion != "":
		parts = append(parts, "min "+it.MinTLSVersion)
	case it.Role == RoleTLSEndpoint:
		parts = append(parts, "min not declared")
	}
	return orDash(strings.Join(parts, ", "))
}

func footer(res Result) string {
	inspected := make([]string, 0, len(res.Inspected))
	for _, c := range res.Inspected {
		inspected = append(inspected, fmt.Sprintf("%d %s", c.Objects, c.Resource))
	}
	skipped := make([]string, 0, len(res.Skipped))
	for _, s := range res.Skipped {
		skipped = append(skipped, fmt.Sprintf("%s (%s)", s.Resource, s.Reason))
	}
	if len(skipped) == 0 {
		skipped = []string{"nothing"}
	}
	last := len(NotInspected) - 1
	limits := "Not inspected by this command: " + strings.Join(NotInspected[:last], ", ") + ", and " + NotInspected[last] +
		". This is a list of what the cluster declares. It is not an assessment."
	return wrap("Inspected: "+strings.Join(inspected, ", "), 78) +
		wrap("Skipped: "+strings.Join(skipped, ", "), 78) +
		wrap(limits, 78)
}

// wrap breaks a sentence at spaces so the footer reads in an 80-column
// terminal. It never breaks a word.
func wrap(s string, width int) string {
	var b strings.Builder
	line := 0
	for i, word := range strings.Fields(s) {
		if i > 0 {
			if line+1+len(word) > width {
				b.WriteByte('\n')
				line = 0
			} else {
				b.WriteByte(' ')
				line++
			}
		}
		b.WriteString(word)
		line += len(word)
	}
	b.WriteByte('\n')
	return b.String()
}

var csvHeader = []string{"role", "kind", "namespace", "name", "hosts", "key_algorithm", "key_size", "issuer",
	"not_after", "min_tls_version", "cipher_suites", "tls_mode", "declared_by", "note"}

// RenderCSV writes one row per item under a fixed header. Lists are joined
// with a space so a cell never contains the delimiter.
func RenderCSV(w io.Writer, res Result) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(csvHeader); err != nil {
		return err
	}
	for _, it := range res.Items {
		size := ""
		if it.KeySize > 0 {
			size = strconv.Itoa(it.KeySize)
		}
		if err := cw.Write([]string{it.Role, it.Kind, it.Namespace, it.Name, strings.Join(it.Hosts, " "),
			it.KeyAlgorithm, size, it.Issuer, it.NotAfter, it.MinTLSVersion, strings.Join(it.CipherSuites, " "),
			it.TLSMode, it.DeclaredBy, it.Note}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// RenderJSON writes the items with what was inspected, what was skipped and
// what this command never looks at, so the limits travel with the data.
func RenderJSON(w io.Writer, res Result) error {
	doc := struct {
		Result
		NotInspected []string `json:"not_inspected"`
	}{Result: res, NotInspected: NotInspected}
	if doc.Items == nil {
		doc.Items = []Item{}
	}
	for i := range doc.Items {
		if doc.Items[i].Hosts == nil {
			doc.Items[i].Hosts = []string{}
		}
		if doc.Items[i].CipherSuites == nil {
			doc.Items[i].CipherSuites = []string{}
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}
