"use client";

import { useState } from "react";
import { Bot } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty-state";
import { ApiError } from "@/lib/api";
import type { AIWorkload, AIWorkloadKind } from "@/lib/api-types";
import { useAIGatewayStatus, useAIWorkloads, useCreateAIWorkload, useDeleteAIWorkload } from "@/hooks/use-ai-gateway";

import { inputClass } from "./ai-policy-form";

export function errMessage(e: unknown, fallback: string): string {
  return e instanceof ApiError ? e.message : fallback;
}

// A failed read is reported in the hub's or gateway's own words and is never
// drawn as an empty list: "No keys yet" after a 502 would invite the admin to
// act on data they could not see.
export function ReadError({ error, fallback }: { error: unknown; fallback: string }) {
  return (
    <p role="alert" className="text-xs text-error" data-testid="ai-gateway-error">
      {errMessage(error, fallback)}
    </p>
  );
}

export function AIWorkloadsTab() {
  const status = useAIGatewayStatus();
  const workloads = useAIWorkloads();
  const rows = workloads.data?.workloads ?? [];
  return (
    <div className="flex flex-col gap-5">
      <GatewayBanner reachable={status.data?.reachable} message={status.data?.message} inferenceUrl={status.data?.inferenceUrl} />
      <Card className="overflow-hidden">
        <CardHeader className="flex-wrap gap-x-4 gap-y-1">
          <CardTitle>Workloads</CardTitle>
          <span className="text-xs text-muted">applications, agents and runners this project registered</span>
        </CardHeader>
        {workloads.isError ? (
          <div className="p-4"><ReadError error={workloads.error} fallback="Could not load the workloads." /></div>
        ) : workloads.isLoading ? null : rows.length === 0 ? (
          <EmptyState icon={Bot} title="No workloads registered">
            Register an application, agent or runner below. Each one gets its own gateway keys, budget and model allowlist.
          </EmptyState>
        ) : (
          <div className="overflow-x-auto">
            <table className="table-dense w-full text-sm" data-testid="ai-workloads">
              <thead>
                <tr className="border-y border-neutral text-left">
                  <th>Name</th><th>Kind</th><th>Owner</th><th className="max-lg:hidden">Environment</th><th className="text-right max-lg:hidden">Registered</th><th><span className="sr-only">Actions</span></th>
                </tr>
              </thead>
              <tbody>
                {rows.map((w) => <WorkloadRow key={w.id} w={w} />)}
              </tbody>
            </table>
          </div>
        )}
        <RegisterForm />
      </Card>
    </div>
  );
}

function GatewayBanner({ reachable, message, inferenceUrl }: { reachable?: boolean; message?: string; inferenceUrl?: string }) {
  if (reachable === undefined) return null;
  return (
    <div className={reachable ? "rounded-lg border border-neutral p-3 text-xs" : "rounded-lg border border-error/50 bg-error/10 p-3 text-xs"} data-testid="ai-gateway-status">
      {reachable ? (
        <>Gateway reachable · applications call <span className="break-all font-mono">{inferenceUrl}</span> · one replica, budgets enforced by the gateway</>
      ) : (
        <>Gateway unreachable: {message}. Keys and budgets already issued keep working; management is paused until it is back.</>
      )}
    </div>
  );
}

function WorkloadRow({ w }: { w: AIWorkload }) {
  const del = useDeleteAIWorkload();
  const [confirm, setConfirm] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function remove() {
    setError(null);
    try {
      await del.mutateAsync(w.id);
    } catch (e) {
      setError(errMessage(e, "Failed to delete"));
      setConfirm(false);
    }
  }
  return (
    <tr className="border-b border-neutral/50 last:border-0">
      <td className="min-w-32 break-words font-medium">{w.name}</td>
      <td>{w.kind}</td>
      <td className="text-base-content/70">{w.owner || "—"}</td>
      <td className="text-base-content/70 max-lg:hidden">{w.environment || "—"}</td>
      <td className="text-right text-base-content/60 max-lg:hidden">{new Date(w.createdAt).toLocaleDateString()}</td>
      <td className="text-right">
        {confirm ? (
          <span className="inline-flex gap-2">
            <Button type="button" variant="danger" size="touch" aria-label={`Confirm delete workload ${w.name}`} onClick={remove} disabled={del.isPending}>Confirm delete</Button>
            <Button type="button" variant="ghost" size="touch" aria-label={`Cancel deleting workload ${w.name}`} onClick={() => setConfirm(false)}>Cancel</Button>
          </span>
        ) : (
          <Button type="button" variant="ghost" size="touch" aria-label={`Delete workload ${w.name}`} onClick={() => setConfirm(true)}>Delete</Button>
        )}
        {error && <div role="alert" className="text-xs text-error" data-testid="ai-gateway-error">{error}</div>}
      </td>
    </tr>
  );
}

function RegisterForm() {
  const create = useCreateAIWorkload();
  const [name, setName] = useState("");
  const [kind, setKind] = useState<AIWorkloadKind>("application");
  const [owner, setOwner] = useState("");
  const [environment, setEnvironment] = useState("");
  const [error, setError] = useState<string | null>(null);
  async function submit() {
    setError(null);
    try {
      await create.mutateAsync({ name: name.trim(), kind, owner: owner.trim(), environment: environment.trim() });
      setName(""); setOwner(""); setEnvironment("");
    } catch (e) {
      setError(errMessage(e, "Failed to register"));
    }
  }
  return (
    <form className="grid gap-3 border-t border-neutral p-4 sm:grid-cols-2 lg:grid-cols-5" data-testid="ai-workload-form"
      onSubmit={(e) => { e.preventDefault(); void submit(); }}>
      <label className="flex flex-col gap-1 text-sm lg:col-span-2">Name
        <input className={inputClass} value={name} maxLength={200} placeholder="checkout-agent" onChange={(e) => setName(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Kind
        <select className={inputClass} value={kind} onChange={(e) => setKind(e.target.value as AIWorkloadKind)}>
          <option value="application">application</option>
          <option value="agent">agent</option>
          <option value="runner">runner</option>
        </select>
      </label>
      <label className="flex flex-col gap-1 text-sm">Owner
        <input className={inputClass} value={owner} maxLength={200} placeholder="team-payments" onChange={(e) => setOwner(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Environment
        <input className={inputClass} value={environment} maxLength={200} placeholder="prod" onChange={(e) => setEnvironment(e.target.value)} />
      </label>
      <div className="sm:col-span-2 lg:col-span-5 flex items-center gap-3">
        <Button type="submit" variant="primary" size="touch" disabled={create.isPending || name.trim() === ""}>Register</Button>
        {error && <span role="alert" className="text-xs text-error" data-testid="ai-gateway-error">{error}</span>}
      </div>
    </form>
  );
}
