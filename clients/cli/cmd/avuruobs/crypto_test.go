package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeKubectl is a shell script that answers `get <resource>` from the
// inventory package's fixtures, leaves the Gateway API "not installed", and
// records every invocation — so the command is exercised end to end, through
// a real child process, without a cluster.
func fakeKubectl(t *testing.T) (path, callLog string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake kubectl is a shell script")
	}
	fixtures, err := filepath.Abs(filepath.Join("..", "..", "internal", "cryptoinv", "testdata"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path, callLog = filepath.Join(dir, "kubectl"), filepath.Join(dir, "calls.log")
	script := `#!/bin/sh
echo "$@" >> "` + callLog + `"
for a in "$@"; do
  case "$a" in
    certificates.cert-manager.io) cat "` + fixtures + `/certificates.json"; exit 0 ;;
    ingresses.networking.k8s.io) cat "` + fixtures + `/ingresses.json"; exit 0 ;;
    gateways.networking.istio.io) cat "` + fixtures + `/istio-gateways.json"; exit 0 ;;
    peerauthentications.security.istio.io) cat "` + fixtures + `/peerauthentications.json"; exit 0 ;;
    destinationrules.networking.istio.io) cat "` + fixtures + `/destinationrules.json"; exit 0 ;;
  esac
done
echo 'error: the server doesn'"'"'t have a resource type "gateways"' >&2
exit 1
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, callLog
}

// captureStdout runs fn with os.Stdout redirected and returns what it printed.
func captureStdout(t *testing.T, fn func() int) (string, int) {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	code := fn()
	_ = w.Close()
	os.Stdout = orig
	return <-done, code
}

func TestCryptoInventoryPrintsTheTableAndItsLimits(t *testing.T) {
	kubectl, _ := fakeKubectl(t)
	out, code := captureStdout(t, func() int { return run([]string{"crypto", "inventory", "--kubectl", kubectl}) })
	if code != exitOK {
		t.Fatalf("exit %d, want %d\n%s", code, exitOK, out)
	}
	for _, want := range []string{"shop-tls", "RSA 2048", "not declared (Secret not read)", "plaintext-endpoint",
		"gateways.gateway.networking.k8s.io (API not installed)", "Not inspected by this command"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestCryptoInventoryFormats(t *testing.T) {
	kubectl, _ := fakeKubectl(t)
	for format, marker := range map[string]string{
		"csv":       "role,kind,namespace,name,hosts",
		"json":      `"not_inspected"`,
		"cyclonedx": `"bomFormat": "CycloneDX"`,
	} {
		out, code := captureStdout(t, func() int { return run([]string{"crypto", "inventory", "--kubectl", kubectl, "-o", format}) })
		if code != exitOK || !strings.Contains(out, marker) {
			t.Errorf("-o %s: exit %d, marker %q missing:\n%.300s", format, code, marker, out)
		}
	}
}

// The exit codes keep their meaning: 2 is "the gate tripped", 1 is "the
// command could not run".
func TestCryptoInventoryExitCodes(t *testing.T) {
	kubectl, _ := fakeKubectl(t)
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"a plaintext entry point trips the gate", []string{"crypto", "inventory", "--kubectl", kubectl, "--fail-on", "role=plaintext-endpoint"}, exitPredicate},
		{"a gate nothing matches passes", []string{"crypto", "inventory", "--kubectl", kubectl, "--fail-on", "key_size<128"}, exitOK},
		// key_size is a plain number: an ECDSA key is a few hundred bits by
		// design, so a threshold meant for RSA trips on it. The gate does what
		// it is told; the docs say to gate on role or key_algorithm instead.
		{"a size threshold counts elliptic-curve keys too", []string{"crypto", "inventory", "--kubectl", kubectl, "--fail-on", "key_size<1024"}, exitPredicate},
		{"kubectl missing", []string{"crypto", "inventory", "--kubectl", filepath.Join(t.TempDir(), "no-such-kubectl")}, exitError},
		{"unknown format", []string{"crypto", "inventory", "--kubectl", kubectl, "-o", "yaml"}, exitError},
		{"-n and -A together", []string{"crypto", "inventory", "--kubectl", kubectl, "-n", "shop", "-A"}, exitError},
		{"no subcommand", []string{"crypto"}, exitError},
		{"unknown subcommand", []string{"crypto", "audit"}, exitError},
	} {
		_, code := captureStdout(t, func() int { return run(tc.args) })
		if code != tc.want {
			t.Errorf("%s: exit %d, want %d", tc.name, code, tc.want)
		}
	}
}

// --dry-run is how a reviewer sees the reads before allowing them: it prints
// the commands and starts no process at all.
func TestCryptoInventoryDryRunRunsNothing(t *testing.T) {
	kubectl, callLog := fakeKubectl(t)
	out, code := captureStdout(t, func() int {
		return run([]string{"crypto", "inventory", "--kubectl", kubectl, "--context", "staging", "-n", "shop", "--dry-run"})
	})
	if code != exitOK {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if _, err := os.Stat(callLog); err == nil {
		t.Fatal("--dry-run started kubectl")
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 6 {
		t.Fatalf("%d commands printed, want one per resource (6):\n%s", len(lines), out)
	}
	for _, l := range lines {
		if !strings.Contains(l, "--context staging get ") || !strings.HasSuffix(l, "-o json --namespace shop") {
			t.Errorf("unexpected command line: %s", l)
		}
		if strings.Contains(strings.ToLower(l), "secret") {
			t.Errorf("a printed command names a Secret: %s", l)
		}
	}
}

func TestCryptoInventoryPassesContextAndNamespaceToKubectl(t *testing.T) {
	kubectl, callLog := fakeKubectl(t)
	if _, code := captureStdout(t, func() int {
		return run([]string{"crypto", "inventory", "--kubectl", kubectl, "--context", "staging", "-n", "shop"})
	}); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	calls, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(calls)), "\n") {
		if !strings.HasPrefix(l, "--context staging get ") || !strings.HasSuffix(l, "--namespace shop") {
			t.Errorf("kubectl was called with: %s", l)
		}
	}
}
