// Hand-written M1 mirror of the hub API DTOs (hub/internal/api/dto.go).
// Replaced by proto/buf codegen in a follow-up — keep field names in sync.

// Signal families this install runs. Mirrors the Go registry in
// hub/internal/modules — keep the wire names in sync. `core` (service map,
// traces, RED) is always present.
export type ModuleName =
  | "core"
  | "logs"
  | "infra-metrics"
  | "profiling"
  | "error-tracking"
  | "service-health"
  | "alerting"
  | "mesh"
  | "mesh-config"
  | "green"
  | "cost"
  | "ai"
  | "mcp";

export interface CapabilitiesResponse {
  version: string;
  modules: ModuleName[];
  // Whether /api/v1/collection/overlay is live (chart flag
  // collection.runtimeControl.enabled). Absent on hubs predating the flag —
  // treat as false.
  collectionRuntimeControl?: boolean;
  // Whether the gateway management routes exist (aiGateway.enabled + ai module).
  aiGateway?: boolean;
}

export interface ServiceStats {
  name: string;
  spanCount: number;
  ratePerSec: number;
  errorRate: number;
  p50Ms: number;
  p95Ms: number;
  p99Ms: number;
  // Energy overlay (module green): the service map stamps these only when the
  // green module is active; omitted (omitempty) otherwise — a non-green install
  // returns a byte-identical service shape.
  wh?: number;
  gco2e?: number;
  // "transport" when the hub classified this workload as infrastructure that
  // carries other services' traffic; "virtual" when the node is a dependency
  // that sends no telemetry of its own and was derived from its callers' exit
  // spans. Absent for applications, so a cluster with neither returns the shape
  // it always did.
  role?: string; // "transport" | "virtual"
  // NOTE: the map renderer also synthesizes role "peer" client-side for an edge
  // endpoint it could not resolve to a service (lib/map-peers.ts). The hub never
  // sends it — it is a statement about what the RENDERER could not resolve.
  // What a virtual target actually is. Only ever set beside role "virtual".
  kind?: string; // "database" | "cache" | "queue"
  // Where the workload lives — k8s.namespace.name, or service.namespace for a
  // pure-SDK app that declares one. Stamped by the service map only, and absent
  // when the service declares neither, which the map draws as "no boundary".
  namespace?: string;
}

export interface ServicesResponse {
  services: ServiceStats[];
}

export interface ServiceEdge {
  source: string;
  target: string;
  calls: number;
  errorCount: number;
  errorRate: number;
  bytes?: number; // network flow bytes (flow/both edges)
  provenance?: string; // "trace" | "flow" | "both"
  rttMs?: number; // OBI TCP RTT p95 (network-health edges)
  failedConnections?: number; // OBI failed/reset TCP connections
  retransmits?: number; // OBI TCP retransmits — packet loss on the link
  // Client-side latency for this call path — what the CALLER experienced
  // (network + queueing + callee work). Absent on flow-derived edges, which
  // have no span to measure: treat absent as "not measured", never as 0.
  p50Ms?: number;
  p95Ms?: number;
  // The mesh proxies / gateways this dependency was recovered across. Present
  // only on edges the hub reconstructed by walking a trace's parent chain over
  // the transport hops — see design/2026-08-25-transport-hop-collapse.md.
  viaTransport?: string[];
  // How much of `calls` / `errorCount` crossed a proxy. Subtract to get the
  // directly-observed remainder when the hops are being drawn themselves.
  collapsedCalls?: number;
  collapsedErrorCount?: number;
  // The mutual-TLS share of this edge as the destination's proxy reported it,
  // and the plaintext calls it counted. Stamped only when the data plane was
  // read and reported this pair: absent is "not measured", and a measured 0 is
  // the finding — so the two must never be folded into one another.
  mtlsShare?: number;
  plaintextCalls?: number;
}

// One mesh proxy or gateway: its own RED, plus the call volume it carries.
// callsIn/callsOut are separate on purpose — traffic arriving with none leaving
// is a proxy failing to forward, which its own error rate need not show.
export interface MeshProxy {
  name: string;
  // Where the workload runs, and which kind of proxy it is. Both are absent
  // when unresolved rather than defaulted — a role guessed wrong is read as a
  // fact, and "default" is a real namespace someone may actually be using.
  namespace?: string;
  // A plain string, not a union: a hub predating this sends none, and a role
  // added later must not break the build. Unknown values render verbatim.
  role?: string;
  ratePerSec: number;
  errorRate: number;
  p50Ms: number;
  p95Ms: number;
  callsIn: number;
  callsOut: number;
  // Measured on the wire by the flow metrics, and absent entirely on an install
  // that does not collect them. Optional because "not measured" and "zero" are
  // different answers and only one of them is a number.
  bytesIn?: number;
  bytesOut?: number;
  rttMs?: number;
  failedConnections?: number;
  retransmits?: number;
  // What the proxy's own counters said about traffic addressed TO it, from the
  // data-plane scrape. Optional for the same reason as the bytes: a proxy the
  // scrape did not report is a gap, not a fully encrypted one.
  mtlsShare?: number;
  plaintextUnits?: number;
  // ztunnel rows only: what the node proxies carry, what they have been told
  // about and not yet wired, and how often their control-plane stream was cut.
  // Fleet totals stamped on every ztunnel row.
  activeWorkloads?: number;
  pendingWorkloads?: number;
  xdsTerminations?: number;
}

export interface MeshProxiesResponse {
  proxies: MeshProxy[];
}

// Control-plane health. `available` leads because every number after it is
// meaningless without it: a control plane nobody scrapes reports zero rejected
// configs, which reads as perfect health.
export interface MeshControlPlane {
  available: boolean;
  // Why it is silent, when it is. "unconfigured" (nothing is scraping),
  // "unreachable" (scraped, no answer), "unrecognised" (answered, nothing we
  // read came back) or "ok". A plain string, not a union: a hub predating this
  // sends none at all, and a future state must not break the build.
  state?: string;
  // The control plane whose metrics were recognised ("istio"). Absent when
  // nothing was — including when something answered and was not understood.
  kind?: string;
  reason?: string;
  lastSeen?: string;
  connectedProxies?: number;
  pushes?: number;
  rejectedConfigs?: number;
  convergenceP95Ms?: number;
  // From a widened scrape keep-list, so absent on an install running an older
  // chart — which is healthy, not broken. Rendered only when present: a
  // "0 write timeouts" from a scrape that never collected them would be the
  // same reassuring lie the whole card exists to avoid.
  pushP95Ms?: number;
  writeTimeouts?: number;
  configEvents?: number;
  // Listener conflicts: configuration istiod could not program because two
  // pieces of it claim the same listener. Queue p95: how long a push waited
  // before being sent — the third place a slow push can be, after the send and
  // the ack. Optional for the same reason as the trio above.
  listenerConflicts?: number;
  queueP95Ms?: number;
}

