// Package storage defines the hub's telemetry-store seam. Handlers depend on
// Store only; all SQL lives in backend packages (see agent_docs/go_style.md).
package storage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when a requested entity does not exist.
var ErrNotFound = errors.New("not found")

// DefaultTenant is the tenant used when none is specified (OSS single-tenant).
const DefaultTenant = "default"

// TimeRange bounds a query. End is exclusive.
type TimeRange struct {
	Start time.Time
	End   time.Time
}

// ServiceQuery filters ListServices and ServiceEdges.
type ServiceQuery struct {
	Tenant     string
	Tenants    []string // resolved tenant set; empty means []string{Tenant}
	Range      TimeRange
	ExcludeAux bool // drop health-check/metrics/control-plane traffic
	// MeshScrapeJob is the Prometheus job name the control-plane scrape runs
	// under (chart: mesh.controlPlane.jobName). Read only by
	// MeshControlPlane, which looks up the scrape-report series by it. Empty
	// falls back to the chart's default, so a hub that was never told does not
	// report a configured control plane as unconfigured.
	MeshScrapeJob string
	// MeshDataplaneJob is the job name the proxy scrape runs under (chart:
	// mesh.dataPlane.jobName). Read only by the data-plane reads (MeshSecurity
	// and its siblings), which find the scrape-report series by it exactly as
	// MeshControlPlane finds the control plane's. A separate field rather than
	// a shared one because the two scrapes are two jobs: an install can run
	// either without the other, and each must be diagnosed on its own.
	MeshDataplaneJob string
}

// ServiceStats aggregates RED metrics for one service over entry spans.
type ServiceStats struct {
	Name       string
	SpanCount  uint64
	ErrorCount uint64
	P50        time.Duration
	P95        time.Duration
	P99        time.Duration
	// TransportEvidence: at least one of this service's spans carried a
	// Kubernetes label that a mesh writes on its own data plane
	// (design/2026-08-26-transport-from-labels.md). It rides this struct rather
	// than a query of its own so the evidence can never describe a different
	// set of services than the map draws.
	//
	// POSITIVE ONLY. False means "no such label was seen", which is also what a
	// sidecar looks like — the proxy is a container inside the application's
	// pod and wears the application's labels, so there is nothing to read. It
	// must never be taken as evidence that a workload is an application.
	TransportEvidence bool
	// TransportLabels are the avuru.transport.* resource attributes this
	// service's spans carried, values included — the same evidence
	// TransportEvidence reduces to a bool, kept whole so the mesh screen can
	// tell a control plane from a gateway.
	//
	// Extracted BY PREFIX, never by a named key list: the chart curates which
	// labels are collected, and a hub that restated that list would drift from
	// it silently the first time either side moved. Readers name the keys they
	// understand and ignore the rest (see topology.MeshRole).
	//
	// Nil for every workload the mesh did not label, which is most of them.
	TransportLabels map[string]string
}

// Signal names a telemetry table a presence probe may read. The CALLER resolves
// the set, never the store: otel_logs exists only where the logs module is on
// (migration 0002), and probing a table that was never created turns "this name
// is unknown" into a query error. An empty set means no probe and no query.
type Signal string

const (
	SignalSpans Signal = "spans" // otel_traces, spans of EVERY kind
	SignalLogs  Signal = "logs"  // otel_logs
)

// ServicePresence answers "did this name report anything", for a name
// ListServices does not know.
//
// It exists because ListServices counts ENTRY spans only — that is the
// population RED is defined over — so a service shipping logs and no server
// spans is absent from it. Reading that absence as "the service is dead" is the
// mistake this type exists to make impossible.
//
// Deliberately NOT a ServiceStats: there are no percentiles here and there
// never can be. A caller wanting RED must use ListServices and get nothing when
// there is nothing.
type ServicePresence struct {
	Name string
	// Spans of every kind, Client and Internal included — wider than
	// ListServices on purpose, because a workload that only calls out still has
	// a name someone can ask about. Aux exclusion still applies when the query
	// asks for it, so the two populations agree on what "reported" means.
	Spans uint64
	// LogRecords is every record; ErrorLogRecords only those at ERROR or worse.
	// Both, because "alive" and "angry" are different answers.
	LogRecords      uint64
	ErrorLogRecords uint64
	LastSeen        time.Time
}

// ServiceEdge is a service→service edge on the topology map. It can be derived
// from trace spans (a Client span and the cross-service Server span it spawned,
// giving call volume in Count/ErrorCount) and/or from OBI network flow metrics
// (giving byte volume in Bytes) — the latter surfaces services that emit no
// application traces. Provenance records which source(s) produced the edge:
// "trace", "flow", or "both". Count/ErrorCount stay 0 for flow-only edges;
// Bytes stays 0 for trace-only edges.
type ServiceEdge struct {
	Source     string // caller service (edge tail)
	Target     string // callee service (edge head)
	Count      uint64 // trace call volume
	ErrorCount uint64 // trace errored-call volume
	Bytes      uint64 // network flow bytes (flow-derived edges)
	Provenance string // "trace", "flow", or "both"
	// P50/P95 are CLIENT-side latency for this call path — the caller's Client
	// span duration, so the edge reports what the CALLER experienced (network +
	// queueing + the callee's work). Deliberately not the server span duration,
	// which would just repeat the callee node's own p95 and could not reveal a
	// single slow path into an otherwise healthy service. Zero on flow-derived
	// edges, which have no span to measure.
	P50 time.Duration
	P95 time.Duration
	// ViaTransport names the mesh proxies / gateways a COLLAPSED edge was
	// recovered across (design/2026-08-25-transport-hop-collapse.md). Empty on
	// every directly-observed edge, so an unmeshed map carries no trace of the
	// feature at all.
	ViaTransport []string
	// How much of Count/ErrorCount came through the mesh rather than being
	// observed directly. Equal to Count on a pure recovery; smaller on a pair
	// that talks both ways (a mesh exclusion). A renderer that draws the hops
	// themselves subtracts these, so the same request is never drawn twice.
	CollapsedCount  uint64
	CollapsedErrors uint64
}

// NetworkEdgeHealth is per-edge connection health from OBI's TCP-stats metrics
// (obi.stat.tcp.rtt histogram + the failed-connection and retransmit counters), keyed
// by the same k8s owner endpoints as the flow edges. RTTMs is the p95 over the
// window; FailedConnections is the summed failure count. Reads the
// otel_metrics_* tables, so callers must gate on the infra-metrics module.
type NetworkEdgeHealth struct {
	Source            string
	Target            string
	RTTMs             float64
	FailedConnections uint64
	// Retransmits is packet loss on the link — a signal RTT alone does not
	// carry: a path can retransmit heavily and still look fast. Needs OBI
	// >= v0.12, where obi.stat.tcp.retransmits first exists; on an older
	// sensor it is simply 0 everywhere.
	Retransmits uint64
}

// VirtualTarget is one caller→infrastructure dependency derived from a service's
// EXIT spans: a database, cache or message broker that emits no telemetry of its
// own and is therefore visible only through the spans of the services that call
// it. Rows are grouped per (service, kind, system, peer, direction), so one
// service talking to two databases yields two rows and two services sharing one
// cache yield two rows pointing at the same target.
//
// Direction is "out" for a call the service made (Client/Producer spans) and
// "in" for a message it was delivered (Consumer spans) — without the second
// direction a broker is drawn as a dead end, with producers pointing into it and
// nothing coming out.
//
// Count/ErrorCount/P50/P95 are measured on the CALLER's span, so they report
// what the caller experienced, matching ServiceEdge's client-side rule.
type VirtualTarget struct {
	Service    string // the instrumented service at the near end
	Kind       string // "database" | "cache" | "queue"
	System     string // db.system.name / db.system / messaging.system
	Peer       string // resolved address or logical name; "" when unknown
	Direction  string // "out" (service → target) | "in" (target → service)
	Count      uint64
	ErrorCount uint64
	P50        time.Duration
	P95        time.Duration
}

// CheckResult is one endpoint probe's outcome, as stored.
//
// TraceID is the span the probe emitted for its own request — the join that
// makes a check part of the product rather than a parallel health system: a
// failing check clicks through to the trace explaining why. Empty when no
// gateway endpoint is configured.
type CheckResult struct {
	CheckID   string
	Group     string
	At        time.Time
	OK        bool
	Status    int
	LatencyMs float64
	Error     string
	TraceID   string
	SpanID    string
	// Tenant is set on write and implied by the query on read.
	Tenant string
}

// CheckQuery selects one check's recent results.
type CheckQuery struct {
	Tenant  string
	Tenants []string
	CheckID string
	Limit   int
}

// MeshControlPlaneState distinguishes the three ways a control plane can be
// silent. Before this they were one state, and the three fixes are not the
// same: switch the scrape on, fix the endpoint, or accept that this is not a
// control plane the product can read.
type MeshControlPlaneState string

const (
	// MeshControlPlaneUnconfigured: nothing is scraping — not even a failed
	// scrape landed.
	MeshControlPlaneUnconfigured MeshControlPlaneState = "unconfigured"
	// MeshControlPlaneUnreachable: the scrape ran and the target did not
	// answer. A wrong endpoint and a dead control plane look the same from
	// here, and both are the operator's to tell apart.
	MeshControlPlaneUnreachable MeshControlPlaneState = "unreachable"
	// MeshControlPlaneUnrecognised: the target answered, and nothing this
	// product knows how to read came back. The control-plane surface is
	// Istio-shaped, and this is the state that says so.
	MeshControlPlaneUnrecognised MeshControlPlaneState = "unrecognised"
	// MeshControlPlaneOK: recognised metrics arrived in the window.
	MeshControlPlaneOK MeshControlPlaneState = "ok"
)

