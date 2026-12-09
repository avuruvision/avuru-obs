package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/avuru/avuru-obs/clients/cli/internal/cryptoinv"
)

// cmdCrypto is the one command that does not talk to a hub. It reads what the
// cluster declares about its cryptography through the user's own kubectl, so
// it needs no install, no token and no agent — see
// design/2026-12-07-crypto-inventory-command.md.
func cmdCrypto(args []string) error {
	if len(args) == 0 || args[0] != "inventory" {
		return fmt.Errorf("usage: avuruobs crypto inventory [-n NAMESPACE] [-o table|csv|json|cyclonedx] [--dry-run]")
	}
	fs := flag.NewFlagSet("crypto inventory", flag.ContinueOnError)
	format := fs.String("o", "table", "output format: table|csv|json|cyclonedx")
	kubeContext := fs.String("context", "", "kubeconfig context; defaults to the current one")
	namespace := fs.String("n", "", "namespace to read; defaults to every namespace")
	allNamespaces := fs.Bool("A", false, "every namespace (the default)")
	kubectl := fs.String("kubectl", "kubectl", "path to kubectl")
	meshRoot := fs.String("mesh-root-namespace", cryptoinv.DefaultMeshRootNamespace, "namespace where a mesh policy applies mesh-wide")
	timeout := fs.Duration("timeout", 30*time.Second, "time allowed for all the reads together")
	dryRun := fs.Bool("dry-run", false, "print the kubectl commands and run nothing")
	failOn := fs.String("fail-on", "", "exit 2 when an item matches, e.g. 'role=plaintext-endpoint'")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *allNamespaces && *namespace != "" {
		return fmt.Errorf("-n and -A cannot be used together")
	}
	// Refuse a format we do not know BEFORE touching the cluster: a typo
	// should not cost six API reads.
	switch *format {
	case "table", "csv", "json", "cyclonedx":
	default:
		return fmt.Errorf("unknown output format %q — use table, csv, json or cyclonedx", *format)
	}

	opts := cryptoinv.Options{Namespace: *namespace, MeshRootNamespace: *meshRoot}
	runner := cryptoinv.Kubectl{Path: *kubectl, Context: *kubeContext}
	if *dryRun {
		for _, argv := range cryptoinv.Commands(opts) {
			fmt.Println(runner.CommandLine(argv...))
		}
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	res, err := cryptoinv.Collect(ctx, runner, opts)
	if err != nil {
		return err
	}
	switch *format {
	case "table":
		err = cryptoinv.RenderTable(os.Stdout, res)
	case "csv":
		err = cryptoinv.RenderCSV(os.Stdout, res)
	case "json":
		err = cryptoinv.RenderJSON(os.Stdout, res)
	case "cyclonedx":
		err = cryptoinv.RenderCBOM(os.Stdout, res, cryptoinv.CBOMMeta{ToolVersion: Version, Now: time.Now()})
	}
	if err != nil {
		return err
	}
	rows := make([]map[string]any, 0, len(res.Items))
	for _, it := range res.Items {
		rows = append(rows, it.Row())
	}
	return checkPredicate(*failOn, rows, "item")
}