// One namespace's mesh membership, read from LABELS rather than traffic — which
// is why a namespace with no telemetry at all still has a row here.
export interface MeshNamespace {
  name: string;
  // "ambient", "sidecar", or absent for out of mesh. Absent is a real answer.
  dataplaneMode?: string;
  waypoint?: string;
  // Only sent when it differs from the namespace's own name.
  waypointNamespace?: string;
  // Effective PeerAuthentication mode. Absent means no policy applies and the
  // mesh default governs — which the hub did not read and will not guess.
  mtlsMode?: string;
  // Which scope decided it — "namespace" or "mesh" — and the policy by name,
  // so a row can say where its mode came from rather than just what it is.
  mtlsSource?: string;
  mtlsPolicy?: string;
  services: number;
  // How many workloads the namespace runs and how many the mesh actually has.
  // Both absent when pods could not be read: a 0/0 would read as an empty
  // namespace, which is not what "could not look" means.
  workloads?: number;
  enrolled?: number;
  errors: number;
  warnings: number;
}

export interface MeshNamespacesResponse {
  // Leads for the same reason `available` leads on the control plane: every row
  // below is meaningless if the cluster could not be read.
  state: string;
  reason?: string;
  syncedAt?: string;
  missingKinds?: string[];
  truncated?: boolean;
  // Pods are capped on their own; when the cap hit, the checks that need every
  // pod did not run and checksSkipped says so in words.
  podsTruncated?: boolean;
  checksSkipped?: string;
  kinds?: MeshKindSync[];
  namespaces: MeshNamespace[];
}

// One problem with one configuration object. message says what is wrong, hint
// says what to do — separate because a finding that only states the problem
// sends the reader looking.
export interface MeshFinding {
  code: string;
  severity: string;
  message: string;
  hint?: string;
  // The object the finding is ABOUT, when that differs from the one it was
  // found on — the Service a route cannot reach, so it can be searched for.
  ref?: string;
}

export interface MeshConfigObject {
  kind: string;
  namespace?: string;
  name: string;
  // Sent only for a single-object request; a list never carries specs.
  spec?: Record<string, unknown>;
  findings?: MeshFinding[];
}

export interface MeshConfigResponse {
  state: string;
  reason?: string;
  missingKinds?: string[];
  truncated?: boolean;
  objects: MeshConfigObject[];
}

// What one proxy reported about one workload's traffic. Units are requests plus
// connections; mtlsShare is absent when nothing was classified — 0/0 is not 0%.
export interface MeshObserved {
  reporter: string;
  mtls: number;
  plaintext: number;
  unknown: number;
  requests: number;
  connections: number;
  mtlsShare?: number;
}

export interface MeshCaller {
  namespace: string;
  name: string;
  units: number;
}

// One workload's declared policy beside what its proxy observed, and the
// verdict drawn from the two. Every optional field is absent when its half was
// not read: no `observed` means no proxy reported it, no `declaredMode` means
// no policy the cluster knows of — and neither is rendered as the other.
export interface MeshWorkloadPosture {
  namespace: string;
  name: string;
  // The traced service name, when the workload has one, so a row can link to
  // the same page the map does.
  service?: string;
  observed?: MeshObserved;
  declaredMode?: string;
  declaredScope?: string;
  // A plain string, not a union: a verdict added later must not break the
  // build. Unknown values fall to the neutral badge.
  posture: string;
  plaintextCallers?: MeshCaller[];
  findings?: MeshFinding[];
}

export interface MeshEdgeSecurity {
  sourceNamespace: string;
  source: string;
  targetNamespace: string;
  target: string;
  reporter: string;
  mtls: number;
  plaintext: number;
  unknown: number;
  mtlsShare?: number;
}

export interface MeshTargets {
  up: number;
  total: number;
  down?: string[];
}

// Leads with `available`, as the control plane does: a data plane nobody
// scrapes reports zero plaintext, which reads as a fully encrypted mesh — the
// exact lie the screen exists to prevent.
export interface MeshSecurityResponse {
  available: boolean;
  state: string;
  reason?: string;
  lastSeen?: string;
  targets?: MeshTargets;
  // Whether the configuration half was read at all. False makes every posture
  // observed-only, and no row carries a declared mode.
  declared: boolean;
  workloads: MeshWorkloadPosture[];
  edges: MeshEdgeSecurity[];
  // Every posture finding, flat, so a screen can lead with what needs attention.
  findings: MeshFinding[];
}

export interface MeshResponseFlag {
  flag: string;
  requests: number;
  // The proxy's reason in words. Absent for a flag this product does not know,
  // which passes through verbatim rather than being dropped.
  meaning?: string;
}

export interface MeshDestinationVersion {
  version: string;
  requests: number;
}

export interface MeshCallerOutcome {
  namespace: string;
  name: string;
  requests: number;
  errors5xx: number;
}

// One workload's requests as its proxy counted them, by the dimensions no
// application span carries. `measured` says only whether THIS workload had
// series; whether the data plane is read at all is the security view's to say.
export interface MeshWorkloadRequests {
  measured: boolean;
  reason?: string;
  reporter?: string;
  responseFlags: MeshResponseFlag[];
  destinationVersions: MeshDestinationVersion[];
  callers: MeshCallerOutcome[];
  // Always present: the per-upstream counters a reader would look for next are
  // not collected by a default mesh, and the screen says so before anyone goes
  // looking for a zero that means "not looking".
  upstreamStatsHint: string;
}

// The PeerAuthentication mode that applies to a workload, with the scope that
// decided it and the policy by name — so PERMISSIVE inside a STRICT namespace
// reads as a selector policy rather than as a bug.
export interface MeshDeclaredMtls {
  mode: string;
  // "workload", "namespace" or "mesh".
  source: string;
  policy: string;
}

// What the data plane reported for a workload's own traffic. The shape is
// settled; nothing fills it in this build, and absent must render as "not
// measured", never as 0%.
export interface MeshObservedMtls {
  mtlsShare?: number;
  plaintext: number;
  mtls: number;
  unknown: number;
  reporter?: string;
}

// One policy that covers a workload and at what scope it reached it. Findings
// ride only on the single-workload response: they are the policy's own.
export interface MeshPolicyRef {
  kind: string;
  namespace: string;
  name: string;
  scope: string;
  findings?: MeshFinding[];
}