// MeshControlPlane is the health of the service mesh's control plane over the
// window: is it still programming the data plane, and is the data plane
// accepting what it is told?
//
// Available is the load-bearing field. A control plane nobody scrapes reports
// zero rejected configs, which reads as perfect health — so absence is stated
// rather than rendered as zeros, the same way the green module reports "no
// RAPL" instead of 0 W. Every number below is meaningless unless Available.
type MeshControlPlane struct {
	// Available is a shorthand for State == MeshControlPlaneOK, kept because
	// every existing reader means exactly that by it.
	Available bool
	// State says WHY a control plane is silent, which "not available" never
	// could — and each answer has a different fix (see the AEP,
	// design/2026-08-26-control-plane-diagnosis.md).
	State MeshControlPlaneState
	// Kind names the control plane whose metrics were recognised, empty
	// otherwise. Exactly one is implemented; it is reported rather than assumed
	// so the screen can say which one it read.
	Kind     string
	LastSeen time.Time
	// ConnectedProxies is the latest value in the window, not a sum: it is a
	// gauge, and summing scrapes would multiply it by the scrape count.
	ConnectedProxies uint64
	// Pushes attempted, and configuration the proxies REFUSED. The second is
	// the signal nothing else carries: a rejected push means the control plane
	// and the data plane disagree, and the fleet keeps serving the last config
	// it accepted — indistinguishable from health at every other layer.
	Pushes          uint64
	RejectedConfigs uint64
	// ConvergenceP95Ms is how long a config change takes to reach the proxies.
	ConvergenceP95Ms float64
	// The three below are POINTERS, unlike everything above them, and the
	// difference is deliberate. They arrive only from a widened scrape
	// keep-list, so an install running an older chart has a control plane that
	// is genuinely available and simply does not publish them. Nil means "this
	// install does not collect it"; zero would mean "collected, and it was
	// zero" — which for WriteTimeouts is the difference between "no proxy
	// missed its config" and "we are not looking".
	//
	// PushP95Ms is istiod's own send latency, distinct from convergence: one is
	// how long the control plane took, the other includes the proxies acking.
	// Together they say WHICH side is slow.
	PushP95Ms *float64
	// WriteTimeouts are pushes that never landed — a proxy too slow or too gone
	// to receive its configuration.
	WriteTimeouts *uint64
	// ConfigEvents is how much Kubernetes config churn istiod is reacting to.
	// High and rising is a control plane thrashing rather than converging.
	ConfigEvents *uint64
	// ListenerConflicts is configuration the control plane could not program
	// because two pieces of it claim one listener: istiod keeps serving the
	// one it picked and the other is silently dropped. A gauge of the last
	// push, summed across istiod instances — not a rate.
	ListenerConflicts *uint64
	// QueueP95Ms is how long a push waited in istiod's queue before being
	// sent. With PushP95Ms (the send) and ConvergenceP95Ms (send plus ack) it
	// completes the account of where a slow push spends its time.
	QueueP95Ms *float64
}

// MeshScrapeState is the control-plane diagnosis reused for the data plane:
// the same three silences (nobody scraping, target not answering, target
// answering with nothing recognised) apply to a proxy scrape, and they have
// the same three fixes. One type, so a screen showing both reads them alike.
type MeshScrapeState = MeshControlPlaneState

// MeshSecurityCounts is how much traffic reached a destination under each
// transport security policy the proxy reported, over the window.
//
// Requests and connections are kept apart because they are different units: a
// request is one HTTP/gRPC exchange, a connection is one TCP session that may
// carry thousands of them or none. Adding them would produce a number nobody
// can act on. Unknown is the proxy's own word for "could not tell" (Istio
// reports it for traffic it saw but did not terminate), and it is NOT
// plaintext: folding it into either side would invent a certainty the proxy
// declined to claim.
type MeshSecurityCounts struct {
	MTLSRequests, PlaintextRequests, UnknownRequests          uint64
	MTLSConnections, PlaintextConnections, UnknownConnections uint64
}

// MeshCaller is one workload that sent traffic to a destination. Units are
// requests for HTTP/gRPC callers and connections for TCP callers — the number
// ranks callers so the loudest plaintext one is first; it does not measure
// them, and MeshSecurityCounts is where the measurement lives.
type MeshCaller struct {
	Namespace, Workload string
	Units               uint64
}

// MeshWorkloadSecurity is what one destination workload's proxy said about the
// traffic it received: how much came over mTLS, how much in the clear, and who
// sent the clear part. A workload with series in the window and zero traffic
// is still listed — observed and idle is a fact, and dropping it would make an
// idle workload look unmeshed.
type MeshWorkloadSecurity struct {
	Namespace, Workload string
	// Reporter is which proxy's account these numbers come from, after the
	// preference rule: destination beats waypoint beats source. A destination's
	// own sidecar knows whether the connection it accepted was mTLS; the
	// caller's sidecar only knows what it tried to send. Both report the same
	// edge, and summing them would count every request twice — so exactly one
	// side is kept per destination, and this field says which.
	Reporter         string
	Counts           MeshSecurityCounts
	PlaintextCallers []MeshCaller
	LastSeen         time.Time
}

// MeshEdgeSecurity is MeshWorkloadSecurity resolved to one (caller, destination)
// pair: the same counts, the same reporter preference, kept per edge so the
// map can colour a link by the security policy its own traffic used.
type MeshEdgeSecurity struct {
	SourceNamespace, Source, TargetNamespace, Target string
	Reporter                                         string
	Counts                                           MeshSecurityCounts
}

// MeshSecurity is the data plane's own account of its traffic over the window:
// per destination workload and per edge, how much was encrypted.
//
// Available carries the same weight it carries on MeshControlPlane: a data
// plane nobody scrapes reports zero plaintext requests, which reads as a fully
// encrypted mesh — the exact lie this surface exists to prevent. State says why
// nothing arrived. Targets are the scrape's own report of which proxies it
// reached, so a fleet of thirty proxies with four unreachable is stated rather
// than silently under-counted.
type MeshSecurity struct {
	Available bool
	State     MeshScrapeState
	LastSeen  time.Time
	// TargetsUp / TargetsTotal are from the scrape-report series, one target
	// per proxy pod. TargetsDown names up to ten of the unreached ones as
	// "namespace/pod": enough to act on, bounded so a dead fleet does not
	// return the whole cluster.
	TargetsUp, TargetsTotal uint64
	TargetsDown             []string
	Workloads               []MeshWorkloadSecurity
	Edges                   []MeshEdgeSecurity
}

// MeshCallerOutcome is one caller's requests to a destination and how many of
// them the destination answered with a 5xx — the split that says whether a
// failing workload is failing for everyone or for one client.
type MeshCallerOutcome struct {
	Namespace, Workload string
	Requests, Errors5xx uint64
}

// MeshRequestBreakdown is one destination workload's requests over the window,
// by the dimensions the proxy attaches to each: the response flag (the proxy's
// own reason for an outcome — upstream reset, no healthy upstream, circuit
// broken — which no application span carries), the destination version the
// request landed on, and the caller with its error count.
//
// Measured, not Available: the whole data plane's availability is
// MeshSecurity's to state; this says only whether THIS workload had any
// request series in the window. Flags and versions arrive verbatim from the
// proxy: "-" is its word for "no flag" and "unknown" for "no version label",
// and rewriting either would hide that the proxy said it.
type MeshRequestBreakdown struct {
	Measured            bool
	Reporter            string
	ResponseFlags       map[string]uint64
	DestinationVersions map[string]uint64
	Callers             []MeshCallerOutcome
}

// MeshZtunnelHealth is the node proxy's own count of its work: how many
// workloads each ztunnel pod is carrying, how many it has been told about and
// not yet wired, and how often its connection to the control plane was cut.
// Active and pending are gauges summed across pods at their latest value;
// terminations are a counter's delta over the window. Pods is how many ztunnel
// instances reported, so a cluster of five nodes showing three is visible.
type MeshZtunnelHealth struct {
	Measured                                                           bool
	ActiveWorkloads, PendingWorkloads, XDSConnectionTerminations, Pods uint64
}

// ZoneTraffic is the byte volume exchanged between two availability zones over
// the window. Zones are node topology, not workload identity: the pair count is
// bounded by how many zones a cluster spans, which is why this can be collected
// without the per-workload flow stream. Same-zone traffic never appears — the
// sensor drops it before export — so every row is a zone crossing.
//
// Reads the otel_metrics_* tables, so callers must gate on the infra-metrics
// module, same as NetworkEdges.
type ZoneTraffic struct {
	SrcZone string
	DstZone string
	Bytes   uint64
}

// TagKey is one business tag key and a bounded sample of the values seen on it.
// Values are for populating a filter control, not for counting: the sample is
// truncated and carries no frequency.
type TagKey struct {
	Key    string
	Values []string
}

// ServiceLabel carries a service's dominant grouping labels, resolved from
// ResourceAttributes over entry spans (argMax by span volume — a service whose
// spans disagree collapses to its single most common value). Used by the
// service-health module to auto-group services by namespace when config does
// not assign them. Either field may be empty (SDK apps that set neither).
type ServiceLabel struct {
	Service          string
	K8sNamespace     string // ResourceAttributes['k8s.namespace.name']
	ServiceNamespace string // ResourceAttributes['service.namespace']
	// Environment is the declared deployment environment: the current semconv
	// key deployment.environment.name, falling back to the deprecated
	// deployment.environment. "" = no environment dimension.
	Environment string
	// DeclaredTier is the raw ResourceAttributes['avuru.tier'] value. It is NOT
	// validated here: application telemetry is untrusted input, so the health
	// package validates it and falls back on garbage rather than failing.
	DeclaredTier string
}

// ServiceWorkload is the Kubernetes workload a service's telemetry says it
// runs as: the owner of the pods that emitted its spans, read from the
// k8sattributes processor's resource attributes. Zero when the service's spans
// carry no owner attribute, which is a real answer — it means the collector
// was never told to add them, not that the workload does not exist.
type ServiceWorkload struct {
	Namespace string
	Workload  string
}

// OverviewQuery filters TraceOverview.
type OverviewQuery struct {
	Tenant     string
	Tenants    []string // resolved tenant set; empty means []string{Tenant}
	Range      TimeRange
	Service    string // optional
	ExcludeAux bool   // drop health-check/metrics/control-plane traffic
}

