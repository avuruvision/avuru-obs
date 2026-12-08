"use client";

import { useCallback, useEffect, useMemo, useSyncExternalStore } from "react";
import { usePathname, useSearchParams } from "next/navigation";

// Filter/selection state lives in the URL (shareable links are a product
// feature — agent_docs/ui_patterns.md). Detail views use query params, never
// dynamic routes (static export).
//
// Writes go through native history.replaceState (Next syncs useSearchParams
// from it), NOT router.replace: in the static export the router transition can
// refuse to commit a query-only change and re-syncs the old URL, and its
// searchParams snapshot can go stale. window.location.search is ground truth.
//
// Next syncs useSearchParams from that replaceState inside a transition, which
// commits AFTER the discrete re-render of the click that wrote it (Next 16.5
// widened the gap). A controlled input derived from get() is then reset to its
// old value for a frame, and Playwright's check()/uncheck() rightly reports
// "Clicking the checkbox did not change its state". So the write is also held
// in a tiny module-level store, applied synchronously (a setState-equivalent
// in the click's own render), and dropped once Next's searchParams catch up.
let pending: string | null = null;
const listeners = new Set<() => void>();

function setPending(next: string | null) {
  if (pending === next) return;
  pending = next;
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}

export function useURLState() {
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const override = useSyncExternalStore(
    subscribe,
    () => pending,
    () => null,
  );

  // Next's snapshot moved (our write landed, or a navigation replaced the
  // URL): it is the truth again.
  useEffect(() => setPending(null), [searchParams]);

  const current = useMemo(
    () => (override === null ? searchParams : new URLSearchParams(override)),
    [override, searchParams],
  );

  const get = useCallback(
    (key: string) => current.get(key) ?? undefined,
    [current],
  );

  const setMany = useCallback(
    (entries: Record<string, string | undefined>) => {
      const params = new URLSearchParams(window.location.search);
      for (const [k, v] of Object.entries(entries)) {
        if (v === undefined || v === "") params.delete(k);
        else params.set(k, v);
      }
      const qs = params.toString();
      window.history.replaceState(null, "", qs ? `${pathname}?${qs}` : pathname);
      setPending(qs);
    },
    [pathname],
  );

  return { get, setMany };
}