// One thing the cluster runs, from CONFIGURATION, with whatever telemetry we
// also have for it. The row exists whether or not it ever sent a span.
export interface MeshWorkload {
  namespace: string;
  name: string;
  kind: string;
  // What the labels asked for, and what the pods say happened. Both absent
  // means out of mesh, and absent must not render as a mode.
  declaredMode?: string;
  dataplaneMode?: string;
  injected: boolean;
  captured: boolean;
  waypoint?: string;
  // Only sent when it differs from the workload's own namespace.
  waypointNamespace?: string;
  waypointSource?: string;
  serviceAccount?: string;
  pods: number;
  runningPods: number;
  // The controller's creation time, or the oldest pod's when the controller
  // was not read — createdFrom ("controller" | "pods") says which. app and
  // version are the labels every mesh tool reads an identity from.
  createdAt?: string;
  createdFrom?: string;
  app?: string;
  version?: string;
  // Absent when no policy applies and the mesh default governs — not read,
  // not guessed. observedMtls is absent when nothing measured it.
  declaredMtls?: MeshDeclaredMtls;
  observedMtls?: MeshObservedMtls;
  // The join's verdict on declared against observed — the same vocabulary the
  // Security tab uses, absent until the fold ran.
  posture?: string;
  // hasTraffic says telemetry saw this workload; a silent one carries no rate
  // at all rather than a zero.
  hasTraffic: boolean;
  ratePerSec?: number;
  errorRate?: number;
  services: string[];
  policies: MeshPolicyRef[];
  errors: number;
  warnings: number;
}

// One kind's cache: how much it holds, when it was warm, and whether it was
// cut.
export interface MeshKindSync {
  kind: string;
  count: number;
  syncedAt?: string;
  lastChangeAt?: string;
  truncated?: boolean;
}

export interface MeshWorkloadsResponse {
  state: string;
  reason?: string;
  syncedAt?: string;
  missingKinds?: string[];
  truncated?: boolean;
  podsTruncated?: boolean;
  checksSkipped?: string;
  kinds?: MeshKindSync[];
  workloads: MeshWorkload[];
}

// One pod of a workload, reduced to where it runs and whether the mesh has it.
export interface MeshPod {
  name: string;
  node?: string;
  phase?: string;
  // The pod-template-hash: which rollout this pod belongs to.
  revision?: string;
  createdAt?: string;
  injected: boolean;
  captured: boolean;
}

// The page's one-word verdict on a workload, in the health board's
// vocabulary, with the reason that decided it.
export interface MeshHealth {
  status: HealthStatus | string;
  reason: string;
}

// One route or rule that reaches a workload through one of its Services, with
// that object's own findings.
export interface MeshConfigRef {
  kind: string;
  namespace: string;
  name: string;
  service: string;
  host: string;
  findings?: MeshFinding[];
}

export interface MeshWorkloadDetail {
  state: string;
  reason?: string;
  syncedAt?: string;
  missingKinds?: string[];
  podsTruncated?: boolean;
  checksSkipped?: string;
  // Absent when the cluster, or its pods, could not be read: a zero-valued
  // workload would read as one that runs nothing.
  workload?: MeshWorkload;
  // The workload's labels without the template hash; the controller's
  // annotations within the hub's bounds, annotationsCut saying when they cut.
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
  annotationsCut?: boolean;
  // Absent when pods could not be read.
  health?: MeshHealth;
  // Routes and rules that reach the workload through its Services. Empty is
  // an answer.
  routes: MeshConfigRef[];
  findings: MeshFinding[];
  // Bounded; podsShown and podsTotal say by how much.
  pods: MeshPod[];
  podsShown: number;
  podsTotal: number;
}

// What the hub actually asked the store for a workload's logs: the service
// names per source, the needles a proxy's line had to contain, and whether
// the pods came from the snapshot. When they did not, `fallback` says why —
// so an empty column is never silent.
export interface MeshLogSources {
  app: string[];
  ztunnel: string[];
  waypoint: string[];
  needles: string[];
  precise: boolean;
  fallback?: string;
  // The workload the sources were composed for. The mesh page knows it
  // already; the service page is told, and echoes it back on later pages so
  // the source set cannot shift under a live cursor.
  workload?: string;
  namespace?: string;
  // Why the proxies' lines are not on offer — set only when no workload could
  // be resolved. The toolbar hides those checkboxes and shows this instead.
  proxiesUnavailable?: string;
}

// The logs screen's own page shape, plus the descriptor: LogTable renders it
// unchanged.
export interface MeshWorkloadLogsResponse extends LogsResponse {
  sources: MeshLogSources;
}

// One waypoint: what it is, and whether it is there.
export interface MeshWaypoint {
  namespace: string;
  name: string;
  // "service", "workload", "all" or "none", from its Gateway. Absent when no
  // Gateway of that name was read: something is bound to a waypoint that is
  // not deployed.
  scope?: string;
  // "not running" and "could not look at pods" are different instructions,
  // and only the first is a false.
  running?: boolean;
}

// What a waypoint serves, from the inventory's bindings — the question its own
// traffic cannot answer, because a waypoint nothing is bound to and one whose
// clients are idle look the same on the wire.
export interface MeshWaypointServes {
  state: string;
  reason?: string;
  waypoint?: MeshWaypoint;
  // Each "namespace/name" except namespaces, which are their own name.
  namespaces: string[];
  services: string[];
  workloads: string[];
}

export interface ServiceMapResponse {
  services: ServiceStats[];
  edges: ServiceEdge[];
}

export interface OperationStats {
  service: string;
  operation: string;
  count: number;
  errorCount: number;
  errorRate: number;
  /** Server-side 4xx: requests this operation turned away, never folded into errors. */
  refusedCount?: number;
  refusedRate?: number;
  p50Ms: number;
  p95Ms: number;
  p99Ms: number;
}

export interface OverviewResponse {
  operations: OperationStats[];
}

/** One slice of a part-of-whole view over spans. */
export interface BreakdownGroup {
  /** The dimension's value. Empty means the spans carry no such attribute — a
   *  real answer ("how much of my traffic is unlabelled"), not a gap. */
  key: string;
  count: number;
  errorCount: number;
  errorRate: number;
  refusedCount?: number;
  refusedRate?: number;
  /** Total wall time of the group's spans — the weighting that answers
   *  "where does the time go" rather than "what is called most". */
  durationMsSum: number;
  /** Absent on the synthetic "other" bucket: quantiles cannot be subtracted. */
  p50Ms?: number;
  p95Ms?: number;
  p99Ms?: number;
}

export interface BreakdownResponse {
  groupBy: string;
  scope: string;
  groups: BreakdownGroup[];
  /** Everything past the limit, present only when the tail is non-empty. It
   *  MUST be drawn: a part-of-whole chart that hides its tail redraws a top-N
   *  as the entire estate. */
  other?: BreakdownGroup;
  /** Every matching span, tail included. */
  total: BreakdownGroup;
  /** How many distinct values exist, so a top-N reads as a top-N. */
  groupCount: number;
}