// OperationStats aggregates RED metrics for one (service, operation) pair
// over entry spans (Server/Consumer).
type OperationStats struct {
	Service    string
	Operation  string
	Count      uint64
	ErrorCount uint64
	// RefusedCount is server-side 4xx, counted apart from errors so an
	// operation that turns most callers away is visible without moving the
	// error rate alerts fire on.
	RefusedCount uint64
	P50          time.Duration
	P95          time.Duration
	P99          time.Duration
}

// TraceCursor is a keyset-pagination cursor. It carries both the timestamp and
// the root-span duration so it works whichever sort key is active (Duration for
// "slowest", Timestamp otherwise); TraceID is the tiebreaker. Both fields are
// always encoded; only the one matching Order is compared.
type TraceCursor struct {
	Timestamp time.Time
	Duration  time.Duration
	TraceID   string
}

// TraceQuery filters SearchTraces. Zero values mean "no filter".
type TraceQuery struct {
	Tenant      string
	Tenants     []string // resolved tenant set; empty means []string{Tenant}
	Range       TimeRange
	Service     string
	Operation   string
	Status      string            // "", "ok", "error"
	Tags        map[string]string // span-attribute equality filters
	Order       string            // "", "newest" (default), "oldest", "slowest"
	MinDuration time.Duration
	MaxDuration time.Duration
	ExcludeAux  bool // drop health-check/metrics/control-plane traffic
	Limit       int
	Cursor      *TraceCursor
}

// TraceSummary is one root span with per-trace aggregates.
type TraceSummary struct {
	TraceID       string
	RootService   string
	RootOperation string
	StartTime     time.Time
	Duration      time.Duration
	SpanCount     uint64
	ErrorCount    uint64
	// RefusedCount is the trace's server-side 4xx spans — requests a server
	// turned away. Counted apart from ErrorCount, never folded into it; see
	// refusedSpanExpr.
	RefusedCount uint64
	StatusCode   string
	// HTTPStatus is the representative span's HTTP status code, 0 when it
	// carries none. The list shows the code itself rather than the word "OK",
	// which a 403 is not.
	HTTPStatus uint16
}

// TracePage is a page of summaries plus the cursor for the next page (nil at
// the end).
type TracePage struct {
	Traces     []TraceSummary
	NextCursor *TraceCursor
}

// SpanEvent is one span event (exception, message, ...).
type SpanEvent struct {
	Time       time.Time
	Name       string
	Attributes map[string]string
}

// Span is one span of a trace, ready for waterfall rendering.
type Span struct {
	TraceID            string
	SpanID             string
	ParentSpanID       string
	Service            string
	Operation          string
	Kind               string
	ScopeName          string // instrumentation library, e.g. "@opentelemetry/instrumentation-http"
	ScopeVersion       string
	StartTime          time.Time
	Duration           time.Duration
	StatusCode         string
	StatusMessage      string
	Attributes         map[string]string
	ResourceAttributes map[string]string
	Events             []SpanEvent
}

// Trace is a full span tree.
type Trace struct {
	TraceID string
	Spans   []Span
}

// BreakdownDimension names the span property a breakdown groups by. It is a
// CLOSED set: the dimension reaches SQL as a column expression, so accepting an
// arbitrary string here would be an injection seam. The two parameterised
// dimensions (AttributeKey/ResourceKey) carry their key as data instead, bound
// as a query argument like every other filter value.
type BreakdownDimension string

const (
	BreakdownService   BreakdownDimension = "service"
	BreakdownOperation BreakdownDimension = "operation"
	BreakdownKind      BreakdownDimension = "kind"
	BreakdownStatus    BreakdownDimension = "status"
	// BreakdownAttribute groups by SpanAttributes[Key] — the span's own
	// property (http.route, db.system, messaging.destination...).
	BreakdownAttribute BreakdownDimension = "attribute"
	// BreakdownResource groups by ResourceAttributes[Key] — a property of the
	// workload that emitted the span (k8s.namespace.name, deployment.environment,
	// a business tag under avuru.tag.*).
	BreakdownResource BreakdownDimension = "resource"
)

// BreakdownScope selects WHICH spans a breakdown counts. The three answers are
// genuinely different questions, and collapsing them is how a chart comes to
// mean nothing:
//
//   - ScopeEntry — Server/Consumer spans: "requests each service SERVED".
//     The same population RED and the operation overview aggregate, so a
//     breakdown by service reconciles with the numbers beside it.
//   - ScopeRoot — parentless spans only: "requests that ENTERED the estate",
//     one row per trace. A service appears here only when traffic starts at it,
//     so this is the breakdown that answers "where does our traffic come from".
//   - ScopeAll — every span. The only scope whose duration sum double-counts
//     (a parent's duration contains its children's), so it is for span-shape
//     questions, never for "where does the time go".
type BreakdownScope string

const (
	ScopeEntry BreakdownScope = "entry"
	ScopeRoot  BreakdownScope = "root"
	ScopeAll   BreakdownScope = "all"
)

// BreakdownQuery filters TraceBreakdown. The filter fields mirror TraceQuery so
// a breakdown and the trace list beneath it describe the same population.
type BreakdownQuery struct {
	Tenant  string
	Tenants []string // resolved tenant set; empty means []string{Tenant}
	Range   TimeRange
	// GroupBy is the dimension; Key is its map key for attribute/resource and
	// is ignored otherwise.
	GroupBy     BreakdownDimension
	Key         string
	Scope       BreakdownScope
	Service     string
	Operation   string
	Status      string            // "", "ok", "error", "refused"
	Tags        map[string]string // span-attribute equality filters
	MinDuration time.Duration
	MaxDuration time.Duration
	ExcludeAux  bool // drop health-check/metrics/control-plane traffic
	// Limit caps the groups RETURNED, not the groups counted: everything past
	// it is folded into Breakdown.Other so the parts still sum to the whole.
	Limit int
}

// BreakdownGroup is one slice of a breakdown — a distinct value of the grouping
// dimension with its RED numbers.
type BreakdownGroup struct {
	// Key is the dimension value. Empty means the spans carried no such
	// attribute; the API reports that as its own group rather than dropping the
	// rows, because "how much of my traffic is unlabelled" is the question a
	// tagging rollout is actually asking.
	Key          string
	Count        uint64
	ErrorCount   uint64
	RefusedCount uint64
	// DurationSum is the total wall time of the group's spans. It is what makes
	// a treemap answer "where does the time go" rather than "what is called
	// most" — a rare, slow operation and a frequent, fast one look identical
	// under count and nothing alike under this.
	DurationSum time.Duration
	P50         time.Duration
	P95         time.Duration
	P99         time.Duration
}

// Breakdown is a grouped aggregate over spans, plus the totals needed to render
// it as a part-of-whole chart honestly.
type Breakdown struct {
	Groups []BreakdownGroup
	// Total is the aggregate over EVERY matching span, including the groups
	// past Limit. A treemap sized against the returned rows alone would silently
	// redraw itself as 100% whenever the tail was cut, so the tail is reported.
	Total BreakdownGroup
	// GroupCount is how many distinct values exist in total — the number that
	// tells a reader the returned rows are a top-N of something much larger.
	GroupCount uint64
}

// HeatmapQuery filters TraceHeatmap.
type HeatmapQuery struct {
	Tenant          string
	Tenants         []string // resolved tenant set; empty means []string{Tenant}
	Range           TimeRange
	Service         string
	Operation       string
	Tags            map[string]string // span-attribute equality filters
	ExcludeAux      bool              // drop health-check/metrics/control-plane traffic
	TimeBuckets     int
	DurationBuckets int
}

// HeatmapCell is one non-empty cell (sparse encoding).
type HeatmapCell struct {
	TimeBucket     int
	DurationBucket int
	Count          uint64
	ErrorCount     uint64
}

// Heatmap is a latency × time histogram over root spans.
type Heatmap struct {
	TimeBucket     time.Duration   // width of one time bucket
	DurationBounds []time.Duration // upper bound per duration bucket (log2)
	Cells          []HeatmapCell
}

// LogCursor is a keyset-pagination cursor for logs: full-precision timestamp
// plus a (Service,TraceId,SpanId) tiebreaker to avoid skips/duplicates.
type LogCursor struct {
	Timestamp time.Time
	Service   string
	TraceID   string
	SpanID    string
	// Legacy keeps a cursor received in the former three-part ordering on that
	// ordering until the pagination chain is exhausted.
	Legacy bool
}

// LogSource is one branch of a composed log read: records from any of
// Services whose Body contains, for EVERY list in BodyAll, at least one of
// that list's needles. No BodyAll means every record of those services. The
// needles are matched exactly — pod and Service names are lowercase by the
// API server's own rule, and the exact match is the cheap one.
type LogSource struct {
	Category string
	Services []string
	BodyAll  [][]string
}

// LogQuery filters SearchLogs. Zero values mean "no filter".
type LogQuery struct {
	Tenant  string
	Tenants []string // resolved tenant set; empty means []string{Tenant}
	Range   TimeRange
	Service string
	// Sources, when set, replace Service: the page is the union of the
	// sources, still one stream in one order under one cursor — which is why
	// they are one query and not several.
	Sources []LogSource
	// MatchNone distinguishes an unavailable requested source from an absent
	// source filter. It prevents a proxy-only request from silently widening to
	// every log when no proxy can be resolved.
	MatchNone bool
	// SourceCategories filters an unscoped search by the user-facing source
	// families. Subject-scoped searches express the same choice through
	// Sources, whose body needles tie proxy lines to the selected workloads.
	SourceCategories []string
	MinSeverity      string // "", or a severity name (e.g. "ERROR") — matches >= its number
	Query            string // full-text substring on Body (case-insensitive)
	// Tags are equality filters. Keys under the business-tag prefix
	// (avuru.tag.*) match the emitting workload's resource attributes; any
	// other key matches the record's own log attributes.
	Tags   map[string]string
	Limit  int
	Cursor *LogCursor
}

