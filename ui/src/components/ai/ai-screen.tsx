"use client";

import { useState } from "react";
import { Tabs } from "@/components/ui/tabs";
import { useAIGateway } from "@/hooks/use-capabilities";
import { AIUsageView } from "./ai-usage-view";
import { AIWorkloadsTab } from "./ai-workloads-tab";
import { AIAccessTab } from "./ai-access-tab";

type Tab = "usage" | "workloads" | "access";

// AI observability, and — when this install runs the bundled gateway —
// its management. The Usage view is unchanged for every install; the two
// management tabs exist only under capabilities.aiGateway, so a
// telemetry-only install never sees controls its hub would 404.
export function AIScreen() {
  const gateway = useAIGateway();
  const [tab, setTab] = useState<Tab>("usage");
  if (!gateway) return <AIUsageView />;
  return (
    <div className="flex flex-col gap-5">
      <Tabs<Tab>
        className="[&_[role=tab]]:min-h-11"
        items={[
          { value: "usage", label: "Usage" },
          { value: "workloads", label: "Workloads" },
          { value: "access", label: "Access & budgets" },
        ]}
        value={tab}
        onChange={setTab}
      />
      <div data-testid="ai-tabs" hidden />
      {tab === "usage" && <AIUsageView />}
      {tab === "workloads" && <AIWorkloadsTab />}
      {tab === "access" && <AIAccessTab />}
    </div>
  );
}
