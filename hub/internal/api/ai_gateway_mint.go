package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
	"github.com/avuru/avuru-obs/hub/internal/auth"
	"github.com/avuru/avuru-obs/hub/internal/storage"
)

// Minting: the two-phase create every new key goes through (issue and
// rotate), and the reconcile that repairs what an interrupted mint left.

// reconcilePendingAIGatewayKeys repairs rows a previous create left behind
// (pending for longer than aiGatewayPendingGrace — a younger row may belong
// to a create still in flight):
// one whose upstream twin exists had its secret never delivered, so the twin
// is revoked upstream and the row marked revoked (kept, with its UpstreamID,
// for attribution) — a twin is never adopted as active; one without a twin is
// tombstoned. Refuses (502) when the gateway cannot be asked, or when a twin
// cannot be revoked (the row then stays pending) — creating blind would risk
// a second key for the same row.
func (a *API) reconcilePendingAIGatewayKeys(ctx context.Context, st storage.Store, project, workloadID string) error {
	keys, err := st.ListAIGatewayKeys(ctx, project, workloadID, maxAIGatewayKeysListed)
	if err != nil {
		return err
	}
	var pending []storage.AIGatewayKey
	for _, k := range keys {
		if k.State == storage.AIGatewayKeyPending && a.now().Sub(k.CreatedAt) > aiGatewayPendingGrace {
			pending = append(pending, k)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	for _, p := range pending {
		u, err := a.cfg.AIGateway.FindKeyByName(ctx, p.UpstreamName)
		switch {
		case err == nil:
			if err := a.revokeUpstream(ctx, u.UpstreamID); err != nil {
				return aiGatewayError(err)
			}
			p.UpstreamID = u.UpstreamID
		case !errors.Is(err, aigateway.ErrNotFound):
			return aiGatewayError(err)
		}
		p.State = storage.AIGatewayKeyRevoked
		p.UpdatedAt = bump(p.UpdatedAt)
		if err := st.SaveAIGatewayKey(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// mintAIGatewayKey is the two-phase create: pending row → upstream key →
// active row. On an upstream failure the pending row STAYS for the reconcile.
// capLive refuses (409) a workload already holding maxLiveAIGatewayKeys live
// keys — counted after the reconcile; a rotation passes false (it replaces).
func (a *API) mintAIGatewayKey(ctx context.Context, st storage.Store, project string, wl storage.AIWorkload,
	name string, expiresAt *time.Time, policy aigateway.Policy, createdBy string, capLive bool) (storage.AIGatewayKey, string, error) {
	if err := a.reconcilePendingAIGatewayKeys(ctx, st, project, wl.ID); err != nil {
		return storage.AIGatewayKey{}, "", err
	}
	if capLive {
		keys, err := st.ListAIGatewayKeys(ctx, project, wl.ID, maxAIGatewayKeysListed)
		if err != nil {
			return storage.AIGatewayKey{}, "", err
		}
		if liveKeyCount(keys) >= maxLiveAIGatewayKeys {
			return storage.AIGatewayKey{}, "", &apiError{status: http.StatusConflict,
				message: fmt.Sprintf("this workload already has %d live keys, the most one workload can hold; revoke one first", maxLiveAIGatewayKeys)}
		}
	}
	now := a.now()
	k := storage.AIGatewayKey{ID: newAIGatewayID(), Project: project, WorkloadID: wl.ID, Name: name,
		State: storage.AIGatewayKeyPending, ExpiresAt: expiresAt, CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now}
	k.UpstreamName = aiGatewayUpstreamName(project, wl.ID, k.ID)
	if err := st.SaveAIGatewayKey(ctx, k); err != nil {
		return storage.AIGatewayKey{}, "", err
	}
	created, err := a.cfg.AIGateway.CreateKey(ctx, aigateway.CreateKeyRequest{Name: k.UpstreamName, ExpiresAt: expiresAt, Policy: policy})
	if err != nil {
		return storage.AIGatewayKey{}, "", aiGatewayError(err)
	}
	k.State = storage.AIGatewayKeyActive
	k.UpstreamID = created.UpstreamID
	if len(created.Secret) >= aiGatewayPrefixLen {
		k.Prefix = created.Secret[:aiGatewayPrefixLen]
	} else {
		k.Prefix = created.Secret
	}
	k.UpdatedAt = bump(k.UpdatedAt)
	if err := st.SaveAIGatewayKey(ctx, k); err != nil {
		return storage.AIGatewayKey{}, "", err
	}
	return k, created.Secret, nil
}

// renewedExpiry is a rotation's expiry: the old key's LIFETIME (ExpiresAt -
// CreatedAt) counted from now, never its deadline — a key rotated because it
// is about to lapse, or already has, gets a full term (the gateway refuses to
// create a key that is already expired). No expiry stays no expiry.
func (a *API) renewedExpiry(old storage.AIGatewayKey) *time.Time {
	if old.ExpiresAt == nil {
		return nil
	}
	life := old.ExpiresAt.Sub(old.CreatedAt)
	if life <= 0 {
		return nil
	}
	t := a.now().Add(life).UTC()
	return &t
}

// handleRotateAIGatewayKey mints a replacement with the old key's policy and
// lifetime, THEN revokes the old one — so the caller holds a working key before
// the previous one stops. A revoke failure after a successful mint still
// answers 201 with the new secret (shown once), oldKeyRevoked=false and a
// warning; the old row stays active so it can be revoked again. So does a
// revoke the hub then fails to record (oldKeyRevoked=true, with a warning).
func (a *API) handleRotateAIGatewayKey(w http.ResponseWriter, r *http.Request) error {
	project, err := a.project(r, auth.RoleAdmin)
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	wl, err := st.GetAIWorkload(r.Context(), project, r.PathValue("id"))
	if err != nil {
		return err
	}
	old, err := a.loadActiveKey(r, st, project)
	if err != nil {
		return err
	}
	policy, err := a.cfg.AIGateway.GetPolicy(r.Context(), old.UpstreamID)
	if err != nil {
		return aiGatewayError(err)
	}
	k, secret, err := a.mintAIGatewayKey(r.Context(), st, project, wl, old.Name, a.renewedExpiry(old), policy, identityUserID(r.Context()), false)
	if err != nil {
		return err
	}
	resp := createdAIGatewayKeyResponse{aiGatewayKeyDTO: toAIGatewayKeyDTO(k, a.now()), Key: secret, Policy: policyFromAdapter(policy)}
	revoked := true
	if err := a.revokeUpstream(r.Context(), old.UpstreamID); err != nil {
		revoked = false
		resp.Warning = aiGatewayError(err).Error()
	} else {
		old.State = storage.AIGatewayKeyRevoked
		old.UpdatedAt = bump(old.UpdatedAt)
		if err := st.SaveAIGatewayKey(r.Context(), old); err != nil {
			// The new secret exists only in this response: never trade it for
			// a 500. Revoking the row again later is idempotent at the gateway.
			slog.Error("rotate: old key revoked at the gateway but not recorded", "key", old.ID, "error", err)
			resp.Warning = "the previous key was revoked at the gateway, but the hub could not record it; revoke it again from the list to update its state"
		}
	}
	resp.OldKeyRevoked = &revoked
	writeJSON(w, http.StatusCreated, resp)
	return nil
}
