"use client";

import { useState } from "react";
import { KeyRound } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import type { CreatedAIGatewayKey } from "@/lib/api-types";
import { useAIGatewayKeys, useAIGatewayStatus, useAIWorkloadUsage, useAIWorkloads } from "@/hooks/use-ai-gateway";
import { IssueKeyForm, KeyRow, KeyStateBadge, RevealPanel } from "./ai-key-panel";
import { ReadError } from "./ai-workloads-tab";

const selectClass =
  "h-11 w-full rounded-lg border border-neutral bg-base-100 px-3 text-sm focus-visible:outline-2 focus-visible:outline-primary sm:max-w-sm";

// Keys, policies and gateway-accounted spend for one workload at a time.
// "Gateway-accounted" is the gateway's own number — labelled apart from the
// estimate the Usage tab computes from declared rates, and from anything RTK
// reports; three numbers, three labels.
export function AIAccessTab() {
  const workloads = useAIWorkloads();
  const status = useAIGatewayStatus();
  const [workloadId, setWorkloadId] = useState<string>("");
  const keys = useAIGatewayKeys(workloadId || null);
  const usage = useAIWorkloadUsage(workloadId || null);
  const [revealed, setRevealed] = useState<CreatedAIGatewayKey | null>(null);
  const rows = keys.data?.keys ?? [];
  return (
    <div className="flex flex-col gap-5">
      <label className="flex flex-col gap-1 text-sm">Workload
        <select className={selectClass} value={workloadId} onChange={(e) => { setWorkloadId(e.target.value); setRevealed(null); }}>
          <option value="">Choose a workload…</option>
          {(workloads.data?.workloads ?? []).map((w) => <option key={w.id} value={w.id}>{w.name} · {w.kind}</option>)}
        </select>
      </label>
      {workloadId && (
        <Card className="overflow-hidden">
          <CardHeader className="flex-wrap gap-x-4 gap-y-1">
            <CardTitle><span className="inline-flex items-center gap-2"><KeyRound className="h-4 w-4 text-base-content/60" aria-hidden />Gateway keys</span></CardTitle>
            <span className="text-xs text-muted">the raw key is shown once · budgets are enforced by the gateway, not the hub</span>
          </CardHeader>
          <div className="flex flex-col gap-3 border-t border-neutral p-4">
            {revealed && <RevealPanel created={revealed} inferenceUrl={status.data?.inferenceUrl} onDone={() => setRevealed(null)} />}
            {keys.isError ? (
              <ReadError error={keys.error} fallback="Could not load the keys." />
            ) : keys.isLoading ? null : rows.length === 0 ? (
              <p className="text-xs text-base-content/45">No keys yet. Issue one below.</p>
            ) : (
              <ul className="flex flex-col divide-y divide-neutral rounded-lg border border-neutral" data-testid="ai-keys">
                {rows.map((k) => <KeyRow key={k.id} k={k} workloadId={workloadId} onCreated={setRevealed} />)}
              </ul>
            )}
            <IssueKeyForm workloadId={workloadId} onCreated={setRevealed} />
          </div>
          <div className="border-t border-neutral p-4">
            <h3 className="text-xs font-semibold uppercase tracking-wider text-muted">Gateway-accounted spend this month</h3>
            {usage.isError ? (
              <div className="mt-1"><ReadError error={usage.error} fallback="Could not read the spend." /></div>
            ) : usage.isLoading ? null : (usage.data?.keys ?? []).length === 0 ? (
              <p className="mt-1 text-xs text-base-content/45">No active keys.</p>
            ) : (
              <ul className="mt-2 flex flex-col gap-1 text-sm" data-testid="ai-usage">
                {usage.data!.keys.map((u) => (
                  <li key={u.keyId} className="flex flex-wrap justify-between gap-2">
                    <span className="flex min-w-0 flex-wrap items-center gap-1.5"><span className="min-w-0 break-words">{u.name}</span>{u.expired && <KeyStateBadge k={{ state: "active", expired: true }} />}</span>
                    {u.error ? <span className="min-w-0 break-words text-xs text-error" data-testid="ai-usage-error">Spend unavailable: {u.error}</span>
                      : <span className="font-mono">{u.spentUsd.toFixed(4)} USD{u.budgetUsd !== undefined ? ` of ${u.budgetUsd} USD` : ""}</span>}
                  </li>
                ))}
              </ul>
            )}
            <p className="mt-2 text-xs text-base-content/60">The gateway&apos;s own accounting. A request already running when a budget is reached may finish past it; the overrun shows here. This figure can trail the gateway&apos;s own enforcement by a few seconds, so a refusal may arrive before the spend does.</p>
          </div>
        </Card>
      )}
    </div>
  );
}