export interface TraceSummary {
  traceId: string;
  rootService: string;
  rootOperation: string;
  startTime: string;
  durationMs: number;
  spanCount: number;
  errorCount: number;
  /** Server-side 4xx spans, counted apart from errors (see span-status.ts). */
  refusedCount?: number;
  statusCode: string;
  /** The representative span's HTTP status code; absent when it carries none. */
  httpStatus?: number;
}

export interface TracesResponse {
  traces: TraceSummary[];
  nextCursor?: string;
}

export interface SpanLookupResponse {
  traceId: string;
  spanId: string;
}

export interface SpanEvent {
  time: string;
  name: string;
  attributes?: Record<string, string>;
}

export interface Span {
  spanId: string;
  parentSpanId: string;
  service: string;
  operation: string;
  kind: string;
  scopeName?: string;
  scopeVersion?: string;
  startTime: string;
  durationMs: number;
  statusCode: string;
  statusMessage?: string;
  attributes?: Record<string, string>;
  resourceAttributes?: Record<string, string>;
  events?: SpanEvent[];
}

/** Where a trace's time went, per service — computed by the hub, not the browser. */
export interface TraceServiceStats {
  service: string;
  selfTimeMs: number;
  spanCount: number;
  errorCount: number;
  /** A server 4xx: the caller was turned away. Counted apart from errors. */
  refusedCount: number;
}

export interface TraceResponse {
  traceId: string;
  startTime: string;
  durationMs: number;
  spans: Span[];
  services: TraceServiceStats[];
}

export interface HeatmapCell {
  t: number;
  d: number;
  count: number;
  errorCount: number;
}

export interface HeatmapResponse {
  startTime: string;
  endTime: string;
  timeBucketSec: number;
  durationBoundsMs: number[];
  cells: HeatmapCell[];
}

export interface StatusResponse {
  service: string;
  version: string;
  status: string;
  clickhouse: string;
}

export type HealthStatus = "healthy" | "degraded" | "down" | "idle" | "unknown";

export interface ComponentHealth {
  name: string;
  status: HealthStatus;
  detail?: string;
}

export interface SignalStats {
  signal: string;
  rows: number;
  bytes: number;
  compressedBytes: number;
  compression: number;
  oldest?: string;
  newest?: string;
  /** What this install is configured to keep. */
  retentionDays: number;
  /** What ClickHouse is actually enforcing (0 = no day-based TTL found). */
  ttlDays: number;
}

/** Where telemetry is stored. Read-only by nature: ClickHouse is the store, so
 *  it cannot hold its own connection string. Never carries a credential. */
export interface StorageConnection {
  address: string;
  database: string;
  username?: string;
  protocol: string;
}

export interface DiskStats {
  name: string;
  freeBytes: number;
  totalBytes: number;
}

/** One signal's footprint for the SELECTED project. Rows, the bounds and the
 *  rate are counted with the tenant filter; estimatedBytes is apportioned from
 *  the table's compressed size by row share (parts are shared across tenants),
 *  which is why it is shown as an estimate. */
export interface ProjectSignalUsage {
  signal: string;
  rows: number;
  estimatedBytes: number;
  oldest?: string;
  newest?: string;
  rowsPerMinute: number;
  /** What THIS project keeps for the signal; `inherited` says whether that is
   *  its own window or the install-wide one. */
  retentionDays: number;
  inherited: boolean;
}

/** What the selected project holds, as opposed to what the install holds. An
 *  aggregate reports the union of the members the viewer may see and names
 *  them in `tenants`. */
export interface ProjectUsage {
  id: string;
  tenants: string[];
  /** An aggregate whose members keep different windows has no single honest
   *  number, so the UI points at the members instead. */
  retentionVaries?: boolean;
  signals: ProjectSignalUsage[];
}

export interface SystemStatusResponse {
  version: string;
  overall: "healthy" | "degraded" | "down";
  checkedAt: string;
  components: ComponentHealth[];
  signals: SignalStats[];
  disks: DiskStats[];
  connection?: StorageConnection;
  /** Absent when the per-project read failed — the instance-wide half of the
   *  page still renders. */
  project?: ProjectUsage;
}

// Permissions matrix (GET /api/v1/auth/permissions). Derived by the hub from
// the guards its routes registered with, so the SPA never holds a second copy
// of the authorization rules.
export interface PermissionRole {
  role: string;
  label: string;
  description: string;
}

export interface PermissionArea {
  area: string;
  label: string;
  /** Section of the product it belongs to — the hub sorts areas by it. */
  group: string;
  /** Lowest role that can read it; absent when there is no such route. */
  read?: string;
  /** Lowest role that can change it; absent when the area is read-only. */
  write?: string;
}

export interface PermissionsResponse {
  roles: PermissionRole[];
  areas: PermissionArea[];
  authEnabled: boolean;
}

export interface LogRecord {
  timestamp: string;
  severity: string;
  service: string;
  source?: "application" | "ztunnel" | "waypoint" | "other";
  body: string;
  traceId?: string;
  spanId?: string;
  attributes?: Record<string, string>;
}

export interface LogsResponse {
  logs: LogRecord[];
  nextCursor?: string;
  resolutions?: LogResolution[];
  resolutionToken?: string;
}

export interface LogResolution {
  service?: string;
  namespace?: string;
  workload?: string;
  proxiesUnavailable?: string;
  // How proxy lines were tied to the subject when pods could not be matched
  // precisely; empty when they were.
  proxiesMatchedBy?: string;
  proxiesFallback?: string;
}

export interface LogServicesResponse {
  services: string[];
  workloads: string[];
}

export interface MetricPoint {
  time: string;
  value: number;
}

export interface NodeStats {
  name: string;
  cpuUsageCores: number;
  memoryUsageBytes: number;
  memoryAvailableBytes: number;
  networkRxBytesPerSec: number;
  networkTxBytesPerSec: number;
  podCount: number;
  cpuSeries: MetricPoint[];
  memorySeries: MetricPoint[];
}

export interface NodesResponse {
  nodes: NodeStats[];
}

export interface PodStats {
  name: string;
  namespace: string;
  node: string;
  workload?: string;
  cpuUsageCores: number;
  memoryUsageBytes: number;
}

export interface PodsResponse {
  pods: PodStats[];
}

// Bytes that crossed an availability-zone boundary, per zone pair. Direction
// matters — a -> b and b -> a are separate rows, as they are on a cloud bill.
export interface ZoneTraffic {
  srcZone: string;
  dstZone: string;
  bytes: number;
}

