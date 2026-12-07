"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import type { AIPolicy } from "@/lib/api-types";

const inputClass =
  "h-11 w-full rounded-lg border border-neutral bg-base-100 px-3 text-sm focus-visible:outline-2 focus-visible:outline-primary";

function num(v: string): number | undefined {
  const n = Number(v);
  return v.trim() === "" || !Number.isFinite(n) ? undefined : n;
}

// One form for create and edit. The fields start from `value`; a caller that
// loads the value later remounts the form with a `key`.
// Empty fields mean "no limit"; the gateway,
// not the hub, enforces whatever is set. Budgets are monthly, in USD, and a
// request already running when the limit is reached may finish past it.
export function AIPolicyForm({
  value, onSubmit, submitLabel, pending, inline,
}: { value: AIPolicy; onSubmit: (p: AIPolicy) => void; submitLabel: string; pending?: boolean; inline?: boolean }) {
  const [models, setModels] = useState(value.allowedModels.join(", "));
  const [budget, setBudget] = useState(value.monthlyBudgetUsd?.toString() ?? "");
  const [rpm, setRpm] = useState(value.requestsPerMinute?.toString() ?? "");
  const [tpm, setTpm] = useState(value.tokensPerMinute?.toString() ?? "");
  function submit() {
    onSubmit({
      allowedModels: models.split(",").map((m) => m.trim()).filter(Boolean),
      monthlyBudgetUsd: num(budget),
      requestsPerMinute: num(rpm),
      tokensPerMinute: num(tpm),
    });
  }
  return (
    <div className={inline ? "grid gap-3 sm:grid-cols-4" : "grid gap-3 sm:grid-cols-2"} data-testid="ai-policy-form">
      <label className="flex flex-col gap-1 text-sm sm:col-span-2">Allowed models
        <input className={inputClass} value={models} placeholder="gpt-4o-mini, claude-sonnet-4-5 (empty = any)" onChange={(e) => setModels(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Monthly budget (USD)
        <input className={inputClass} inputMode="decimal" value={budget} placeholder="no limit" onChange={(e) => setBudget(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Requests / minute
        <input className={inputClass} inputMode="numeric" value={rpm} placeholder="no limit" onChange={(e) => setRpm(e.target.value)} />
      </label>
      <label className="flex flex-col gap-1 text-sm">Tokens / minute
        <input className={inputClass} inputMode="numeric" value={tpm} placeholder="no limit" onChange={(e) => setTpm(e.target.value)} />
      </label>
      <div className="flex items-end">
        <Button type="button" variant="primary" size="sm" className="max-lg:h-11 max-lg:px-3" onClick={submit} disabled={pending}>{submitLabel}</Button>
      </div>
    </div>
  );
}
