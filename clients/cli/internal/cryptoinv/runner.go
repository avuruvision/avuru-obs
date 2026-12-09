package cryptoinv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Runner runs kubectl with args and returns its stdout. It is the only way
// this package reaches a cluster, which is what lets every test run without
// one and lets one test assert that no call ever names a Secret.
type Runner interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

// RunError is a kubectl that started and exited non-zero. Stderr is what
// decides whether a resource is merely absent or forbidden.
type RunError struct {
	Stderr string
	Err    error
}

func (e *RunError) Error() string {
	if e.Stderr != "" {
		return e.Stderr
	}
	return e.Err.Error()
}

func (e *RunError) Unwrap() error { return e.Err }

// Kubectl shells out to the user's kubectl, so authentication, exec plugins,
// proxies and contexts are exactly what `kubectl get` already does for them.
// Reimplementing kubeconfig handling is the part of a Kubernetes client that
// goes wrong, and client-go would be this module's first dependency.
type Kubectl struct {
	Path    string // defaults to "kubectl"
	Context string // --context, empty for the current one
}

func (k Kubectl) path() string {
	if k.Path == "" {
		return "kubectl"
	}
	return k.Path
}

func (k Kubectl) full(args []string) []string {
	if k.Context == "" {
		return args
	}
	return append([]string{"--context", k.Context}, args...)
}

// CommandLine is the exact command Run would execute, for --dry-run.
func (k Kubectl) CommandLine(args ...string) string {
	return k.path() + " " + strings.Join(k.full(args), " ")
}

// Run implements Runner.
func (k Kubectl) Run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, k.path(), k.full(args)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, &RunError{Stderr: strings.TrimSpace(stderr.String()), Err: err}
	}
	return nil, fmt.Errorf("could not run %s (%w). Install kubectl or pass --kubectl /path/to/kubectl", k.path(), err)
}