export interface ZonesResponse {
  zones: ZoneTraffic[];
}

// A business tag mapped from a Kubernetes label at collection. `key` is the
// full attribute a filter string carries (avuru.tag.team); `name` is what a
// person calls it (team). Values are a bounded sample for a filter control, not
// a complete or ranked list.
export interface TagKey {
  key: string;
  name: string;
  values: string[];
}

export interface TagsResponse {
  tags: TagKey[];
}

export interface RedPoint {
  time: string;
  ratePerSec: number;
  errorRate: number;
  p50Ms: number;
  p95Ms: number;
  p99Ms: number;
}

export interface RedSeries {
  service: string;
  points: RedPoint[];
}

export interface RedResponse {
  bucketSeconds: number;
  series: RedSeries[];
}

export interface ProfiledService {
  name: string;
  samples: number;
}

export interface ProfiledServicesResponse {
  services: ProfiledService[];
}

export interface FlameNode {
  name: string;
  value: number;
  self?: number;
  children?: FlameNode[];
}

export interface FlamegraphResponse {
  root: FlameNode;
}

export interface Project {
  id: string;
  label?: string;
  source: "default" | "config" | "db" | "data" | "granted";
  editable?: boolean;
  members?: string[];
  // Absent or 0: this project inherits the install-wide retention. A positive
  // value is its own (shorter) window, enforced by the hub's retention trimmer.
  retentionDays?: number;
}

export interface ProjectsResponse {
  projects: Project[];
}

// Request bodies for the admin project-CRUD endpoints (mirror the hub Go DTOs
// createProjectRequest / updateProjectRequest in hub/internal/api/projects.go).
export interface CreateProjectRequest {
  id: string;
  label: string;
  retentionDays?: number;
}

// PUT /projects/{id} is a partial update: an omitted field keeps its stored
// value, so the label editor and the members editor can each send only theirs.
export interface UpdateProjectRequest {
  label?: string;
  members?: string[];
  retentionDays?: number;
}

// Per-project ingest keys (auth Plan C). List/metadata only ever carries the
// prefix + hash; the raw secret appears exactly once in CreateIngestKeyResponse.
export interface IngestKey {
  keyHash: string;
  prefix: string;
  name: string;
  createdBy: string;
  createdAt: string;
}

export interface IngestKeysResponse {
  keys: IngestKey[];
}

export interface CreateIngestKeyRequest {
  name: string;
}

// The ONE response carrying the raw `key`. It is never returned again — the UI
// shows it once in a copy dialog and warns it cannot be recovered.
export interface CreateIngestKeyResponse {
  key: string;
  keyHash: string;
  prefix: string;
  name: string;
  project: string;
  createdAt: string;
}

// Personal API tokens (Settings → Access) — non-interactive access that acts
// as its OWNER, grants read live at request time. Mirrors apiTokenDTO in
// hub/internal/api/tokens.go. tokenHash is the revoke handle (a
// preimage-resistant hash, not a secret; the prefix is not unique).
// lastUsedAt/expiresAt are absent for "never used" / "never expires" rather
// than zero-epoch dates, so neither can be mistaken for a real one.
export interface ApiToken {
  tokenHash: string;
  prefix: string;
  name: string;
  createdAt: string;
  lastUsedAt?: string;
  expiresAt?: string;
}

export interface ApiTokensResponse {
  tokens: ApiToken[];
}

// expiresInDays zero or absent means the token never expires.
export interface CreateApiTokenRequest {
  name: string;
  expiresInDays?: number;
}

// The ONE response carrying the raw `token`. It is never returned again — the
// UI shows it once in a copy dialog and warns it cannot be recovered.
export interface CreateApiTokenResponse {
  token: string;
  tokenHash: string;
  prefix: string;
  name: string;
  createdAt: string;
  expiresAt?: string;
}

export interface AgentSignals {
  traces: string | null;
  logs: string | null;
  metrics: string | null;
  profiles: string | null;
}

export interface AgentNode {
  node: string;
  lastSeen: string;
  signals: AgentSignals;
}

export interface AgentsResponse {
  sensors: AgentNode[];
  windowSeconds: number;
}

// Error tracking (module error-tracking). Mirrors hub/internal/api/error_tracking.go.
export type ErrorIssueStatus = "unresolved" | "resolved" | "ignored";

export interface ErrorIssue {
  fingerprint: string;
  service: string;
  type: string;
  message: string;
  source: string;
  status: ErrorIssueStatus;
  regressed: boolean;
  firstSeen: string;
  lastSeen: string;
  count: number;
  lastTraceId?: string;
}

export interface ErrorIssuesResponse {
  issues: ErrorIssue[];
}

export interface ErrorEvent {
  timestamp: string;
  service: string;
  type: string;
  message: string;
  stacktrace?: string;
  traceId?: string;
  spanId?: string;
  source: string;
  environment?: string;
  sdkName?: string;
  sdkVersion?: string;
  attributes?: Record<string, string>;
}

export interface ErrorEventsResponse {
  events: ErrorEvent[];
  nextCursor?: string;
}

export interface ErrorHistogramPoint {
  time: string;
  count: number;
}

export interface ErrorHistogramResponse {
  points: ErrorHistogramPoint[];
}

export interface ErrorServiceCount {
  service: string;
  events: number;
}

export interface ErrorStatsResponse {
  bucketSeconds: number;
  issues: number;
  newIssues: number;
  regressed: number;
  events: number;
  histogram: ErrorHistogramPoint[];
  topServices: ErrorServiceCount[];
}

// Service health groups (module service-health). Mirrors hub/internal/api/health.go.
export interface HealthDependency {
  service: string;
  tier: string;
  critical: boolean;
  status: HealthStatus;
}

export interface HealthMember {
  service: string;
  tier: string;
  baseStatus: HealthStatus;
  effectiveStatus: HealthStatus;
  reason: string;
  spanCount: number;
  ratePerSec: number;
  errorRate: number;
  p95Ms: number;
  dependencies?: HealthDependency[];
}

export interface HealthGroup {
  name: string;
  // Declared deployment environment. Absent = the service declared none, and
  // the group is identified by name alone (pre-environment behavior).
  environment?: string;
  tier: string;
  source: "config" | "auto";
  tierSource: "override" | "config" | "declared" | "default";
  status: HealthStatus;
  reason: string;
  counts: Record<string, number>;
  spanCount: number;
  ratePerSec: number;
  errorRate: number;
  p95Ms: number;
  members: HealthMember[];
  // Endpoint probes answering for this group. Absent when it declares none, so
  // an install with no checks is untouched by the feature.
  checks?: HealthCheckState[];
}

