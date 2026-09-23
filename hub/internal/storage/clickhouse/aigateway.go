package clickhouse

import (
	"context"
	"fmt"

	"github.com/avuru/avuru-obs/hub/internal/storage"
)

// SaveAIWorkload upserts a workload. ReplacingMergeTree keys on (Project, Id)
// and keeps the newest UpdatedAt, which the caller stamps.
func (s *Store) SaveAIWorkload(ctx context.Context, w storage.AIWorkload) error {
	err := s.conn.Exec(ctx, `
INSERT INTO ai_workload (Id, Project, Name, Kind, Owner, Environment, CreatedBy, Deleted, CreatedAt, UpdatedAt)
VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		w.ID, w.Project, w.Name, w.Kind, w.Owner, w.Environment, w.CreatedBy, w.CreatedAt, w.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save ai workload: %w", err)
	}
	return nil
}

// SaveAIGatewayKey upserts a key row (pending → active → revoked are all newer
// rows for the same (Project, Id)). Project and WorkloadID never change.
func (s *Store) SaveAIGatewayKey(ctx context.Context, k storage.AIGatewayKey) error {
	err := s.conn.Exec(ctx, `
INSERT INTO ai_gateway_key (Id, Project, WorkloadId, Name, UpstreamName, UpstreamId, Prefix, State, ExpiresAt, CreatedBy, CreatedAt, UpdatedAt)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.Project, k.WorkloadID, k.Name, k.UpstreamName, k.UpstreamID, k.Prefix, k.State, k.ExpiresAt, k.CreatedBy, k.CreatedAt, k.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save ai gateway key: %w", err)
	}
	return nil
}

// ResolveAIGatewayKeys maps upstream ids to owners. FINAL collapses each key to
// its newest state; revoked keys are deliberately included (attribution of
// what they emitted while live), pending ones cannot match (empty UpstreamId).
func (s *Store) ResolveAIGatewayKeys(ctx context.Context, upstreamIDs []string) (map[string]storage.AIGatewayKeyOwner, error) {
	out := map[string]storage.AIGatewayKeyOwner{}
	if len(upstreamIDs) == 0 {
		return out, nil
	}
	rows, err := s.conn.Query(ctx, `
SELECT UpstreamId, Project, WorkloadId, Id
FROM ai_gateway_key FINAL
WHERE UpstreamId IN (?) AND UpstreamId != ''`, upstreamIDs)
	if err != nil {
		return nil, fmt.Errorf("resolve ai gateway keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var up string
		var o storage.AIGatewayKeyOwner
		if err := rows.Scan(&up, &o.Project, &o.Workload, &o.Key); err != nil {
			return nil, fmt.Errorf("scan ai gateway key: %w", err)
		}
		out[up] = o
	}
	return out, rows.Err()
}
