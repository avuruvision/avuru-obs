package clickhouse

import (
	"context"
	"database/sql"
	"errors"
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

const aiWorkloadCols = `Id, Project, Name, Kind, Owner, Environment, CreatedBy, CreatedAt, UpdatedAt`

func scanAIWorkload(rows interface{ Scan(...any) error }) (storage.AIWorkload, error) {
	var w storage.AIWorkload
	err := rows.Scan(&w.ID, &w.Project, &w.Name, &w.Kind, &w.Owner, &w.Environment, &w.CreatedBy, &w.CreatedAt, &w.UpdatedAt)
	return w, err
}

// ListAIWorkloads returns live workloads for the tenant set, ordered for a
// stable screen, at most limit of them. FINAL collapses each (Project, Id) to
// its newest row; the tables are bounded by what admins registered (the API
// caps it per project), so FINAL is cheap.
func (s *Store) ListAIWorkloads(ctx context.Context, tenants []string, limit int) ([]storage.AIWorkload, error) {
	if err := requireTenants(tenants); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("list ai workloads: limit must be positive, got %d", limit)
	}
	rows, err := s.conn.Query(ctx, `
SELECT `+aiWorkloadCols+` FROM ai_workload FINAL
WHERE Project IN (?) AND Deleted = 0
ORDER BY Project, Name, Id
LIMIT `+fmt.Sprint(limit), tenants)
	if err != nil {
		return nil, fmt.Errorf("list ai workloads: %w", err)
	}
	defer rows.Close()
	var out []storage.AIWorkload
	for rows.Next() {
		w, err := scanAIWorkload(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ai workload: %w", err)
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) GetAIWorkload(ctx context.Context, project, id string) (storage.AIWorkload, error) {
	w, err := scanAIWorkload(s.conn.QueryRow(ctx, `
SELECT `+aiWorkloadCols+` FROM ai_workload FINAL
WHERE Project = ? AND Id = ? AND Deleted = 0`, project, id))
	if errors.Is(err, sql.ErrNoRows) {
		return storage.AIWorkload{}, storage.ErrNotFound
	}
	if err != nil {
		return storage.AIWorkload{}, fmt.Errorf("get ai workload: %w", err)
	}
	return w, nil
}

// DeleteAIWorkload tombstones (Deleted=1, newer UpdatedAt). Project-scoped so
// one project's admin URL cannot delete another's workload by id.
func (s *Store) DeleteAIWorkload(ctx context.Context, project, id string) error {
	w, err := s.GetAIWorkload(ctx, project, id)
	if err != nil {
		return err
	}
	err = s.conn.Exec(ctx, `
INSERT INTO ai_workload (Id, Project, Name, Kind, Owner, Environment, CreatedBy, Deleted, CreatedAt, UpdatedAt)
VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, now64(3))`,
		w.ID, w.Project, w.Name, w.Kind, w.Owner, w.Environment, w.CreatedBy, w.CreatedAt)
	if err != nil {
		return fmt.Errorf("delete ai workload: %w", err)
	}
	return nil
}

const aiKeyCols = `Id, Project, WorkloadId, Name, UpstreamName, UpstreamId, Prefix, State, ExpiresAt, CreatedBy, CreatedAt, UpdatedAt`

func scanAIKey(rows interface{ Scan(...any) error }) (storage.AIGatewayKey, error) {
	var k storage.AIGatewayKey
	err := rows.Scan(&k.ID, &k.Project, &k.WorkloadID, &k.Name, &k.UpstreamName, &k.UpstreamID, &k.Prefix, &k.State, &k.ExpiresAt, &k.CreatedBy, &k.CreatedAt, &k.UpdatedAt)
	return k, err
}

// ListAIGatewayKeys returns a workload's keys in every state, at most limit:
// live ones (active, pending) first, then revoked, each newest first — so the
// rotation history (revoked rows accumulate) never pushes a live key out of
// the page the API's guards read. The API layer hides pending rows from
// viewers; the reconcile needs them.
func (s *Store) ListAIGatewayKeys(ctx context.Context, project, workloadID string, limit int) ([]storage.AIGatewayKey, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("list ai gateway keys: limit must be positive, got %d", limit)
	}
	rows, err := s.conn.Query(ctx, `
SELECT `+aiKeyCols+` FROM ai_gateway_key FINAL
WHERE Project = ? AND WorkloadId = ?
ORDER BY State = 'revoked', CreatedAt DESC, Id
LIMIT `+fmt.Sprint(limit), project, workloadID)
	if err != nil {
		return nil, fmt.Errorf("list ai gateway keys: %w", err)
	}
	defer rows.Close()
	var out []storage.AIGatewayKey
	for rows.Next() {
		k, err := scanAIKey(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ai gateway key: %w", err)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) GetAIGatewayKey(ctx context.Context, project, id string) (storage.AIGatewayKey, error) {
	k, err := scanAIKey(s.conn.QueryRow(ctx, `
SELECT `+aiKeyCols+` FROM ai_gateway_key FINAL
WHERE Project = ? AND Id = ?`, project, id))
	if errors.Is(err, sql.ErrNoRows) {
		return storage.AIGatewayKey{}, storage.ErrNotFound
	}
	if err != nil {
		return storage.AIGatewayKey{}, fmt.Errorf("get ai gateway key: %w", err)
	}
	return k, nil
}