// One check's standing. `ok` is the last probe; `failing` is the status-bearing
// field — a check can have failed once without the group moving, which is the
// two-in-a-row rule keeping a restart from lighting up the board.
export interface HealthCheckState {
  id: string;
  ok: boolean;
  failing: boolean;
  consecutiveFailures: number;
  latencyMs?: number;
  status?: number;
  error?: string;
  lastRun?: string;
  // The probe's own span: click through from "failing" to the request that
  // failed. Absent when no gateway endpoint is configured.
  traceId?: string;
}

export interface HealthGroupsResponse {
  overall: HealthStatus;
  checkedAt: string;
  window: { start: string; end: string };
  groups: HealthGroup[];
  // Declarations the hub could not honour (e.g. an invalid avuru.tier).
  warnings?: string[];
}

// Group DEFINITIONS (what the groups are), as opposed to HealthGroup above
// (how they are doing). Mirrors hub/internal/api/service_groups.go.
export interface ServiceGroupDef {
  name: string;
  tier: string;
  namespaces: string[];
  services: string[];
  /** Where the group is managed: "config" (chart values, read-only) or "db" (authored here). */
  source: "config" | "db";
  editable: boolean;
  /** An authored group whose name the chart config has since taken: still stored, no longer grouping. */
  shadowed?: boolean;
}

export interface ServiceGroupsResponse {
  groups: ServiceGroupDef[];
}

export interface ServiceGroupInput {
  name: string;
  tier: string;
  namespaces: string[];
  services: string[];
}

// Alerting (module alerting). Mirrors hub/internal/api/alerts.go (read-only).
export interface FiringAlert {
  rule: string;
  target: string;
  status: HealthStatus;
  since: string;
}

export interface AlertHistoryEntry {
  rule: string;
  target: string;
  kind: "fired" | "resolved";
  status: HealthStatus;
  reason: string;
  firedAt: string;
}

export interface AlertsResponse {
  firing: FiringAlert[];
  history: AlertHistoryEntry[];
}

export interface AlertRule {
  name: string;
  when: string;
  forSec: number;
  channel: string;
  groups?: string[];
  services?: string[];
  tiers?: string[];
}

export interface AlertChannel {
  name: string;
  type: string;
  url: string;
  hasAuth: boolean;
  /** Where the channel is managed: "config" (ConfigMap, read-only) or "ui" (editable). */
  source?: "config" | "ui";
  /** A config channel superseded by a same-name UI channel at delivery time. */
  shadowed?: boolean;
}

export interface AlertRulesResponse {
  rules: AlertRule[];
  channels: AlertChannel[];
}

export interface AlertChannelsResponse {
  channels: AlertChannel[];
}

export interface AlertChannelInput {
  name: string;
  type: "webhook";
  url: string;
  secret?: string;
}

// Cost & waste (module cost). Mirrors hub/internal/api/cost.go.
export interface WorkloadCost {
  workload: string;
  namespace: string;
  pods: number;
  // No declared request at all — a different problem from a small one, so the
  // hub says which it is rather than leaving the client to read a zero.
  requestsNothing: boolean;
  reservedCpuCores: number;
  reservedMemBytes: number;
  usedCpuCoresPeak: number;
  usedCpuCoresMean: number;
  usedMemBytesPeak: number;
  usedMemBytesMean: number;
  // Reserved minus the PEAK: what could be given back without risking
  // eviction. Never negative.
  idleCpuCores: number;
  idleMemBytes: number;
  // Present only when the install declared both rates (see `priced`).
  reservedCostPerHour?: number;
  idleCostPerHour?: number;
}

export interface CostWorkloadsResponse {
  // False when the install declared no rates. Every money field is then
  // absent, and rendering a zero in their place would read as "free".
  priced: boolean;
  currency?: string;
  workloads: WorkloadCost[];
}

export interface NodeCost {
  node: string;
  allocatableCpuCores: number;
  allocatableMemBytes: number;
  requestedCpuCores: number;
  requestedMemBytes: number;
  usedCpuCores: number;
  usedMemBytes: number;
}

export interface CostNodesResponse {
  nodes: NodeCost[];
}

// Auth (Plan A: local only; "oidc" joins in Plan B). /api/v1/auth/config is
// registered even when auth is off — `enabled: false` means no login page
// needed. No 404 special-casing in the SPA.
export interface AuthConfig {
  enabled: boolean;
  methods: ("local" | "oidc")[];
  forceSSO: boolean;
  demoEnabled?: boolean;
}

export interface AuthGrant {
  scope: string; // project name or "*"
  role: "admin" | "editor" | "viewer";
}

export interface Me {
  // origin: "local" | "oidc" | "" (empty for the anonymous identity) — how the
  // user signed in, for display. It is NOT the test for whether a password
  // form applies; passwordChange is (the demo viewer is a local account that
  // still cannot rotate its credential).
  //
  // passwordChange: "self" | "idp" | "shared" | "" (anonymous) — whether
  // self-service rotation applies, and if not, why. Mirrors
  // hub/internal/api/auth_handlers.go's passwordChangeFor.
  //
  // Both are plain strings, not narrowed unions — "" is a real value and a
  // future origin or refusal reason must not break the build. Always present
  // (no omitempty on the Go side).
  user: {
    id: string;
    email: string;
    name: string;
    origin: string;
    anonymous: boolean;
    passwordChange: string;
  };
  grants: AuthGrant[];
}

// User administration (Plan A; admin only). Mirrors hub/internal/api/users.go.
export interface AdminUser {
  id: string;
  email: string;
  name: string;
  origin: string;
  disabled: boolean;
  grants: AuthGrant[];
}

export interface UsersResponse {
  users: AdminUser[];
}

export interface CreateUserRequest {
  email: string;
  name: string;
  password: string;
  grants: AuthGrant[];
}

// PUT /api/v1/users/{id} — absent field = leave unchanged; grants replace
// the whole set. Mirrors updateUserRequest in hub/internal/api/users.go.
export interface UpdateUserRequest {
  name?: string;
  password?: string;
  disabled?: boolean;
  grants?: AuthGrant[];
}

// POST /api/v1/auth/password (self-service; answers the refreshed Me).
export interface ChangePasswordRequest {
  currentPassword: string;
  newPassword: string;
}

// OIDC group→role mapping overlay (Settings → Access, SSO installs only).
// Mirrors oidcMappingDTO in hub/internal/api/oidc_mapping.go. Source "config"
// is the chart's auth.oidc.mapping values — read-only, hot-reloaded; "db" is
// authored from this API. Shadowed: an authored rule whose group the config
// ALSO declares — still stored and still editable, but the config wins, so
// it grants nothing (auth.MergeMapping). Invalid: a stored row whose role no
// longer parses — role is absent (it grants nothing), and only the raw
// invalidRole it was saved with is carried, so it can be shown and deleted.
export interface OIDCMappingRule {
  group: string;
  role?: string;
  projects?: string[];
  source: "config" | "db";
  editable: boolean;
  shadowed?: boolean;
  invalid?: boolean;
  invalidRole?: string;
}