// LogRecord is one log row, ready for the table and trace correlation.
type LogRecord struct {
	Timestamp  time.Time
	Severity   string
	Service    string
	Source     string
	Body       string
	TraceID    string
	SpanID     string
	Attributes map[string]string
}

// LogPage is a page of records plus the cursor for the next page (nil at end).
type LogPage struct {
	Logs       []LogRecord
	NextCursor *LogCursor
}

// REDQuery filters REDSeries. Empty Service means the busiest TopN services.
type REDQuery struct {
	Tenant     string
	Tenants    []string // resolved tenant set; empty means []string{Tenant}
	Range      TimeRange
	Service    string
	Points     int // series buckets (<=0 → backend default)
	TopN       int // services when Service == "" (<=0 → backend default)
	ExcludeAux bool
}

// REDPoint is one time bucket of a service's RED series.
type REDPoint struct {
	Time       time.Time
	Count      uint64
	ErrorCount uint64
	P50        time.Duration
	P95        time.Duration
	P99        time.Duration
}

// REDSeries is one service's rate/errors/duration over time (entry spans).
type REDSeries struct {
	Service string
	Points  []REDPoint
}

// InfraQuery filters ListNodeStats / ListPodStats (kubeletstats metrics).
type InfraQuery struct {
	Tenant  string
	Tenants []string // resolved tenant set; empty means []string{Tenant}
	Range   TimeRange
	Node    string // optional: only pods scheduled on this node
	Points  int    // series buckets over Range (<=0 → backend default)
	Limit   int    // pods only: max rows (<=0 → backend default)
}

// MetricPoint is one time-bucketed sample of a series.
type MetricPoint struct {
	Time  time.Time
	Value float64
}

// NodeStat is one node's latest utilization plus short usage series.
type NodeStat struct {
	Name            string
	CPUUsage        float64 // cores
	MemoryUsage     uint64  // bytes
	MemoryAvailable uint64  // bytes
	NetworkRxRate   float64 // bytes/s averaged over Range
	NetworkTxRate   float64 // bytes/s averaged over Range
	PodCount        uint64
	CPUSeries       []MetricPoint
	MemorySeries    []MetricPoint
}

// PodStat is one pod's latest utilization.
type PodStat struct {
	Name        string
	Namespace   string
	Node        string
	Workload    string  // deployment/statefulset/daemonset when known
	CPUUsage    float64 // cores
	MemoryUsage uint64  // bytes
}

// ProfileSample is one ingested profiling sample: a stack (leaf-first
// frames) observed for a service with an aggregate value. The backend
// deduplicates stacks by hash.
type ProfileSample struct {
	Tenant    string
	Timestamp time.Time
	Service   string
	// SampleType is "<type>:<unit>" from the profile (e.g. "samples:count").
	SampleType string
	Frames     []string // leaf-first
	Value      uint64
	Node       string
	Pod        string
	Container  string
}

// ProfileQuery filters ProfileFlamegraph / ListProfiledServices.
type ProfileQuery struct {
	Tenant  string
	Tenants []string // resolved tenant set; empty means []string{Tenant}
	Range   TimeRange
	Service string // required for ProfileFlamegraph
}

// ProfiledService is one service with profiling data in the range.
type ProfiledService struct {
	Name    string
	Samples uint64 // total sample value
}

// FlameNode is one frame in an aggregated flame graph. Value is inclusive
// (self + children); Self is the value sampled exactly at this frame.
// Children are ordered by Value descending.
type FlameNode struct {
	Name     string
	Value    uint64
	Self     uint64
	Children []*FlameNode
}

// AgentQuery filters ListAgentNodes. Window is the lookback within which a
// node counts as "reporting".
type AgentQuery struct {
	Tenant  string
	Tenants []string      // resolved tenant set; empty means []string{Tenant}
	Window  time.Duration // <=0 → backend default
}

// AgentNode is one node with sensor data inside the window. Per-signal
// freshness is nil when that signal has no data from the node — the agent
// inventory is DERIVED from telemetry (no heartbeat protocol until OpAMP,
// v0.2).
type AgentNode struct {
	Node     string
	LastSeen time.Time // newest event across all signals
	Traces   *time.Time
	Logs     *time.Time
	Metrics  *time.Time
	Profiles *time.Time
}

// SignalStats summarizes one telemetry signal's stored data.
type SignalStats struct {
	Signal          string // "traces" | "logs"
	Rows            uint64
	Bytes           uint64 // uncompressed
	CompressedBytes uint64
	Oldest          *time.Time // nil when the signal has no data
	Newest          *time.Time
	// TTLDays is the retention ClickHouse is actually enforcing, read off the
	// tables' TTL expression; 0 when no table for the signal declares one.
	// Reported next to the configured retention because the two can disagree —
	// a chart value changed after the tables were created only takes effect
	// once the migration re-applies the TTL, and until then the number in
	// values.yaml is a wish rather than a fact.
	TTLDays int
}

// DiskStats is one ClickHouse storage disk's capacity.
type DiskStats struct {
	Name       string
	FreeBytes  uint64
	TotalBytes uint64
}

// SystemStats is backend storage health for the System Status view.
type SystemStats struct {
	Signals []SignalStats
	Disks   []DiskStats
}

// TenantSignalUsage is one signal's footprint for ONE project (or, for an
// aggregate, the union of its members). Rows and time bounds are exact —
// they are counted with the tenant filter — but EstimatedBytes is not: parts
// are shared across tenants, so a project's share of a table's compressed
// bytes can only be apportioned by row count. It is labeled an estimate
// everywhere it is shown rather than presented as a measurement.
type TenantSignalUsage struct {
	Signal         string
	Rows           uint64
	EstimatedBytes uint64
	Oldest         *time.Time
	Newest         *time.Time
	// RowsPerMinute is the recent ingest rate, measured over the last hour, so
	// "is this project still sending?" has a number and not just a timestamp.
	RowsPerMinute float64
}

// TenantUsage is one project's share of the store, per signal.
type TenantUsage struct {
	Signals []TenantSignalUsage
}

// SchemaStatus compares the migration ledger against what this install's
// module set expects. Deliberately NOT a Store interface method: it is
// backend-specific bookkeeping rather than a query, and the API receives it as
// an accessor func (like the hot-reloaded config accessors), which keeps every
// existing Store fake untouched.
type SchemaStatus struct {
	Ready    bool
	Database string
	Expected []string
	Applied  []string
	Missing  []string
}

// ErrorIssueQuery filters SearchErrorIssues. Zero values mean "no filter".
type ErrorIssueQuery struct {
	Tenant  string
	Tenants []string // resolved tenant set; empty means []string{Tenant}
	Range   TimeRange
	Status  string // "", "unresolved", "resolved", "ignored" (unresolved includes regressed)
	Service string
	Query   string // case-insensitive substring on type + message
	Sort    string // "", "lastSeen" (default), "count", "firstSeen"
	Limit   int
}

// ErrorStatsQuery aggregates the same issue set SearchErrorIssues would return,
// so a stats band and the list beneath it can never disagree.
type ErrorStatsQuery struct {
	Tenant      string
	Tenants     []string // resolved tenant set; empty means []string{Tenant}
	Range       TimeRange
	Status      string // same set as ErrorIssueQuery.Status
	Service     string
	Query       string
	Points      int // histogram buckets; <=0 or >500 means 48
	TopServices int // busiest services to return; <=0 means 5, capped at 20
}

// ErrorServiceCount is one service's share of the occurrences in the window.
type ErrorServiceCount struct {
	Service string
	Events  uint64
}

// ErrorStats is the aggregate behind the Errors screen's stats band. The three
// issue counts use the query window to decide which issues exist (all-time
// aggregates decide new/regressed); Events, Histogram and TopServices count
// occurrences inside the window only.
type ErrorStats struct {
	Issues        uint64 // issues active in the window matching the filters
	NewIssues     uint64 // of those, first seen (all-time) inside the window
	Regressed     uint64 // of those, resolved and then seen again
	Events        uint64 // occurrences inside the window across matching issues
	BucketSeconds int
	Histogram     []ErrorHistogramPoint
	TopServices   []ErrorServiceCount // descending by Events
}

// ErrorIssue is a fingerprint-grouped error, with all-time aggregates so first/
// last seen and regression are correct regardless of the query window.
type ErrorIssue struct {
	Fingerprint uint64
	Service     string
	Type        string
	Message     string
	Source      string
	Status      string // effective status: unresolved | resolved | ignored
	Regressed   bool   // resolved but seen again since — needs attention
	FirstSeen   time.Time
	LastSeen    time.Time
	Count       uint64
	LastTraceID string
}

// ErrorEventCursor is keyset pagination for an issue's occurrence list.
type ErrorEventCursor struct {
	Timestamp time.Time
	TraceID   string
	SpanID    string
}

// ErrorEventQuery lists the occurrences of one issue (by fingerprint).
type ErrorEventQuery struct {
	Tenant      string
	Tenants     []string // resolved tenant set; empty means []string{Tenant}
	Fingerprint uint64
	Range       TimeRange
	Limit       int
	Cursor      *ErrorEventCursor
}

// ErrorEvent is one occurrence of an issue.
type ErrorEvent struct {
	Timestamp   time.Time
	Service     string
	Type        string
	Message     string
	Stacktrace  string
	TraceID     string
	SpanID      string
	Source      string
	Environment string
	SdkName     string
	SdkVersion  string
	Attributes  map[string]string
}

// ErrorEventPage is a page of occurrences plus the next cursor (nil at end).
type ErrorEventPage struct {
	Events     []ErrorEvent
	NextCursor *ErrorEventCursor
}

// ErrorHistogramPoint is one time bucket of an issue's occurrence count.
type ErrorHistogramPoint struct {
	Time  time.Time
	Count uint64
}

// AuthUser is one local or SSO user (auth core). PasswordHash is bcrypt and
// empty for SSO-only users.
type AuthUser struct {
	ID           string
	Email        string
	Name         string
	PasswordHash string
	Origin       string // "local" | "oidc"
	Disabled     bool
	OidcGroups   []string // raw IdP groups from last SSO login; empty for local
	UpdatedAt    time.Time
}

