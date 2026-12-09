// Package aigateway is the seam between the hub and the AI gateway it manages
// (design/2026-09-22-ai-gateway.md). The hub stores workloads and key
// METADATA; the gateway holds the keys, the policies and the spend, and is
// authoritative for enforcement. Bifrost is the first Adapter.
package aigateway

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Status is what GET /api/v1/ai/gateway reports.
type Status struct {
	Kind      string
	Reachable bool
	Version   string
	Message   string
}

// Policy is the governance a key is held to. nil pointers mean "no limit".
type Policy struct {
	AllowedModels     []string
	MonthlyBudgetUSD  *float64
	RequestsPerMinute *int
	TokensPerMinute   *int
}

type CreateKeyRequest struct {
	Name      string
	ExpiresAt *time.Time
	Policy    Policy
}

// CreatedKey is the ONE time the secret exists in the hub's memory.
type CreatedKey struct {
	UpstreamID string
	Secret     string
}

type UpstreamKey struct {
	UpstreamID string
	Name       string
	Active     bool
}

// Usage is gateway-accounted spend: the gateway's own number, not an estimate.
type Usage struct {
	SpentUSD  float64
	BudgetUSD *float64
}

var (
	// ErrUnavailable: the gateway could not be reached at all.
	ErrUnavailable = errors.New("ai gateway unreachable")
	// ErrNotFound: the gateway does not know this key id.
	ErrNotFound = errors.New("ai gateway key not found")
)

// UpstreamError is a non-2xx answer from the gateway, carried verbatim so the
// screen can show what the gateway said.
type UpstreamError struct {
	Status int
	Body   string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("ai gateway answered %d: %s", e.Status, e.Body)
}

// Adapter is what the hub manages a gateway through.
type Adapter interface {
	Kind() string
	Status(ctx context.Context) (Status, error)
	CreateKey(ctx context.Context, req CreateKeyRequest) (CreatedKey, error)
	RevokeKey(ctx context.Context, upstreamID string) error
	// FindKeyByName looks one key up by its exact upstream name (ErrNotFound
	// when there is none). The reconcile asks per pending row rather than
	// listing every key: a list carries every key's secret at Bifrost v2.2.1.
	FindKeyByName(ctx context.Context, name string) (UpstreamKey, error)
	GetPolicy(ctx context.Context, upstreamID string) (Policy, error)
	SetPolicy(ctx context.Context, upstreamID string, p Policy) error
	Usage(ctx context.Context, upstreamID string) (Usage, error)
}