export interface OIDCMappingResponse {
  rules: OIDCMappingRule[];
}

// PUT /api/v1/auth/oidc/mapping/{group} body — mirrors oidcMappingInput in
// oidc_mapping.go exactly. The group is the path segment, not a body field.
export interface OIDCMappingInput {
  role: string;
  projects: string[];
}

// Green — per-service energy & carbon (module green). Mirrors the Go DTOs in
// hub/internal/api/green.go and green_budgets.go — field names are byte-exact
// with the json tags there (e.g. gridIntensity/intensitySource, not
// intensity/source; gco2e, not totalGCO2e; burnDown, not burndown).

// Carbon conversion factors in force for this install.
export interface GreenFactors {
  gridIntensity: number; // gCO2e/kWh
  intensitySource: string; // provenance ("operator-set" or bundled default label)
  pue: number;
  dataset: string; // the bundled factor table the defaults come from
}

export interface GreenTotals {
  attributedWh: number;
  // measuredWh/estimatedWh split attributedWh by quality tier (RAPL/Kepler
  // vs the tdp-estimator) — never blended into one number (green TDP
  // estimation AEP).
  measuredWh: number;
  estimatedWh: number;
  unattributedWh: number;
  coverage: number; // attributed / (attributed + unattributed), 0..1
  gco2e: number; // carbon for attributed + unattributed energy
  nodeCoverage: GreenNodeCoverage;
}

// Per-node green coverage: how many known nodes reported measured energy,
// estimated energy, or neither (absent) in the window.
export interface GreenNodeCoverage {
  known: number;
  measured: number;
  estimated: number;
  absent: number;
}

export interface GreenEnergyPoint {
  time: string;
  wh: number;
}

// One row of the per-service energy table. requests/mgCO2ePerRequest/points/
// estimatedWh are omitempty in Go: absent for the synthetic (other)/
// (unattributed) rows, a service that saw no requests, or energy that is
// entirely measured.
export interface GreenServiceEnergy {
  service: string;
  wh: number;
  estimatedWh?: number;
  gco2e: number;
  requests?: number;
  mgCO2ePerRequest?: number;
  points?: GreenEnergyPoint[];
}

// One row of the per-node energy table: every KNOWN node, absent ones at 0 Wh.
// quality is "measured" | "estimated" | "absent", or "" for energy carrying no
// avuruobs_quality attribute (pre-AEP data — never assumed measured).
export interface GreenNodeEnergy {
  node: string;
  wh: number;
  estimatedWh?: number;
  quality: string;
}

export interface GreenSummaryResponse {
  window: { start: string; end: string };
  factors: GreenFactors;
  totals: GreenTotals;
  services: GreenServiceEnergy[];
  nodes?: GreenNodeEnergy[];
}

export interface GreenBurnPoint {
  time: string;
  kgCO2e: number; // cumulative, in the budget's own unit
}

// A carbon budget's month-to-date status. status is "ok" | "warn" | "exceeded".
export interface GreenBudget {
  name: string;
  group: string;
  monthlyKgCO2e: number;
  usedKgCO2e: number;
  projectedKgCO2e: number; // linear month-end projection
  ratio: number;
  status: "ok" | "warn" | "exceeded";
  burnDown?: GreenBurnPoint[];
  // Fraction of usedKgCO2e that came from modeled (tdp-estimator) rather
  // than measured energy — omitted when 0.
  estimatedShare?: number;
  // Whether a threshold crossing on THIS budget can actually be delivered.
  // Each value names a different fix: enable the alerting module, give the
  // budget a channel, or correct the channel name it points at.
  notifications: "ok" | "alerting-off" | "no-channel" | "unknown-channel";
}

export interface GreenBudgetsResponse {
  window: { start: string; end: string };
  budgets: GreenBudget[];
  // Configuration problems that leave a budget inert without making it look
  // broken (today: a group nothing rolls up to).
  warnings?: string[];
}

// Runtime collection overlay (design/2026-07-27-collection-control-plane.md).
// Mirrors hub/internal/collection.Overlay: an absent field means "not
// overridden — the chart's base value applies", never "off".
export interface CollectionOverlay {
  obiEnabled?: boolean;
  logsEnabled?: boolean;
  kubeletstatsEnabled?: boolean;
  profilerEnabled?: boolean;
  greenEnabled?: boolean;
  excludeNamespaces?: string[];
}

// The resolved base ⊕ overlay state — what the sensor actually collects.
export interface CollectionEffective {
  obi: boolean;
  logs: boolean;
  kubeletstats: boolean;
  profiler: boolean;
  green: boolean;
  excludeNamespaces: string[];
}

export interface CollectionOverlayResponse {
  overlay: CollectionOverlay;
  // Absent when the hub has no in-cluster applier to resolve it (or the
  // cluster read failed). Absent means "unknown here" — the UI must not
  // render that as "nothing is being collected".
  effective?: CollectionEffective;
  updatedAt?: string;
  updatedBy?: string;
}

// AI observability (module ai) — the model calls an instrumented application
// already sends. Everything here is read from the gen_ai.* span attributes;
// nothing new is collected. See design/2026-08-27-ai-observability.md.
export interface AIUsage {
  model: string;
  provider?: string;
  calls: number;
  errors: number;
  refused: number;
  // A SUCCESSFUL call the model cut off at the token ceiling. Reported apart
  // from errors on purpose: the request worked and the answer may still be
  // unusable, which is a different thing to go and fix.
  truncated: number;
  // The population excluded from the token totals. A call that reported no
  // usage is not a call that used nothing.
  callsWithoutUsage: number;
  // Rows attributed to the model that was ASKED for, because nothing said what
  // answered — a weaker claim, and labelled as one.
  callsFromRequestModel: number;
  // Calls still carrying prompt or completion text. Never rendered; reported,
  // because this screen is the only place that can notice.
  callsWithContent: number;
  inputTokens: number;
  outputTokens: number;
  p50Ms: number;
  p95Ms: number;
  p99Ms: number;
  // Absent means no rate was declared for this model — which is not zero.
  cost?: number;
  // The cost came from a prefix rule rather than an entry naming this exact
  // model: a number the product inferred, not one the operator stated.
  pricedByPrefix?: boolean;
}