// AuthGrant is role-on-scope for one user. Scope is a project name or "*".
type AuthGrant struct {
	UserID string
	Scope  string
	Role   string // "admin" | "editor" | "viewer"
}

// AuthSession is one server-side session. TokenHash is hex(sha256(token)):
// the raw token exists only in the cookie.
type AuthSession struct {
	TokenHash string
	UserID    string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Project is one UI-managed project. ID is immutable (the tenant slug used in
// data and the X-Avuru-Tenant header); Label is display-only; Members is the
// aggregate set (empty for a leaf project — populated in Phase 3).
type Project struct {
	ID      string
	Label   string
	Members []string
	// RetentionDays is how long this project keeps telemetry, in days. 0 means
	// inherit the install's global retention — the common case, and what the
	// column defaults to. A shorter window is enforced by the hub's retention
	// trimmer (TrimTenant), not by a table TTL: the telemetry tables are shared
	// across tenants and a TTL expression cannot be per-value.
	RetentionDays int
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// AuthIngestKey is one per-project ingest credential (auth Plan C). KeyHash is
// hex(sha256(raw)) — the raw key is shown to the admin once at creation and
// never stored. Prefix is the raw key's first 12 chars, kept in clear for UI
// identification ("avuruk_ab12…"). Revocation is a tombstone.
type AuthIngestKey struct {
	KeyHash   string
	Project   string
	Name      string
	Prefix    string
	CreatedBy string
	Revoked   bool
	CreatedAt time.Time
}

// AuthToken is one personal API token (design/2026-08-13-api-tokens.md).
// TokenHash is hex(sha256(raw)) — the raw token is shown to its owner once at
// creation and never stored. Prefix is the raw token's first 12 chars, kept
// in clear for UI identification ("avurut_ab12…"). It carries no grants of
// its own: resolution reads the owner's, live, on every request, so a role
// change reaches every token that user holds without hunting them down.
// Revocation is a tombstone.
type AuthToken struct {
	TokenHash  string
	UserID     string
	Name       string
	Prefix     string
	ExpiresAt  time.Time // zero = never expires
	LastUsedAt time.Time // zero = never used
	Revoked    bool
	CreatedAt  time.Time
}

// OAuth token kinds. Access tokens authorize a request; refresh tokens buy a
// new pair and can do nothing else.
const (
	OAuthTokenAccess  = "access"
	OAuthTokenRefresh = "refresh"
)

// OAuthClient is a registration. Registering grants NOTHING — a client can do
// nothing at all until a person consents. Name, ClientURI and LogoURI are
// SELF-DECLARED by whoever registered and are never verified, which is why the
// consent screen presents them as unverified and shows the redirect host too:
// the host is the one fact a person can actually check.
type OAuthClient struct {
	ClientID        string
	Name            string
	RedirectURIs    []string
	GrantTypes      []string
	TokenAuthMethod string
	SecretHash      string // "" = public client, PKCE only
	Scope           string
	SoftwareID      string
	ClientURI       string
	LogoURI         string
	RegisteredIP    string
	LastUsedAt      time.Time
	Revoked         bool
	CreatedAt       time.Time
}

// OAuthGrant is one consent, by one person, to one client, for one project.
// It is the unit a user revokes in "connected applications", and revoking it
// invalidates every token minted under it on the next request.
type OAuthGrant struct {
	GrantID   string
	ClientID  string
	UserID    string
	Scope     string
	Project   string
	Resource  string
	Revoked   bool
	CreatedAt time.Time
}

// OAuthAuthCode is a one-shot authorization code. Bound to the client, the
// exact redirect URI, the PKCE challenge and the resource, so a code observed
// in transit cannot be redeemed anywhere else. The challenge METHOD is not
// stored because only S256 is ever accepted.
type OAuthAuthCode struct {
	CodeHash    string
	ClientID    string
	UserID      string
	GrantID     string
	RedirectURI string
	Resource    string
	Scope       string
	Project     string
	Challenge   string
	ExpiresAt   time.Time
	Consumed    bool
	CreatedAt   time.Time
}

// OAuthToken is an access or refresh token, stored only as a hash. Resource
// lives here rather than in a signed claim so it is re-read on every request:
// that is what makes an MCP token unusable against the rest of the API rather
// than merely discouraged from it.
type OAuthToken struct {
	TokenHash  string
	Kind       string
	GrantID    string
	ClientID   string
	UserID     string
	Resource   string
	Scope      string
	Project    string
	ExpiresAt  time.Time
	LastUsedAt time.Time
	Revoked    bool
	CreatedAt  time.Time
}

// CostQuery filters the cost module's reads. Reserved capacity is a
// cluster-object fact and usage is a time series, so both halves are read over
// the same window and the same tenant set — a mismatch there would report a
// workload as reserving nothing simply because its objects landed in another
// project.
type CostQuery struct {
	Tenant  string
	Tenants []string // resolved tenant set; empty means []string{Tenant}
	Range   TimeRange
	Limit   int // workloads only: max rows (<=0 → backend default)
}

// WorkloadCost is one workload's reserved capacity against what it used.
//
// Reserved is averaged over the window rather than sampled once: a workload
// that scaled from 2 replicas to 10 reserved more for part of the window, and
// the last sample would report only the end state.
//
// Used carries a peak as well as a mean, because they answer different
// questions and only one of them bounds a right-sizing decision. A request
// cannot be cut below the peak without risking eviction; the mean says how
// much of the time the peak was not happening.
//
// ReservedCPUCores == 0 with a non-zero used is NOT missing data: it is a
// workload that declared no request at all — unschedulable by accident,
// first to be evicted, invisible to every quota. The API reports it as such.
type WorkloadCost struct {
	Workload         string
	Namespace        string
	ReservedCPUCores float64
	ReservedMemBytes float64
	UsedCPUCoresPeak float64
	UsedCPUCoresMean float64
	UsedMemBytesPeak float64
	UsedMemBytesMean float64
	Pods             uint64
}

// NodeCost is one node's allocatable capacity, how much of it is spoken for by
// requests, and how much is actually being used. "89% requested, 12% used" is
// one sentence about two very different problems.
type NodeCost struct {
	Node                string
	AllocatableCPUCores float64
	AllocatableMemBytes float64
	RequestedCPUCores   float64
	RequestedMemBytes   float64
	UsedCPUCores        float64
	UsedMemBytes        float64
}

// GreenQuery filters ServiceEnergy / NodeEnergy (module green). Metric names
// and attribute keys come from the green module's config — the backend must
// not hardcode Kepler naming (an AEP verify item; operators can rename
// without a rebuild).
type GreenQuery struct {
	Tenant  string
	Tenants []string // resolved tenant set; empty means []string{Tenant}
	Range   TimeRange
	// PodEnergyMetrics / NodeEnergyMetrics name the cumulative CPU-energy
	// counters (joules). A query sums deltas across ALL named metrics because
	// Kepler may split energy zones across several metrics.
	PodEnergyMetrics  []string
	NodeEnergyMetrics []string
	// PodNameAttr / PodNamespaceAttr are the metric-attribute keys carrying
	// pod identity on the energy series, joined to the kubeletstats resource
	// attributes for workload attribution.
	PodNameAttr      string
	PodNamespaceAttr string
	// Interval is the bucket width of the Points series (<=0 → backend
	// default derived from Range). Deliberately a duration where sibling
	// queries carry a Points count: the counter-delta math needs
	// deterministic wall-clock bucket boundaries (toStartOfInterval), so a
	// future "harmonize to Points" cleanup must not change this.
	Interval time.Duration
}

// EnergyPoint is one time bucket of an energy series (Wh).
type EnergyPoint struct {
	Time      time.Time
	WattHours float64
}

// ServiceEnergy is one service's energy over a window for ONE quality tier:
// the Wh total plus the bucketed series. An empty Service is the
// unattributed bucket — energy whose pod could not be mapped to a workload
// (the coverage-ratio denominator's missing part, per the green AEP).
// Quality is "measured" (Kepler/RAPL), "estimated" (tdp-estimator), or ""
// (a series with no avuruobs_quality attribute at all — pre-AEP data or a
// misconfigured sensor; callers must not assume "" means measured). A
// service with both measured and estimated energy in the window appears as
// TWO rows, one per quality — callers must never sum across Quality values
// without being explicit about it (the green TDP estimation AEP: never
// silently blend).
type ServiceEnergy struct {
	Service   string
	Quality   string
	WattHours float64
	Points    []EnergyPoint
}

// NodeEnergy is one node's energy over a window for ONE quality tier (Wh
// total + bucketed series) — same Quality semantics as ServiceEnergy.
type NodeEnergy struct {
	Node      string
	Quality   string
	WattHours float64
	Points    []EnergyPoint
}

// NodeCoverage reports, per node, whether it contributed measured,
// estimated, or no green energy in the window — closing the green-carbon
// AEP review's follow-up (the RAPL-less share was invisible before this).
// "Known nodes" is the node universe visible in recent telemetry (the same
// k8s.node.name resource attribute the whole infra view keys on), not a
// heartbeat protocol. AbsentNodes = KnownNodes - MeasuredNodes -
// EstimatedNodes (a node reporting BOTH tiers, which shouldn't normally
// happen per-node but isn't impossible on a heterogeneous multi-NIC node,
// counts toward both — AbsentNodes is therefore a lower bound in that edge
// case, never negative).
type NodeCoverage struct {
	KnownNodes     int
	MeasuredNodes  int
	EstimatedNodes int
	AbsentNodes    int
	// Nodes names the known-node universe (sorted), so callers can render
	// per-node detail — including absent nodes at zero — without a second
	// known-nodes query drifting from the counts above.
	Nodes []string
}

// AIQuery filters the AI-observability reads (module ai). It reads
// otel_traces — an application's model calls arrive as ordinary spans — so
// unlike green and cost it depends on no metrics module and no schema of its
// own. See design/2026-08-27-ai-observability.md.
type AIQuery struct {
	Tenant  string
	Tenants []string
	Range   TimeRange
	// Service narrows to one calling service; Model to one model. Both take
	// the same values the corresponding rows report, so a row is its own
	// filter.
	Service string
	Model   string
	Tags    map[string]string
	// ExcludeAux drops the product's own telemetry, exactly as the trace
	// search does.
	ExcludeAux bool
	Limit      int
}

// AIModelUsage is one model's traffic over the window. The same shape carries
// the totals row, where Model and Provider are empty.
//
// Four counters exist to keep the screen from reporting a confident wrong
// number, and each guards a different way of being wrong:
//
//   - Truncated is not an error. The call succeeded and hit the token ceiling;
//     folding it into Errors would overstate failure, and dropping it would
//     hide the commonest cause of a malformed answer.
//   - CallsWithoutUsage is the population excluded from the token sums. A call
//     that never reported usage is not a call that used nothing.
//   - CallsFromRequestModel counts rows attributed to the model REQUESTED
//     because nothing said what answered — a weaker claim, and labelled.
//   - CallsWithContent counts calls still carrying prompt or completion text.
//     The module never renders it; it reports that it is arriving, which is
//     the one thing an operator cannot otherwise discover.
type AIModelUsage struct {
	Model    string
	Provider string

	Calls     uint64
	Errors    uint64
	Refused   uint64
	Truncated uint64

	CallsWithoutUsage     uint64
	CallsFromRequestModel uint64
	CallsWithContent      uint64

	InputTokens  uint64
	OutputTokens uint64

	P50 time.Duration
	P95 time.Duration
	P99 time.Duration
}

// AIUsage is the model table and the window's totals from ONE read. Total
// covers every model call in the window, including those past the limit, so
// the summary above a truncated table still describes the whole window and a
// tail can be derived rather than invented.
type AIUsage struct {
	Models []AIModelUsage
	Total  AIModelUsage
	// ModelCount is the number of DISTINCT models in the window — which is not
	// len(Models) whenever the limit bit.
	ModelCount uint64
}

// AICallerUsage is one calling service's traffic to one model: spend with an
// owner. Quantiles are deliberately absent — latency belongs to the model, and
// a p99 over a handful of calls from one service is noise wearing a number.
type AICallerUsage struct {
	Service   string
	Model     string
	Calls     uint64
	Errors    uint64
	Truncated uint64
	// CallsWithoutUsage matters here for the same reason it does per model: a
	// row whose every call reported nothing has no token total, and printing
	// one as 0 would read as "this service is free".
	CallsWithoutUsage uint64
	InputTokens       uint64
	OutputTokens      uint64
}

// AIToolUsage is one tool's traffic inside an agent turn: how often it ran, how
// often it failed, how long it took, and which services invoked it.
//
// Tokens are deliberately absent. A tool execution spends no tokens of its own
// — the model call that decided to invoke it is where the spend is — and a zero
// token column here would read as "this tool is free" rather than "tokens are
// not the unit". Latency is present for the opposite reason: a slow tool is the
// commonest reason a turn is slow, and it is the one number the model table
// cannot show.
type AIToolUsage struct {
	// Tool is gen_ai.tool.name, falling back to the span name when the
	// instrumentation did not set it — a tool that ran is worth reporting
	// under a weaker name rather than dropping.
	Tool string

	Calls   uint64
	Errors  uint64
	Refused uint64

	// NamedBySpan counts calls whose name came from the span rather than from
	// gen_ai.tool.name. Counted, not hidden, for the same reason
	// CallsFromRequestModel is: it is a weaker attribution and the screen says so.
	NamedBySpan uint64

	// Callers are the distinct services that invoked this tool, capped. The
	// count is separate because the list is truncated and a count of 40 next
	// to ten names is the honest way to say so.
	Callers     []string
	CallerCount uint64

	P50 time.Duration
	P95 time.Duration
	P99 time.Duration
}

// AIServiceSpend is month-to-date traffic for one (calling service, model)
// pair — the rows a spend budget is evaluated over.
//
// Grouped by MODEL as well as service because cost is applied per model from
// the operator's declared rates: collapsing to a service total here would make
// the price unresolvable, and a budget denominated in money would have nothing
// to multiply. Unlimited and unordered: a budget measured over a truncated
// table would measure the top N and call it the estate.
type AIServiceSpend struct {
	Service      string
	Model        string
	Calls        uint64
	InputTokens  uint64
	OutputTokens uint64
}

// AIWorkload is one registered application, agent or runner under a project
// (design/2026-09-22-ai-gateway.md). Kind is application|agent|runner.
type AIWorkload struct {
	ID          string
	Project     string
	Name        string
	Kind        string
	Owner       string
	Environment string
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Gateway key states. pending is a row inserted before the upstream key exists
// (two-phase create); active carries the upstream id; revoked stays for
// attribution of telemetry the key emitted while live.
const (
	AIGatewayKeyPending = "pending"
	AIGatewayKeyActive  = "active"
	AIGatewayKeyRevoked = "revoked"
)

// AIGatewayKey is one per-workload gateway credential. Project and WorkloadID
// are immutable after insert. The raw secret is never stored.
type AIGatewayKey struct {
	ID           string
	Project      string
	WorkloadID   string
	Name         string
	UpstreamName string
	UpstreamID   string
	Prefix       string
	State        string
	ExpiresAt    *time.Time
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// AIGatewayKeyOwner is what the collector's attribution processor asks for:
// who owns telemetry carrying this upstream key id.
type AIGatewayKeyOwner struct {
	Project  string
	Workload string
	Key      string
}

// Store is the telemetry query seam implemented by storage backends.
type Store interface {
	Ping(ctx context.Context) error
	SystemStats(ctx context.Context) (SystemStats, error)
	ListServices(ctx context.Context, q ServiceQuery) ([]ServiceStats, error)
	// ServicePresence reports which service names reported the named signals in
	// the window. It is the fallback for a name ListServices does not know:
	// ListServices is entry-span-derived, so a service shipping only logs, or
	// only client spans, is invisible to it — and answering "that service
	// reported nothing" about a live workload is worse than answering slowly.
	//
	// signals is resolved by the caller from its module set (see Signal).
	// Empty returns nil without querying.
	ServicePresence(ctx context.Context, q ServiceQuery, signals []Signal) ([]ServicePresence, error)
	// ServiceLabels returns each service's dominant grouping labels (namespace)
	// over the same entry-span population as ListServices. Used by the
	// service-health module to auto-group unassigned services by namespace.
	ServiceLabels(ctx context.Context, q ServiceQuery) ([]ServiceLabel, error)
	// ServiceWorkload resolves one service to the workload its spans came
	// from, weighted by span count the same way ServiceLabels resolves a
	// namespace — so the two agree about the same service.
	ServiceWorkload(ctx context.Context, q ServiceQuery, service string) (ServiceWorkload, error)
	ServiceEdges(ctx context.Context, q ServiceQuery) ([]ServiceEdge, error)
	// CollapsedEdges recovers the app→app dependencies a service mesh hides,
	// by walking each trace's parent chain across the transport spans named in
	// `transport` (the classified proxy/gateway set, resolved by the caller).
	// An empty set means no mesh and the call is free — implementations return
	// without querying. Core: it reads otel_traces, like ServiceEdges.
	CollapsedEdges(ctx context.Context, q ServiceQuery, transport []string) ([]ServiceEdge, error)
	// TagKeys returns the business tags (avuru.tag.*) present on telemetry in
	// the window with a bounded sample of each one's values, for filter
	// discovery.
	TagKeys(ctx context.Context, q ServiceQuery) ([]TagKey, error)
	// NetworkEdges derives service→service edges from OBI network flow metrics
	// (otel_metrics_sum). It reads the metrics tables, so callers must gate it
	// on the infra-metrics module being active (the tables exist only then).
	// VirtualTargets derives the infrastructure dependencies (databases, caches,
	// message brokers) that appear only in their callers' exit spans. Core: it
	// reads otel_traces, so it needs no module gate.
	VirtualTargets(ctx context.Context, q ServiceQuery) ([]VirtualTarget, error)
	NetworkEdges(ctx context.Context, q ServiceQuery) ([]ServiceEdge, error)
	// NetworkEdgeHealth returns per-edge RTT p95 + failed-connection counts from
	// OBI's TCP-stats metrics. Same infra-metrics gating as NetworkEdges.
	NetworkEdgeHealth(ctx context.Context, q ServiceQuery) ([]NetworkEdgeHealth, error)
	// ZoneTraffic returns bytes exchanged per (src zone, dst zone) pair over the
	// window, from the sensor's inter-zone counters. Same infra-metrics gating
	// as NetworkEdges, and the same cumulative-counter caveat.
	ZoneTraffic(ctx context.Context, q ServiceQuery) ([]ZoneTraffic, error)
	// MeshControlPlane summarises the service mesh's control plane over the
	// window. Reads the metrics tables (the scrape lands there), so the same
	// infra-metrics gating as NetworkEdges applies on top of the mesh module.
	MeshControlPlane(ctx context.Context, q ServiceQuery) (MeshControlPlane, error)
	// MeshSecurity is the data plane's own account of its traffic: per
	// destination and per edge, how much went over mTLS and who sent the rest.
	// Same tables, same gating as MeshControlPlane.
	MeshSecurity(ctx context.Context, q ServiceQuery) (MeshSecurity, error)
	// MeshRequestBreakdown is one destination workload's requests by response
	// flag, destination version, and caller outcome, over the window.
	MeshRequestBreakdown(ctx context.Context, q ServiceQuery, namespace, workload string) (MeshRequestBreakdown, error)
	// MeshZtunnelHealth is the node proxies' own count of their work, summed
	// across the ztunnel pods that reported in the window.
	MeshZtunnelHealth(ctx context.Context, q ServiceQuery) (MeshZtunnelHealth, error)
	// RecordCheckResult appends one endpoint probe's outcome. Append-only: a
	// check that flapped is a fact worth keeping, not state to overwrite.
	//
	// Takes the storage shape rather than the scheduler's: `checks` imports
	// `health`, `health` imports `storage`, so a storage method typed on
	// checks.Result would close an import cycle. cmd/hub adapts between them,
	// which is where the two halves already meet.
	RecordCheckResult(ctx context.Context, r CheckResult) error
	// CheckResults returns one endpoint check's recent outcomes, newest first.
	// Owned by the service-health module (migration 0020).
	CheckResults(ctx context.Context, q CheckQuery) ([]CheckResult, error)
	// LatestCheckStates returns up to perCheck recent results per check in the
	// window — what the consecutive-failure rule needs, and no more.
	LatestCheckStates(ctx context.Context, q ServiceQuery, perCheck int) (map[string][]CheckResult, error)
	TraceOverview(ctx context.Context, q OverviewQuery) ([]OperationStats, error)
	// TraceBreakdown groups spans by one dimension for the part-of-whole views
	// (treemap, donut) and the top-N tables built on the same numbers.
	TraceBreakdown(ctx context.Context, q BreakdownQuery) (Breakdown, error)
	SearchTraces(ctx context.Context, q TraceQuery) (TracePage, error)
	// GetTrace/FindSpanTrace/LogsForTrace (and the error-issue reads below)
	// take the resolved tenant set — same semantics as the Tenants query
	// field, but with no single-tenant fallback: callers pass at least one.
	GetTrace(ctx context.Context, tenants []string, traceID string) (Trace, error)
	// FindSpanTrace resolves the trace containing spanID, or ErrNotFound.
	FindSpanTrace(ctx context.Context, tenants []string, spanID string) (traceID string, err error)
	TraceHeatmap(ctx context.Context, q HeatmapQuery) (Heatmap, error)
	SearchLogs(ctx context.Context, q LogQuery) (LogPage, error)
	LogsForTrace(ctx context.Context, tenants []string, traceID string) ([]LogRecord, error)
	ListNodeStats(ctx context.Context, q InfraQuery) ([]NodeStat, error)
	ListPodStats(ctx context.Context, q InfraQuery) ([]PodStat, error)
	PodConnections(ctx context.Context, q InfraQuery) ([]PodConnection, error)
	ListAgentNodes(ctx context.Context, q AgentQuery) ([]AgentNode, error)
	// ListTenants returns tenants observed in recent data (projects
	// auto-discovery; config-defined projects merge in at the API layer).
	ListTenants(ctx context.Context) ([]string, error)
	REDSeries(ctx context.Context, q REDQuery) ([]REDSeries, error)
	WriteProfileSamples(ctx context.Context, samples []ProfileSample) error
	ListProfiledServices(ctx context.Context, q ProfileQuery) ([]ProfiledService, error)
	ProfileFlamegraph(ctx context.Context, q ProfileQuery) (FlameNode, error)
	// Error tracking (module error-tracking).
	SearchErrorIssues(ctx context.Context, q ErrorIssueQuery) ([]ErrorIssue, error)
	// ErrorStats aggregates the issue set SearchErrorIssues would return.
	ErrorStats(ctx context.Context, q ErrorStatsQuery) (ErrorStats, error)
	GetErrorIssue(ctx context.Context, tenants []string, fingerprint uint64) (ErrorIssue, error)
	ListErrorEvents(ctx context.Context, q ErrorEventQuery) (ErrorEventPage, error)
	ErrorIssueHistogram(ctx context.Context, tenants []string, fingerprint uint64, r TimeRange, points int) ([]ErrorHistogramPoint, error)
	// SetErrorIssueStatus records a triage decision (unresolved|resolved|ignored).
	SetErrorIssueStatus(ctx context.Context, tenant string, fingerprint uint64, status string) error
	// Green energy (module green; requires infra-metrics — the pod→workload
	// attribution reads kubeletstats resource attributes). ServiceEnergy
	// returns per-service Wh totals + bucketed series over the window,
	// heaviest first; a row with empty Service is the unattributed bucket.
	// NodeEnergy is the per-node equivalent from the node counters; the
	// summary endpoint joins it with NodeCoverage's node universe for the
	// per-node table.
	// Storage returns energy only (Wh) — carbon factors never enter SQL;
	// gCO2e is computed by callers.
	ServiceEnergy(ctx context.Context, q GreenQuery) ([]ServiceEnergy, error)
	NodeEnergy(ctx context.Context, q GreenQuery) ([]NodeEnergy, error)
	NodeCoverage(ctx context.Context, q GreenQuery) (NodeCoverage, error)
	// Cost (module cost).
	WorkloadCosts(ctx context.Context, q CostQuery) ([]WorkloadCost, error)
	NodeCosts(ctx context.Context, q CostQuery) ([]NodeCost, error)
	// AI observability (module ai): per-model and per-caller usage read from
	// the gen_ai.* attributes on spans core already stores. No schema, no
	// collection, no metrics dependency.
	//
	// Prices never enter SQL — AIModels returns tokens, and the API layer
	// applies the operator's declared rates, the same separation green keeps
	// for its carbon factors.
	AIModels(ctx context.Context, q AIQuery) (AIUsage, error)
	AICallers(ctx context.Context, q AIQuery) ([]AICallerUsage, error)
	AITools(ctx context.Context, q AIQuery) ([]AIToolUsage, error)
	AISpendByService(ctx context.Context, q AIQuery) ([]AIServiceSpend, error)
	// AI gateway (module ai, flag aiGateway). Save* upsert by (Project, ID);
	// callers set UpdatedAt so the newest row wins. ResolveAIGatewayKeys maps
	// upstream key ids to their owners and INCLUDES revoked keys — a span
	// emitted while the key was live is still that workload's span.
	SaveAIWorkload(ctx context.Context, w AIWorkload) error
	SaveAIGatewayKey(ctx context.Context, k AIGatewayKey) error
	ResolveAIGatewayKeys(ctx context.Context, upstreamIDs []string) (map[string]AIGatewayKeyOwner, error)
	// The two lists are bounded by limit (> 0). ListAIGatewayKeys returns the
	// live keys (active, pending) BEFORE the revoked ones, each newest first,
	// so a long rotation history can never push a live key out of the page.
	ListAIWorkloads(ctx context.Context, tenants []string, limit int) ([]AIWorkload, error)
	GetAIWorkload(ctx context.Context, project, id string) (AIWorkload, error)
	DeleteAIWorkload(ctx context.Context, project, id string) error
	ListAIGatewayKeys(ctx context.Context, project, workloadID string, limit int) ([]AIGatewayKey, error)
	GetAIGatewayKey(ctx context.Context, project, id string) (AIGatewayKey, error)
	// Alerting (module alerting).
	LoadAlertStates(ctx context.Context, tenant string) ([]AlertState, error)
	SaveAlertStates(ctx context.Context, states []AlertState) error
	AppendAlertHistory(ctx context.Context, entries []AlertHistoryEntry) error
	ListAlertHistory(ctx context.Context, q AlertHistoryQuery) ([]AlertHistoryEntry, error)
	// UI-managed alert channels (global, not per-tenant — the notification
	// payload carries the tenant). SaveAlertChannel upserts by Name;
	// DeleteAlertChannel returns ErrNotFound when no live channel has the name.
	ListAlertChannels(ctx context.Context) ([]AlertChannel, error)
	SaveAlertChannel(ctx context.Context, ch AlertChannel) error
	DeleteAlertChannel(ctx context.Context, name string) error
	// Collection overlay (runtime sensor toggle — design/
	// 2026-07-27-collection-control-plane.md). LoadCollectionOverlay returns
	// ErrNotFound when no overlay has ever been saved. SaveCollectionOverlay
	// upserts the singleton; saving an empty ("{}"-equivalent) Overlay is how
	// the API layer implements "reset to chart defaults" — there is no
	// separate delete method.
	LoadCollectionOverlay(ctx context.Context) (CollectionOverlay, error)
	SaveCollectionOverlay(ctx context.Context, ov CollectionOverlay) error
	// Rates overlay: the UI-authored rate table (design/
	// 2026-08-30-agents-budgets-and-rates.md). Same singleton idiom as the
	// collection overlay above; ErrNotFound means "never saved", which is the
	// empty overlay — chart-declared rates alone.
	LoadRatesOverlay(ctx context.Context) (RatesOverlay, error)
	SaveRatesOverlay(ctx context.Context, ov RatesOverlay) error
	// Auth (core): local users, per-project grants, server-side sessions.
	// GetAuthUserByEmail/GetAuthUser return ErrNotFound for unknown users;
	// disabled users ARE returned (callers decide). SaveAuthUser upserts by
	// ID. DeleteAuthUser tombstones a user (ErrNotFound if no live user has
	// the id); every read path then reports ErrNotFound too. It does NOT
	// touch the user's sessions or grants — callers that want those revoked
	// too must call RevokeAuthSessionsForUser/ReplaceAuthGrants(nil)
	// themselves. A later SaveAuthUser for the same ID resurrects a fresh
	// live row (SSO re-provisioning). ReplaceAuthGrants replaces the user's
	// grant set (tombstone missing scopes, upsert the rest). GetAuthSession
	// returns ErrNotFound for unknown, revoked or expired sessions.
	// RevokeAuthSession likewise returns ErrNotFound for a token that is
	// unknown, already revoked, or already expired.
	GetAuthUser(ctx context.Context, id string) (AuthUser, error)
	GetAuthUserByEmail(ctx context.Context, email string) (AuthUser, error)
	ListAuthUsers(ctx context.Context) ([]AuthUser, error)
	SaveAuthUser(ctx context.Context, u AuthUser) error
	DeleteAuthUser(ctx context.Context, id string) error
	ListAuthGrants(ctx context.Context, userID string) ([]AuthGrant, error)
	ReplaceAuthGrants(ctx context.Context, userID string, grants []AuthGrant) error
	CreateAuthSession(ctx context.Context, s AuthSession) error
	GetAuthSession(ctx context.Context, tokenHash string) (AuthSession, error)
	RevokeAuthSession(ctx context.Context, tokenHash string) error
	// RevokeAuthSessionsForUser revokes every live session belonging to
	// userID in one operation (keyed by user, not by token) — used on
	// password rotation, so a compromised account's existing cookies stop
	// working the moment the password changes. A no-op (nil error) when the
	// user has no live sessions.
	RevokeAuthSessionsForUser(ctx context.Context, userID string) error
	// UI-managed projects (Phase 1). Reads are live-only (tombstones filtered).
	// GetProject returns ErrNotFound for an absent or deleted id; SaveProject
	// upserts by ID; DeleteProject tombstones and returns ErrNotFound when no
	// live project has the id.
	ListProjects(ctx context.Context) ([]Project, error)
	GetProject(ctx context.Context, id string) (Project, error)
	SaveProject(ctx context.Context, p Project) error
	DeleteProject(ctx context.Context, id string) error
	// TrimTenant enforces a project's own retention window: it deletes that
	// tenant's telemetry older than cutoff and returns the tables it acted on.
	// It is the mechanism behind Project.RetentionDays — a per-tenant window
	// cannot be a table TTL — and is called only by the hub's retention
	// trimmer, never from a request path: a mutation is a part rewrite, not a
	// cheap delete. Doing nothing (no such table, a trim still running, no row
	// old enough) is success with an empty list, not an error.
	TrimTenant(ctx context.Context, tenant string, cutoff time.Time) ([]string, error)
	// TenantUsage reports what ONE project holds — rows, an apportioned byte
	// estimate, freshness and a recent ingest rate per signal — for the
	// per-project half of Settings → Status. tenants is the resolved set, so an
	// aggregate reports its members' union exactly as its screens read it.
	// Absent tables (module off) are skipped, never an error.
	TenantUsage(ctx context.Context, tenants []string, now time.Time) (TenantUsage, error)
	// UI-authored service health groups (module service-health). Chart-declared
	// groups stay in the ConfigMap and are NOT stored here — health.Resolver
	// merges the two and lets the config win a name collision (design/
	// 2026-08-07-service-groups-crud.md). Name is the identity, so
	// SaveServiceGroup upserts by it; DeleteServiceGroup tombstones and
	// returns ErrNotFound when no live group has the name.
	ListServiceGroups(ctx context.Context) ([]ServiceGroup, error)
	SaveServiceGroup(ctx context.Context, g ServiceGroup) error
	DeleteServiceGroup(ctx context.Context, name string) error
	// UI-authored OIDC group->role mapping rules. Chart-declared rules stay in
	// the OIDC ConfigMap and are NOT stored here — auth.MergeMapping merges the
	// two and lets the config win a name collision, same shape as
	// ListServiceGroups. Group is the identity, so SaveOIDCGroupMapping
	// upserts by it; DeleteOIDCGroupMapping tombstones and returns
	// ErrNotFound when no live rule has the group.
	ListOIDCGroupMappings(ctx context.Context) ([]OIDCGroupMapping, error)
	SaveOIDCGroupMapping(ctx context.Context, m OIDCGroupMapping) error
	DeleteOIDCGroupMapping(ctx context.Context, group string) error
	// ResetOIDCGroupMappings tombstones every UI-authored rule, returning the
	// install to exactly what the chart declares.
	ResetOIDCGroupMappings(ctx context.Context) error
	// Ingest keys (auth Plan C). GetIngestKeyByHash returns ErrNotFound for an
	// unknown OR revoked key (the gateway caches this as a negative verdict).
	// CreateIngestKey inserts a live key. ListIngestKeys returns the live keys
	// for one project, newest first. RevokeIngestKey tombstones by hash and
	// returns ErrNotFound when no live key with that hash exists in the project.
	CreateIngestKey(ctx context.Context, k AuthIngestKey) error
	GetIngestKeyByHash(ctx context.Context, keyHash string) (AuthIngestKey, error)
	ListIngestKeys(ctx context.Context, project string) ([]AuthIngestKey, error)
	RevokeIngestKey(ctx context.Context, project, keyHash string) error
	// Personal API tokens (design/2026-08-13-api-tokens.md). Same tombstone
	// shape as ingest keys, scoped by owner instead of project.
	// GetAuthTokenByHash returns ErrNotFound for an unknown OR revoked token,
	// but returns an EXPIRED token normally — expiry is decided one layer up
	// (in the auth package, not storage), so the owner can still see why it
	// stopped working. ListAuthTokens returns the live tokens for one user,
	// newest first, including expired ones, for the same reason.
	// RevokeAuthToken is scoped by userID as well as hash, so a revoke URL
	// cannot tombstone another user's token by guessing the hash.
	// TouchAuthToken re-inserts the row with a new LastUsedAt (a
	// ReplacingMergeTree upsert, not an ALTER) — callers are responsible for
	// debouncing this; storage does not.
	CreateAuthToken(ctx context.Context, t AuthToken) error
	GetAuthTokenByHash(ctx context.Context, tokenHash string) (AuthToken, error)
	ListAuthTokens(ctx context.Context, userID string) ([]AuthToken, error)
	RevokeAuthToken(ctx context.Context, userID, tokenHash string) error

	// OAuth 2.1 authorization server (design/2026-09-01-mcp-server.md, step 2).
	// Same tombstone shape as the credentials above. Everything an access token
	// authorizes is read from these rows on every request rather than carried
	// in a signed claim, so a revoked grant or a disabled user takes effect on
	// the next call.
	//
	// GetOAuthClient / GetOAuthGrant / GetOAuthTokenByHash return ErrNotFound
	// for unknown OR revoked rows. Expiry is decided one layer up, as it is for
	// API tokens.
	CreateOAuthClient(ctx context.Context, c OAuthClient) error
	GetOAuthClient(ctx context.Context, clientID string) (OAuthClient, error)
	ListOAuthClients(ctx context.Context) ([]OAuthClient, error)
	RevokeOAuthClient(ctx context.Context, clientID string) error

	CreateOAuthGrant(ctx context.Context, g OAuthGrant) error
	GetOAuthGrant(ctx context.Context, grantID string) (OAuthGrant, error)
	// ListOAuthGrants returns one user's live consents, newest first — the
	// "connected applications" list they revoke from.
	ListOAuthGrants(ctx context.Context, userID string) ([]OAuthGrant, error)
	// RevokeOAuthGrant is scoped by userID: a person revokes their OWN consent,
	// and passing the id alone would let one user revoke another's.
	RevokeOAuthGrant(ctx context.Context, userID, grantID string) error

	CreateOAuthAuthCode(ctx context.Context, c OAuthAuthCode) error
	GetOAuthAuthCode(ctx context.Context, codeHash string) (OAuthAuthCode, error)
	// ConsumeOAuthAuthCode marks a code used and returns ErrNotFound if it was
	// already consumed. See the single-use note in the api package: under more
	// than one replica this is a second line of defence, not the only one.
	ConsumeOAuthAuthCode(ctx context.Context, codeHash string) error

	CreateOAuthToken(ctx context.Context, t OAuthToken) error
	GetOAuthTokenByHash(ctx context.Context, tokenHash string) (OAuthToken, error)
	RevokeOAuthToken(ctx context.Context, tokenHash string) error
	// RevokeOAuthTokensForGrant kills the whole family at once — what a
	// detected refresh-token replay and an explicit revocation both need.
	RevokeOAuthTokensForGrant(ctx context.Context, grantID string) error
	TouchOAuthToken(ctx context.Context, tokenHash string, at time.Time) error
	TouchAuthToken(ctx context.Context, tokenHash string, at time.Time) error
}

// CollectionOverlay is the persisted runtime collection overlay (design/
// 2026-07-27-collection-control-plane.md). Overlay is an opaque JSON blob —
// its schema is owned and validated by package collection, not here.
type CollectionOverlay struct {
	Overlay   string
	UpdatedAt time.Time
	UpdatedBy string
}

// RatesOverlay is the persisted UI-authored rate table (design/
// 2026-08-30-agents-budgets-and-rates.md). Overlay is an opaque JSON blob —
// storage stores documents, the rates package owns their shape, exactly as
// CollectionOverlay above does.
type RatesOverlay struct {
	Overlay   string
	UpdatedAt time.Time
	UpdatedBy string
}

// ServiceGroup is a UI-authored service health group. It carries the wire
// shape of health.Group flattened (Tier as a plain string, the selector as two
// slices) so storage stays free of the health package's vocabulary — the
// conversion lives in health.Resolver, which owns the merge.
type ServiceGroup struct {
	Name       string
	Tier       string
	Namespaces []string
	Services   []string
	CreatedBy  string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// OIDCGroupMapping is one UI-authored IdP-group -> role-on-projects rule. It
// overlays the chart-declared mapping in the OIDC ConfigMap, which stays the
// base and stays hot-reloading; the hub never writes that ConfigMap.
type OIDCGroupMapping struct {
	Group     string
	Role      string
	Projects  []string
	CreatedBy string
	UpdatedAt time.Time
}

// AlertChannel is a UI-managed delivery channel (global, not per-tenant).
type AlertChannel struct {
	Name      string
	Type      string // "webhook" (v1)
	URL       string
	Secret    string
	UpdatedAt time.Time
}

// AlertState is the evaluator's durable memory for one rule×target: whether it
// is ok, pending (condition true, waiting out the `for` timer) or firing.
type AlertState struct {
	Tenant         string
	RuleName       string
	Target         string
	Status         string // ok | pending | firing
	Since          time.Time
	LastNotifiedAt time.Time
}

// AlertHistoryEntry is one fire/resolve event for the Alerts UI timeline.
type AlertHistoryEntry struct {
	Tenant   string
	RuleName string
	Target   string
	Kind     string // fired | resolved
	Status   string // the health status at the time (down|degraded|healthy)
	Reason   string
	FiredAt  time.Time
}

// AlertHistoryQuery filters ListAlertHistory.
type AlertHistoryQuery struct {
	Tenant  string
	Tenants []string // resolved tenant set; empty means []string{Tenant}
	Range   TimeRange
	Limit   int
}
