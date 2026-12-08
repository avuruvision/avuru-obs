"use client";

import { useState } from "react";
import { TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import type { AIGatewayKey, AIPolicy, CreatedAIGatewayKey } from "@/lib/api-types";
import { useCreateAIGatewayKey, useRevokeAIGatewayKey, useRotateAIGatewayKey, useAIGatewayPolicy, useSetAIGatewayPolicy } from "@/hooks/use-ai-gateway";
import { AIPolicyForm, Field, inputClass, parseLimit } from "./ai-policy-form";
import { errMessage } from "./ai-workloads-tab";

// RevealPanel shows the raw key ONCE. The hub stores only a prefix and the
// gateway's id, so there is no second chance — the copy affordance and the
// warning are prominent, as on the ingest-key card.
export function RevealPanel({ created, inferenceUrl, onDone }: { created: CreatedAIGatewayKey; inferenceUrl?: string; onDone: () => void }) {
  return (
    <div className="flex flex-col gap-2 rounded-lg border border-warning/50 bg-warning/10 p-3">
      <p className="flex items-start gap-2 text-xs text-base-content/80">
        <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" aria-hidden />
        <span className="min-w-0 break-words">
          Copy this key now — it is shown once and cannot be recovered. Send it as the{" "}
          <span className="font-mono">x-bf-vk</span> header to{" "}
          <span className="break-all font-mono">{inferenceUrl ?? "the gateway"}</span>.
        </span>
      </p>
      {created.oldKeyRevoked === true && created.warning && (
        <p role="alert" className="flex items-start gap-2 rounded-lg border border-warning/60 bg-warning/10 p-2 text-xs font-medium" data-testid="ai-key-warning">
          <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" aria-hidden />
          <span>
            The previous key is revoked at the gateway, but this screen could not record it. Revoke it again from the list below to update its state.
          </span>
        </p>
      )}
      {created.oldKeyRevoked === false && (
        <p role="alert" className="flex items-start gap-2 rounded-lg border border-error/60 bg-error/10 p-2 text-xs font-medium" data-testid="ai-key-warning">
          <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0 text-error" aria-hidden />
          <span>
            The new key is ready, but the previous key is still active: the gateway could not revoke it
            {created.warning ? ` (${created.warning})` : ""}. Revoke it again from the list below.
          </span>
        </p>
      )}
      <div className="flex items-center gap-2 rounded-lg border border-neutral bg-base-100 p-2">
        <code className="min-w-0 flex-1 break-all font-mono text-xs" data-testid="ai-key-secret">{created.key}</code>
        <CopyButton value={created.key} label="Copy" ariaLabel="Copy gateway key" className="min-h-11 px-2" />
      </div>
      <div><Button type="button" variant="secondary" size="touch" onClick={onDone}>Done</Button></div>
    </div>
  );
}

export function IssueKeyForm({ workloadId, onCreated }: { workloadId: string; onCreated: (k: CreatedAIGatewayKey) => void }) {
  const create = useCreateAIGatewayKey(workloadId);
  const [name, setName] = useState("");
  const [days, setDays] = useState("");
  const [daysError, setDaysError] = useState<string | undefined>();
  const [error, setError] = useState<string | null>(null);
  // Runs before the policy is read: a bad expiry blocks the issue, it is
  // never turned into "never expires".
  function checkDays(): boolean {
    const r = parseLimit(days, { integer: true, min: 1 });
    setDaysError(r.error);
    return !!r.error;
  }
  async function submit(policy: AIPolicy) {
    setError(null);
    try {
      const res = await create.mutateAsync({ name: name.trim(), expiresInDays: parseLimit(days, { integer: true, min: 1 }).value, policy });
      onCreated(res);
      // The raw key now lives only in the parent's reveal state, not in the
      // mutation cache.
      create.reset();
      setName(""); setDays("");
    } catch (e) {
      setError(errMessage(e, "Failed to issue key"));
    }
  }
  return (
    <div className="flex flex-col gap-3 border-t border-neutral pt-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Key name">
          {(a) => <input {...a} className={inputClass} value={name} maxLength={200} placeholder="prod" onChange={(e) => setName(e.target.value)} />}
        </Field>
        <Field label="Expires in (days)" error={daysError}>
          {(a) => <input {...a} className={inputClass} inputMode="numeric" value={days} placeholder="never" onChange={(e) => { setDays(e.target.value); setDaysError(undefined); }} />}
        </Field>
      </div>
      <AIPolicyForm value={{ allowedModels: [] }} onSubmit={submit} submitLabel="Issue key" pending={create.isPending || name.trim() === ""} inline extraError={checkDays} />
      {error && <p role="alert" className="text-xs text-error" data-testid="ai-gateway-error">{error}</p>}
    </div>
  );
}

// An active key past its expiry is refused by the gateway: say "expired",
// never draw it as active. It stays revocable and rotatable.
export function KeyStateBadge({ k }: { k: { state: string; expired?: boolean } }) {
  if (k.state === "active" && k.expired) {
    return <span className="shrink-0 rounded border border-warning/60 bg-warning/10 px-1.5 text-[11px] uppercase tracking-wide" data-testid="ai-key-expired">expired</span>;
  }
  return <span className="shrink-0 rounded bg-base-300 px-1.5 text-[11px] uppercase tracking-wide">{k.state}</span>;
}

export function KeyRow({ k, workloadId, onCreated }: { k: AIGatewayKey; workloadId: string; onCreated: (k: CreatedAIGatewayKey) => void }) {
  const revoke = useRevokeAIGatewayKey(workloadId);
  const rotate = useRotateAIGatewayKey(workloadId);
  const [confirm, setConfirm] = useState<"rotate" | "revoke" | null>(null);
  const [editing, setEditing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const policy = useAIGatewayPolicy(workloadId, editing ? k.id : null);
  const setPolicy = useSetAIGatewayPolicy(workloadId, k.id);
  const active = k.state === "active";
  async function run(fn: () => Promise<unknown>, fallback: string) {
    setError(null);
    try { await fn(); } catch (e) { setError(errMessage(e, fallback)); }
    setConfirm(null);
  }
  return (
    <li className="flex flex-col gap-2 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-1.5 text-sm font-medium"><span className="truncate">{k.name}</span><KeyStateBadge k={k} /></span>
          <span className="text-xs text-muted"><span className="font-mono">{k.prefix}…</span> · created {new Date(k.createdAt).toLocaleDateString()}{k.expiresAt ? ` · ${k.expired ? "expired" : "expires"} ${new Date(k.expiresAt).toLocaleDateString()}` : ""}</span>
        </div>
        {active && (
          <div className="flex flex-wrap gap-2">
            <Button type="button" variant="ghost" size="touch" aria-label={`Edit policy of key ${k.name}`} onClick={() => setEditing((v) => !v)}>Policy</Button>
            {confirm ? (
              <>
                <Button type="button" variant="danger" size="touch" disabled={revoke.isPending || rotate.isPending}
                  aria-label={`Confirm ${confirm} key ${k.name}`}
                  onClick={() => confirm === "revoke"
                    ? run(() => revoke.mutateAsync(k.id), "Failed to revoke")
                    : run(async () => { onCreated(await rotate.mutateAsync(k.id)); rotate.reset(); }, "Failed to rotate")}>
                  {confirm === "revoke" ? "Revoke" : "Rotate"}
                </Button>
                <Button type="button" variant="ghost" size="touch" aria-label={`Cancel ${confirm} of key ${k.name}`} onClick={() => setConfirm(null)}>Cancel</Button>
              </>
            ) : (
              <>
                <Button type="button" variant="ghost" size="touch" aria-label={`Rotate key ${k.name}`} onClick={() => setConfirm("rotate")}>Rotate</Button>
                <Button type="button" variant="ghost" size="touch" aria-label={`Revoke key ${k.name}`} onClick={() => setConfirm("revoke")}>Revoke</Button>
              </>
            )}
          </div>
        )}
      </div>
      {editing && policy.isError && (
        <p role="alert" className="text-xs text-error" data-testid="ai-gateway-error">{errMessage(policy.error, "Failed to load the policy")}</p>
      )}
      {editing && policy.data && (
        <AIPolicyForm key={JSON.stringify(policy.data)} value={policy.data} submitLabel="Save policy" pending={setPolicy.isPending}
          onSubmit={(p) => run(async () => { await setPolicy.mutateAsync(p); setEditing(false); }, "Failed to save policy")} />
      )}
      {error && <p role="alert" className="text-xs text-error" data-testid="ai-gateway-error">{error}</p>}
    </li>
  );
}
