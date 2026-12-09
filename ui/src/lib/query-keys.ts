// Query-key convention: [project, signal, scope, filters] — the project
// (tenant) LEADS every data key so switching projects can never serve
// another project's cached data (agent_docs/ui_patterns.md). Instance-global
// keys (status, projects) carry no project element. systemStatus USED to be one
// of them; it now returns the selected project's usage alongside the
// instance-wide health, so it leads with the project like any other data key.

export interface TimeParams {
  start: string;
  end: string;
}

export const queryKeys = {
  status: ["status"] as const,
  // Instance-wide health AND the selected project's usage come back together,
  // so this key is project-scoped: without it, switching projects would serve
  // the previous project's footprint from cache.
  systemStatus: (p: string) => [p, "system", "status"] as const,
  projects: ["projects"] as const,
  capabilities: ["capabilities"] as const,
  // The role/permission matrix — instance-global, like capabilities, and
  // changes only when the hub's routing does.
  permissions: ["auth", "permissions"] as const,
  // Sign-in methods this install offers (local/oidc) + forceSSO — the same
  // answer the login page reads, reused here to gate the OIDC mapping panel.
  authConfig: ["auth", "config"] as const,
  services: (p: string, t: TimeParams, includeAux?: boolean) =>
    [p, "services", "list", { ...t, includeAux }] as const,
  serviceMap: (p: string, t: TimeParams, includeAux?: boolean) =>
    [p, "service-map", { ...t, includeAux }] as const,
  meshProxies: (p: string, t: TimeParams) =>
    [p, "mesh", "proxies", { ...t }] as const,
  costWorkloads: (p: string, t: TimeParams) =>
    [p, "cost", "workloads", { ...t }] as const,
  costNodes: (p: string, t: TimeParams) =>
    [p, "cost", "nodes", { ...t }] as const,
  aiModels: (p: string, t: TimeParams, service?: string) =>
    [p, "ai", "models", { ...t, service }] as const,
  aiCallers: (p: string, t: TimeParams, service?: string) =>
    [p, "ai", "callers", { ...t, service }] as const,
  aiTools: (p: string, t: TimeParams, service?: string) =>
    [p, "ai", "tools", { ...t, service }] as const,
  aiGateway: (p: string) => [p, "ai", "gateway"] as const,
  aiWorkloads: (p: string) => [p, "ai", "workloads"] as const,
  aiGatewayKeys: (p: string, workloadId: string) =>
    [p, "ai", "workloads", workloadId, "keys"] as const,
  aiGatewayPolicy: (p: string, workloadId: string, keyId: string) =>
    [p, "ai", "workloads", workloadId, "keys", keyId, "policy"] as const,
  aiWorkloadUsage: (p: string, workloadId: string) =>
    [p, "ai", "workloads", workloadId, "usage"] as const,
  meshControlPlane: (p: string, t: TimeParams) =>
    [p, "mesh", "control-plane", { ...t }] as const,
  meshNamespaces: (p: string, t: TimeParams) =>
    [p, "mesh", "namespaces", { ...t }] as const,
  meshSecurity: (p: string, t: TimeParams) =>
    [p, "mesh", "security", { ...t }] as const,
  meshWorkloadRequests: (p: string, t: TimeParams, namespace: string, name: string) =>
    [p, "mesh", "workloads", namespace, name, "requests", { ...t }] as const,
  // Configuration is cluster state, not a time series: the key carries no
  // window, so changing the range does not refetch objects that cannot differ.
  meshConfig: (p: string, kind?: string, namespace?: string, name?: string) =>
    [p, "mesh", "config", { kind, namespace, name }] as const,
  meshWorkloads: (p: string, t: TimeParams, namespace?: string, mode?: string) =>
    [p, "mesh", "workloads", { ...t, namespace, mode }] as const,
  meshWorkload: (p: string, t: TimeParams, namespace: string, name: string) =>
    [p, "mesh", "workload", { ...t, namespace, name }] as const,
  meshWorkloadLogs: (
    p: string,
    t: TimeParams,
    namespace: string,
    name: string,
    filters: Record<string, string | undefined>,
  ) => [p, "mesh", "workload", namespace, name, "logs", { ...t, ...filters }] as const,
  // What a waypoint serves is cluster state, like configuration: no window.
  meshWaypoint: (p: string, namespace: string, name: string) =>
    [p, "mesh", "waypoint", { namespace, name }] as const,
  traceOverview: (
    p: string,
    t: TimeParams,
    service?: string,
    includeAux?: boolean,
  ) => [p, "traces", "overview", { ...t, service, includeAux }] as const,
  traces: (
    p: string,
    t: TimeParams,
    filters: Record<string, string | number | boolean | undefined>,
  ) => [p, "traces", "search", { ...t, ...filters }] as const,
  trace: (p: string, traceId: string) =>
    [p, "traces", "detail", traceId] as const,
  breakdown: (
    p: string,
    t: TimeParams,
    filters: Record<string, string | number | boolean | undefined>,
  ) => [p, "traces", "breakdown", { ...t, ...filters }] as const,
  heatmap: (
    p: string,
    t: TimeParams,
    filters: Record<string, string | number | boolean | undefined>,
  ) => [p, "traces", "heatmap", { ...t, ...filters }] as const,
  red: (p: string, t: TimeParams, service?: string, includeAux?: boolean) =>
    [p, "metrics", "red", { ...t, service, includeAux }] as const,
  profiledServices: (p: string, t: TimeParams) =>
    [p, "profiles", "services", t] as const,
  flamegraph: (p: string, t: TimeParams, service: string) =>
    [p, "profiles", "flamegraph", { ...t, service }] as const,
  tags: (p: string, t: TimeParams) => [p, "tags", t] as const,
  podConnections: (p: string, t: TimeParams, node?: string) => [p, "infra", "pod-connections", { ...t, node }] as const,
  infraNodes: (p: string, t: TimeParams) => [p, "infra", "nodes", t] as const,
  zoneTraffic: (p: string, t: TimeParams) =>
    [p, "network", "zones", t] as const,
  infraPods: (p: string, t: TimeParams, node?: string) =>
    [p, "infra", "pods", { ...t, node }] as const,
  agents: (p: string, windowSec?: number) =>
    [p, "agents", { windowSec }] as const,
  logs: (
    p: string,
    t: TimeParams,
    filters: Record<string, string | number | readonly string[] | undefined>,
  ) => [p, "logs", "search", { ...t, ...filters }] as const,
  logServices: (p: string, t: TimeParams) => [p, "logs", "services", t] as const,
  serviceLogs: (
    p: string,
    t: TimeParams,
    service: string,
    filters: Record<string, string | undefined>,
  ) => [p, "logs", "service", service, { ...t, ...filters }] as const,
  traceLogs: (p: string, traceId: string) =>
    [p, "logs", "trace", traceId] as const,
  errorIssues: (
    p: string,
    t: TimeParams,
    filters: Record<string, string | undefined>,
  ) => [p, "errors", "issues", { ...t, ...filters }] as const,
  errorStats: (
    p: string,
    t: TimeParams,
    filters: Record<string, string | undefined>,
  ) => [p, "errors", "stats", { ...t, ...filters }] as const,
  errorIssue: (p: string, fingerprint: string) =>
    [p, "errors", "issue", fingerprint] as const,
  errorIssueEvents: (p: string, fingerprint: string) =>
    [p, "errors", "events", fingerprint] as const,
  errorIssueHistogram: (p: string, fingerprint: string, t: TimeParams) =>
    [p, "errors", "histogram", fingerprint, t] as const,
  healthGroups: (p: string, t: TimeParams, includeAux?: boolean) =>
    [p, "health", "groups", { ...t, includeAux }] as const,
  // Group DEFINITIONS, as opposed to healthGroups (their current health).
  // Instance-global (no project element): a group is an install-level way of
  // slicing services, the same for every project.
  serviceGroups: ["service-groups"] as const,
  rates: ["rates"] as const,
  alerts: (p: string) => [p, "alerts", "list"] as const,
  alertRules: (p: string) => [p, "alerts", "rules"] as const,
  // Green (module green). Summary is windowed; budgets are always the current
  // UTC calendar month, so their key carries no time.
  greenSummary: (p: string, t: TimeParams) =>
    [p, "green", "summary", t] as const,
  greenBudgets: (p: string) => [p, "green", "budgets"] as const,
  // Channels are instance-global delivery endpoints (no project element,
  // like systemStatus) — the notification payload carries the tenant.
  alertChannels: ["alerts", "channels"] as const,
  // Ingest keys are scoped to a project (they authenticate that project's
  // telemetry), so the project leads the key like any per-project data key.
  ingestKeys: (p: string) => [p, "ingest-keys"] as const,
  // The collection overlay drives the release-wide sensor DaemonSet, so it is
  // instance-global (no project element, like alertChannels).
  collectionOverlay: ["collection", "overlay"] as const,
  // The merged OIDC group→role mapping (chart config + DB overlay) — drives
  // SSO grants for every project, so instance-global like alertChannels.
  oidcMapping: ["auth", "oidc", "mapping"] as const,
  // Personal API tokens — the hub scopes the list to the caller, so the key
  // carries no user element; a sign-in change clears the whole cache anyway.
  apiTokens: ["auth", "tokens"] as const,
  oauthGrants: ["auth", "oauth-grants"] as const,
};
