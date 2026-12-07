"use client";

import { useId, useState } from "react";
import { Button } from "@/components/ui/button";
import type { AIPolicy } from "@/lib/api-types";

export const inputClass =
  "h-11 w-full rounded-lg border border-neutral bg-base-100 px-3 text-sm focus-visible:outline-2 focus-visible:outline-primary aria-[invalid=true]:border-error";

// An empty field means "no limit" (or "never" for an expiry). Anything else
// must be a plain non-negative number: "abc", "$5" or "10 USD" is refused,
// never read as "no limit" — a budget silently dropped is the worst failure
// this form can have.
export function parseLimit(
  raw: string,
  opts: { integer?: boolean; min?: number } = {},
): { value?: number; error?: string } {
  const v = raw.trim();
  if (v === "") return {};
  const re = opts.integer ? /^\d+$/ : /^\d+(\.\d+)?$/;
  if (!re.test(v)) {
    return { error: opts.integer ? "Enter a whole number, or leave empty." : "Enter a number such as 25 or 12.5, or leave empty." };
  }
  const n = Number(v);
  if (!Number.isFinite(n)) return { error: "Enter a smaller number." };
  if (opts.min !== undefined && n < opts.min) return { error: `Must be at least ${opts.min}, or leave empty.` };
  return { value: n };
}

export function Field({
  label, error, children,
}: { label: string; error?: string; children: (a: { id: string; "aria-invalid": boolean; "aria-describedby"?: string }) => React.ReactNode }) {
  const id = useId();
  const errId = `${id}-err`;
  return (
    <div className="flex flex-col gap-1 text-sm">
      <label htmlFor={id}>{label}</label>
      {children({ id, "aria-invalid": !!error, "aria-describedby": error ? errId : undefined })}
      {error && <p id={errId} role="alert" className="text-xs text-error" data-testid="ai-field-error">{error}</p>}
    </div>
  );
}

type Errors = Partial<Record<"budget" | "rpm" | "tpm", string>>;

// One form for create and edit. The fields start from `value`; a caller that
// loads the value later remounts the form with a `key`. Empty fields mean "no
// limit"; the gateway, not the hub, enforces whatever is set. Budgets are
// monthly, in USD, and a request already running when the limit is reached may
// finish past it. An invalid value blocks the submit and is reported on its
// field.
export function AIPolicyForm({
  value, onSubmit, submitLabel, pending, inline, extraError,
}: { value: AIPolicy; onSubmit: (p: AIPolicy) => void; submitLabel: string; pending?: boolean; inline?: boolean; extraError?: () => boolean }) {
  const [models, setModels] = useState(value.allowedModels.join(", "));
  const [budget, setBudget] = useState(value.monthlyBudgetUsd?.toString() ?? "");
  const [rpm, setRpm] = useState(value.requestsPerMinute?.toString() ?? "");
  const [tpm, setTpm] = useState(value.tokensPerMinute?.toString() ?? "");
  const [errors, setErrors] = useState<Errors>({});
  function clear(k: keyof Errors) {
    setErrors((e) => (e[k] ? { ...e, [k]: undefined } : e));
  }
  function submit() {
    const b = parseLimit(budget);
    const r = parseLimit(rpm, { integer: true });
    const t = parseLimit(tpm, { integer: true });
    const next: Errors = { budget: b.error, rpm: r.error, tpm: t.error };
    setErrors(next);
    const extraBad = extraError ? extraError() : false;
    if (b.error || r.error || t.error || extraBad) return;
    onSubmit({
      allowedModels: models.split(",").map((m) => m.trim()).filter(Boolean),
      monthlyBudgetUsd: b.value,
      requestsPerMinute: r.value,
      tokensPerMinute: t.value,
    });
  }
  return (
    <div className={inline ? "grid gap-3 sm:grid-cols-4" : "grid gap-3 sm:grid-cols-2"} data-testid="ai-policy-form">
      <div className="sm:col-span-2">
        <Field label="Allowed models">
          {(a) => <input {...a} className={inputClass} value={models} placeholder="gpt-4o-mini, claude-sonnet-4-5 (empty = any)" onChange={(e) => setModels(e.target.value)} />}
        </Field>
      </div>
      <Field label="Monthly budget (USD)" error={errors.budget}>
        {(a) => <input {...a} className={inputClass} inputMode="decimal" value={budget} placeholder="no limit" onChange={(e) => { setBudget(e.target.value); clear("budget"); }} />}
      </Field>
      <Field label="Requests / minute" error={errors.rpm}>
        {(a) => <input {...a} className={inputClass} inputMode="numeric" value={rpm} placeholder="no limit" onChange={(e) => { setRpm(e.target.value); clear("rpm"); }} />}
      </Field>
      <Field label="Tokens / minute" error={errors.tpm}>
        {(a) => <input {...a} className={inputClass} inputMode="numeric" value={tpm} placeholder="no limit" onChange={(e) => { setTpm(e.target.value); clear("tpm"); }} />}
      </Field>
      <div className="flex items-end">
        <Button type="button" variant="primary" size="touch" onClick={submit} disabled={pending}>{submitLabel}</Button>
      </div>
    </div>
  );
}