export interface AIModelsResponse {
  models: AIUsage[];
  // The whole window, including models past the limit.
  total: AIUsage;
  // The tail. Its quantiles are zero — latency cannot be subtracted — so they
  // must not be drawn.
  other?: AIUsage;
  modelCount: number;
  priced: boolean;
  currency?: string;
  unpricedModels: string[];
}

export interface AISummaryResponse {
  total: AIUsage;
  modelCount: number;
  priced: boolean;
  currency?: string;
  // A floor whenever unpricedModels is non-empty.
  totalCost?: number;
  unpricedModels: string[];
}

export interface AICaller {
  service: string;
  model: string;
  calls: number;
  errors: number;
  truncated: number;
  // A row whose every call reported nothing has no token total, and printing
  // one as 0 would read as "this service is free".
  callsWithoutUsage: number;
  inputTokens: number;
  outputTokens: number;
  cost?: number;
}

export interface AICallersResponse {
  callers: AICaller[];
  priced: boolean;
  currency?: string;
}

// One tool executed inside an agent turn. No tokens and no cost: the spend of a
// turn sits on the model call that decided to invoke the tool, and a zero here
// would read as "this tool is free" rather than "tokens are not the unit".
export interface AITool {
  tool: string;
  calls: number;
  errors: number;
  refused: number;
  // Calls whose name came from the span rather than from gen_ai.tool.name — a
  // weaker attribution, counted so the table can say so.
  namedBySpan: number;
  callers: string[];
  callerCount: number;
  p50Ms: number;
  p95Ms: number;
  p99Ms: number;
}

export interface AIToolsResponse {
  tools: AITool[];
  // A model filter was set and could not apply, because a tool span carries no
  // model. Reported so the screen can explain why this table did not narrow
  // with the others.
  modelFilterIgnored?: boolean;
}

// --- AI gateway (design/2026-09-22-ai-gateway.md) ---------------------------

export interface AIGatewayStatus {
  kind: string;
  reachable: boolean;
  version?: string;
  message?: string;
  inferenceUrl: string;
  singleReplica: boolean;
  contentLogging: boolean;
}

export type AIWorkloadKind = "application" | "agent" | "runner";

export interface AIWorkload {
  id: string;
  project: string;
  name: string;
  kind: AIWorkloadKind;
  owner?: string;
  environment?: string;
  createdBy?: string;
  createdAt: string;
  updatedAt: string;
}

export interface AIWorkloadsResponse {
  workloads: AIWorkload[];
}

export interface AIWorkloadRequest {
  name: string;
  kind: AIWorkloadKind;
  owner: string;
  environment: string;
}

// nulls/undefined mean "no limit". Budgets are monthly, in USD, enforced by
// the gateway; the hub keeps no copy.
export interface AIPolicy {
  allowedModels: string[];
  monthlyBudgetUsd?: number;
  requestsPerMinute?: number;
  tokensPerMinute?: number;
}

export type AIGatewayKeyState = "active" | "revoked";

// Metadata only; the raw secret appears exactly once in CreatedAIGatewayKey.
export interface AIGatewayKey {
  id: string;
  workloadId: string;
  name: string;
  prefix: string;
  state: AIGatewayKeyState;
  expiresAt?: string;
  // Past expiresAt. The state stays "active" (the gateway refuses the key;
  // it can still be revoked or rotated), so the screen shows this instead.
  expired?: boolean;
  createdBy?: string;
  createdAt: string;
  updatedAt: string;
}

export interface AIGatewayKeysResponse {
  keys: AIGatewayKey[];
}

export interface CreateAIGatewayKeyRequest {
  name: string;
  expiresInDays?: number;
  policy: AIPolicy;
}

export interface CreatedAIGatewayKey extends AIGatewayKey {
  key: string; // shown once
  policy: AIPolicy;
  // Rotate only: false means the gateway refused to revoke the OLD key, so it
  // is still live; `warning` carries the gateway's message. true WITH a
  // warning means the gateway revoked it but the hub could not record that.
  oldKeyRevoked?: boolean;
  warning?: string;
}

export interface AIKeyUsage {
  keyId: string;
  name: string;
  spentUsd: number;
  budgetUsd?: number;
  expired?: boolean;
  error?: string;
}

export interface AIWorkloadUsage {
  keys: AIKeyUsage[];
  source: "gateway";
}

// The one rate table (design/2026-08-30-agents-budgets-and-rates.md). Model
// prices and compute rates in one document, with a single currency — two
// independent currency fields could render EUR on one screen and USD on
// another with nothing noticing.
export interface RateModelPrice {
  model: string;
  inputPer1MTokens?: number;
  outputPer1MTokens?: number;
}

export interface RateCompute {
  cpuCoreHour?: number;
  memGiBHour?: number;
}

export interface RateTable {
  currency?: string;
  compute?: RateCompute;
  models?: RateModelPrice[];
}

// Where a resolved value came from. A chart-declared entry is read-only here:
// offering an edit would promise a change a `helm upgrade` silently reverts.
export type RateSource = "chart" | "overlay";

export interface ResolvedRateModel extends RateModelPrice {
  source: RateSource;
}

export interface ResolvedRates {
  currency?: string;
  currencySource?: RateSource;
  compute: RateCompute;
  computeSource?: RateSource;
  models: ResolvedRateModel[];
}

export interface RatesResponse {
  overlay: RateTable;
  chart: RateTable;
  effective: ResolvedRates;
  updatedAt?: string;
  updatedBy?: string;
}

/** What the OAuth consent screen shows. Nothing here is verified except the
 *  project list, which comes from the signed-in person's own grants. */
export interface ConsentView {
  clientId: string;
  clientName: string;
  /** Always false: a self-registered client's name cannot be verified. */
  clientVerified: boolean;
  /** The host the client will be sent back to — the one checkable fact. */
  redirectHost: string;
  firstUse: boolean;
  scopes: string[];
  projects: string[];
  defaultProject: string;
  resource: string;
}

/** One application a person has connected, in Settings → Access. */
export interface OAuthGrant {
  id: string;
  clientId: string;
  /** Self-declared at registration and never verified — shown because it is
   *  what the person saw when they consented, not because it is trustworthy. */
  clientName: string;
  project: string;
  scopes: string;
  createdAt: string;
}

export interface OAuthGrantsResponse {
  grants: OAuthGrant[];
}

// Trace-backed Pod placement connections; unresolved peers are not Internet claims.
export interface PodRef {
  name: string;
  namespace: string;
  node: string;
  service: string;
}
export interface PodConnection {
  source: PodRef;
  target: PodRef;
  peer?: string;
  calls: number;
  errors: number;
  p95Ms: number;
}
export interface PodConnectionsResponse {
  connections: PodConnection[];
  truncated: boolean;
  limit: number;
}
