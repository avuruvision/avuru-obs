# AEP: AI gateway and efficiency observability — the spend you can govern

- **Date:** 2026-09-22
- **Author(s):** Berny ryders
- **Status:** Draft

## Summary

Add an **optional AI gateway shared across Avuru Obs projects**: applications,
agents and runners are registered under a project, receive their own gateway
credentials, and are held to model allowlists, monetary budgets and rate
limits that the gateway enforces before a request ever reaches a provider.
Their usage lands in the ClickHouse the install already runs, attributed to the
project and workload the credential belongs to — never to whatever the caller
claimed. A separate, opt-in local exporter reports RTK's shell-output
compression statistics as an *estimated* efficiency signal beside it.

**Bifrost OSS is the first gateway integration**, deployed as one replica with
its own persistent embedded store, so no additional database service is
required. Its multi-node governance is Enterprise-only, which is why v1 states
a single-replica limit rather than pretending otherwise
([Bifrost deployment constraints](https://docs.getbifrost.ai/features/governance/budget-and-limits)).

```mermaid
flowchart LR
    A[Applications and agents] --> G[Optional AI gateway]
    G --> P[Model providers]
    G -->|OTLP, authenticated| C[Gateway collector]
    R[RTK local exporter] -->|OTLP logs| C
    A -->|Agent and tool telemetry| C
    C --> CH[Existing ClickHouse]
    U[Avuru Obs UI] --> H[Hub]
    H -->|Query| CH
    H -->|Manage keys and policies| G
```

The hub stays outside model traffic and telemetry ingestion, exactly as it
stays outside the OTLP byte-path today.

## Motivation

The [AI module](2026-08-27-ai-observability.md) answers *what did the models
you were already calling add up to*, and the
[budgets AEP](2026-08-30-agents-budgets-and-rates.md) lets an operator put a
threshold on it. Both are **after the fact**: the spend has happened, the alert
fires, and the only lever is a conversation. Meanwhile every team that runs an
agent has quietly built its own key handling, its own model list and its own
idea of a budget, in application code the platform cannot see.

A gateway turns the threshold into a control. It is also the one place a
credential can be issued *per workload* rather than per provider account, which
is what makes "who spent this" answerable at all: a provider key shared by six
services attributes to none of them.

Ties to the [wedge](../AGENTS.md): the gateway is **off** on every existing
install and adds nothing to the first five minutes; an install that never
turns it on is byte-identical to today. Ties to the
[locked decisions](../agent_docs/architecture.md#locked-decisions-and-rationale):
reuse over rewrite (Bifrost as-is, pinned; the contrib bearer-token
authenticator; our own processor only for the tenant question nothing upstream
can answer), ClickHouse as the single store, the hub API as the client-agnostic
contract, and the enterprise seam kept: every new table carries `Project`, and
authorization goes through `auth.Identity` like every other route.

### Goals

- **Registration**: an application, agent or runner registered under an
  existing project with a name, owner and environment.
- **Credentials per workload**: separate gateway keys, with expiry, revocation
  and rotation; the raw secret shown once, as ingest keys and API tokens
  already are. Telemetry-ingest credentials stay separate. Provider
  credentials come from deployment secrets — the hub stores references and
  gateway identifiers, never a provider secret.
- **Policies**: model allowlists, monetary budgets, request and token rate
  limits. Gateway state is authoritative for enforcement; ClickHouse powers
  history.
- **Attribution you cannot forge**: managed usage is owned by the project and
  workload the *gateway-validated* key belongs to. Caller-supplied tenant
  labels are ignored on that path.
- **Honest accounting**: gateway-accounted spend, Obs price-based estimates and
  RTK savings are three different numbers and are labelled as three.
- **Efficiency**: RTK's daily snapshots as an *estimated shell-output token
  reduction*, per runner, never subtracted from provider usage.

### Non-goals

- **Strict spending ceilings.** A request that is already running when the
  budget is reached may finish and exceed it. The overrun is displayed, not
  hidden, and the product does not promise otherwise.
- **Horizontal gateway availability.** One bundled replica serves every
  project in v1. Multi-node is a later design.
- **Managing an external gateway.** An existing gateway can *send* telemetry;
  v1 management covers the bundled Bifrost integration only.
- **Image, audio, video and realtime accounting, evaluations, prompt
  inspection, MCP permission management, strict budget reservations.**
- **Per-session RTK attribution.** RTK's analytics are global on the machine
  that runs it; v1 binds an exporter to one project and one runner and stops
  there.

## Solution

### Where it lives

The gateway is a **feature of the `ai` module**, not a module of its own —
the same shape as runtime collection control inside core. A module gates a
signal family; this gates a component. Chart value `aiGateway.enabled`
(default `false`) deploys Bifrost, wires the collection path and registers
the management routes; `GET /api/v1/capabilities` gains an `aiGateway` entry
so a telemetry-only install keeps its AI screen and simply never shows the
management tabs. The chart refuses `aiGateway.enabled` without
`modules.ai.enabled`, since the screen that would manage it is off.

The `ai` module owns its first schema: `ai_workload` and `ai_gateway_key`,
in one migration tagged `{AI}`. They follow the `project` /
`auth_ingest_key` idiom — ReplacingMergeTree, `FINAL`, tombstones — because
they are the same kind of table: small, mutable, admin-authored.

### Deployment

- One `Deployment` (`replicas: 1`, `Recreate`) running the pinned Bifrost
  image **by digest**, a `PersistentVolumeClaim` for its embedded SQLite
  config and usage store, a `Service` on 8080 reachable **in-cluster only**.
  The chart's Ingress never routes to it; exposing inference externally is an
  operator recipe that allowlists the inference paths and nothing else.
- Bifrost's management API shares the inference port, so "private" is
  enforced by Bifrost's own admin authentication (`governance.auth_config`)
  with credentials from a chart-generated Secret that only the hub mounts.
  Applications hold a virtual key, which the management API does not accept.
- Provider connections are values → Secret references
  (`aiGateway.providers.<name>.existingSecret`); only an installation
  administrator edits them, by editing the release.
- Defaults: `client.enforce_auth_on_inference: true` (no key, no inference),
  content persistence **off** at the gateway's log store
  (`client.disable_content_logging: true`) **and** at its OTel connector
  (`disable_content_logging: true`) — the two are independent upstream
  ([content controls](https://docs.getbifrost.ai/features/observability/content-logging))
  — and additionally at our own gateway pipeline, since a redaction rule that
  already exists costs nothing to apply twice. Caching and cross-provider
  fallback stay off.
- **Availability contract.** An Obs outage does not stop already-configured
  inference: the gateway holds its own state. A gateway outage fails requests
  explicitly with the gateway's own error; nothing bypasses its controls.

### Collection: a trusted attribution path

The bundled gateway exports OTLP traces to the **gateway collector** on a
dedicated receiver (`otlp/aigateway`, gRPC 4337 / HTTP 4338), authenticated by
the contrib bearer-token extension with a chart-generated token that only the
Bifrost Deployment and the collector share. Ordinary OTLP clients hit 4317/4318
and never reach this receiver.

A new in-repo processor, `aiattribution`, runs on that receiver's pipeline
**before batch** (batch discards request context, and this processor needs it
for the same reason `tenantfromauth` does):

1. Reads Bifrost's `bifrost.virtual_key.id` span attribute (the name the
   qualification observed; see Deviations).
2. Resolves it to `(project, workload, key)` through the hub's
   `POST /internal/v1/ai/gateway-keys/resolve`, guarded by the existing
   `AVURUOBS_INGEST_INTERNAL_TOKEN`, with the same positive-and-negative cache
   and stale-grace the ingest-key authenticator uses — so a hub blip never
   drops gateway telemetry, and a revoked key still attributes the spans it
   emitted while live.
3. **Splits mixed-project batches**: spans are regrouped into one
   `ResourceSpans` per (original resource, project), each stamped with
   `avuru.tenant` (overwriting anything the sender carried),
   `avuru.ai.workload`, `avuru.ai.key` and `avuru.ai.managed = "true"`.
4. **Drops unmapped spans** — no key attribute, or an id the hub does not
   know — and counts them in `avuru_ai_attribution_dropped_total{reason}`,
   which the AI screen surfaces as a visible collection error. A record that
   cannot be owned is not written under a guessed owner.

The mapping is **immutable**: a key's project and workload are set at
creation and never updated. Moving a workload means a new key.

### Registration and governance

`hub/internal/aigateway` defines the adapter the hub manages through:

```go
type Adapter interface {
    Kind() string
    Status(ctx context.Context) (Status, error)
    CreateKey(ctx context.Context, req CreateKeyRequest) (CreatedKey, error)
    RevokeKey(ctx context.Context, upstreamID string) error
    FindKeyByName(ctx context.Context, name string) (UpstreamKey, error)
    GetPolicy(ctx context.Context, upstreamID string) (Policy, error)
    SetPolicy(ctx context.Context, upstreamID string, p Policy) error
    Usage(ctx context.Context, upstreamID string) (Usage, error)
}
```

Bifrost is the first implementation, over `/api/governance/virtual-keys`.
Upstream failures are **reported, never hidden**: a 5xx or a refused
connection surfaces as HTTP 502 with the gateway's own message, and the
Workloads screen says which operation failed.

Key creation is a two-phase write so an interrupted operation can be
reconciled rather than retried blind: the hub inserts the key row as
`pending` with a deterministic upstream name (`avuru:<project>:<workload>:<id>`),
creates the virtual key, then marks the row `active` with the upstream id.
Before any create, the handler reconciles the workload's pending rows that are
older than 60 seconds (a younger one may belong to a create still in flight),
looking each one's twin up by its exact upstream name: a twin that exists is
**revoked** upstream and the row marked revoked (its secret was never
delivered, so it is never adopted); a row without a twin is tombstoned. No
second key is ever minted for a row that already has one.

Project-scoped routes under `/api/v1/ai`, gated on the module *and* the
gateway flag:

| Route | Role |
|---|---|
| `GET /api/v1/ai/gateway` | Viewer — status, kind, inference endpoint, single-replica notice |
| `GET/POST /api/v1/ai/workloads`, `PUT/DELETE …/{id}` | Viewer reads; **project** Admin writes |
| `GET/POST …/{id}/keys`, `DELETE …/{id}/keys/{keyId}`, `POST …/rotate` | Viewer reads metadata; project Admin writes; the raw secret appears once |
| `GET/PUT …/{id}/keys/{keyId}/policy` | Viewer reads; project Admin writes |
| `GET …/{id}/usage` | Viewer — gateway-accounted spend and budget state |

"Project Admin" is `a.project(r, auth.RoleAdmin)` — a grant on *that*
project, not the global `securedAdmin`. Two projects cannot read, charge or
manage each other's workloads, and a forged `X-Avuru-Tenant` is refused by the
same check every other route uses.

### Usage and the three numbers

- **Gateway provider-attempt spans are the usage authority for managed
  traffic.** They carry `gen_ai.usage.*` and `gen_ai.usage.cost` and arrive
  on the trusted path with `avuru.ai.managed`. The existing AI reads gain a
  `Managed` filter and the model/caller tables show managed usage **apart**
  from application-reported usage rather than summing overlapping
  observations: an application span and the gateway span for the same call
  are both kept for debugging and counted once.
- **Obs price-based estimates** stay what they are — the operator's declared
  rates over token counts — and are labelled estimates beside the gateway's
  own accounting.
- **RTK savings** are a third column, labelled *estimated shell-output token
  reduction*, never subtracted from either of the above and never converted
  into a billing claim. RTK estimates tokens as bytes/4 and says so
  ([RTK analytics](https://github.com/rtk-ai/rtk/blob/master/docs/guide/analytics/gain.md)).
- Missing usage remains unknown, as the module already reports it.

### RTK exporter

An opt-in local binary, `avuruobs-rtk-exporter`, polls `rtk gain --all
--format json` every minute and emits **changed daily snapshots** as OTLP log
records to the gateway. Each exporter is bound to one project and one
registered runner (its ingest key and its `avuru.ai.workload`); it exports
only aggregate command counts and estimated tokens before and after — no
command text, paths or raw output. The hub reads the **latest snapshot per
(runner, day)** before aggregating, so repeated exports cannot inflate totals,
and surfaces resets (a day whose totals went down) and stale exporters (no
snapshot in the last two poll intervals). Because RTK's analytics are global
on a machine, repository-level attribution requires explicit local project
scoping and is out of v1.

### Alternatives considered

- **A new `ai-gateway` module.** A module gates a signal family across
  schema, pipeline, sensor and UI; this gates one deployable inside a family
  that already exists. A flag inside `ai` is the shape runtime collection
  control already established.
- **Attributing gateway spans by a caller-set resource attribute.** That is
  exactly the trust the ingest-key work replaced: anything the sender sets,
  the sender can forge. Attribution has to come from the credential the
  gateway validated.
- **Reusing the OTLP receiver on 4317/4318 with an ingest key per project.**
  One gateway serves every project, so one sender would need every project's
  key and a way to switch between them per span — which is the split this
  processor performs, done in the wrong place.
- **PostgreSQL for Bifrost's store.** It would be the install's second
  database for a component most installs do not run; the embedded store with
  a PVC keeps "no additional database service by default" true.
- **Forking the gateway when a capability is missing.** The qualification
  plan lists what v1 needs; a gap blocks the integration and is reported,
  rather than starting an unplanned fork.

## Verification

- **Gateway qualification (plan 1)** — pinned image by digest, a local mock
  provider, and executable checks for: native chat / Responses / Messages /
  embeddings; streaming usage; identity attributes on exported spans; content
  suppression at both upstream controls; budget rejection (402) and persisted
  budget state across a restart; revoked and expired keys and disallowed
  models failing before the provider. Output: a capability matrix in
  `docs/runbooks/ai-gateway-qualification.md`.
- **Unit (hub)** — adapter error mapping; the pending→active reconcile; key
  and workload validation; policy round-trip; the resolve endpoint's token
  guard and immutability.
- **Unit (collector)** — the processor's split, stamping, drop counting,
  cache and stale-grace.
- **ClickHouse integration** — workload/key CRUD and tombstones; managed
  usage read apart from application usage; latest-snapshot-per-day RTK
  aggregation with a repeated and a reset snapshot.
- **Chart** — `template-test.sh`: off by default renders nothing new; on
  renders Deployment, PVC, Secret, receiver, extension, processor and
  pipeline; refuses without `modules.ai.enabled`; Ingress never routes to the
  gateway.
- **Compose e2e (opt-in overlay)** — two projects cannot manage each other's
  workloads even with forged headers; a revoked key fails before the mock
  provider is reached; a budget blocks the next call while the in-flight
  overrun stays visible; streaming, cancellation, retry and missing-usage
  calls classify without double counting; no credential or content in
  `otel_traces`; a gateway restart preserves keys and budget state; the
  gateway keeps serving with the hub down.
- **Playwright** — Workloads and Access & budgets tabs render under the
  gateway capability and are absent without it; the raw key is shown once;
  an upstream failure is reported as such.
- **Upgrade** — a gateway-disabled upgrade renders identically to the
  previous chart and the first-data experience is unchanged.

## Roadmap

- [ ] AEP accepted
- [ ] Plan 1 — gateway qualification: `docs/agent/plans/2026-09-22-ai-gateway-1-qualification.md`
- [ ] Plan 2 — deployment and collection: `docs/agent/plans/2026-09-22-ai-gateway-2-deployment-collection.md`
- [ ] Plan 3 — registration and governance: `docs/agent/plans/2026-09-22-ai-gateway-3-registration-governance.md`
- [ ] Plan 4 — managed usage, correlated traces, RTK exporter and the Efficiency view (written after plan 1 pins the exported span shape)
- [ ] Plan 5 — bilingual docs, backup/restore runbook, capability matrix, single-instance and budget limitations (`docs-align`)

## Deviations recorded during implementation

Recorded 2026-12-08, after plan 3's final review; each one is what the code
and the qualification runbook now say.

- **Span attribute name.** Bifrost v2.2.1 exports the key id as
  `bifrost.virtual_key.id`, not `virtual_key_id` as this AEP first assumed
  (plan 1 qualification, row 6). The `aiattribution` processor reads the
  former.
- **The reconcile revokes, never adopts.** A pending row's upstream twin is
  revoked and the row marked revoked: the twin's secret was never shown to
  anyone, so adopting it would leave an active key nobody holds. The first
  text of this AEP said the row "becomes active".
- **The reconcile looks twins up by name, and only after a grace.** The
  adapter's `ListKeys` became `FindKeyByName`: at v2.2.1 the gateway's key
  list returns every key's secret unmasked (`redact_values` only arrived in
  v2.8.0), so the hub asks for one exact name at a time instead. Rows younger
  than 60 seconds are left alone so a concurrent create's fresh key is not
  revoked under it.
- **A policy write is read back.** At v2.2.1 an absent field in a key update
  means "unchanged", so the hub sends the whole policy on every write
  (allowlist, provider configs, budgets, rate limit, each with the empty value
  that clears it) and answers with the policy read back from the gateway; a
  gateway holding something other than what was sent is a 502 naming it.
- **Rotation renews the lifetime.** The replacement key gets the old key's
  lifetime counted from the rotation, not its deadline, so an expired key can
  be rotated. A key past its expiry keeps the hub state `active` (the gateway
  enforces expiry) and is flagged `expired` to the screen.
- **A key the gateway lost counts as revoked** when it is revoked.
- **Bounds.** At most 500 workloads per project and 20 live keys per
  workload (409 past either); both list queries carry a LIMIT, the key list
  ordering live keys first.

## Network exposure and the residual gap

The chart renders a NetworkPolicy for the gateway pod, on by default
(`aiGateway.networkPolicy.enabled`). Ingress only: the hub of the release,
pods in the release namespace carrying `avuru.obs/ai-gateway-client=true` and
every namespace in `aiGateway.networkPolicy.allowedNamespaces` may connect;
egress (providers, collector) is untouched. An empty list is the secure
default, so operators list their inference-client namespaces. A CNI that
enforces NetworkPolicy is required (k3s yes, kind's kindnet no).

Residual gap: Bifrost v2.2.1 answers an unauthenticated `POST /oauth2/register`
even with governance auth on (qualification runbook, F-oauth2-register), so a
caller that can reach the gateway can write client rows into its single-replica
store without bound. No access is granted. A NetworkPolicy works at layer 4: it
narrows who can reach the gateway and cannot block the path for an allowed
client. Follow-up: a Bifrost upgrade that gates the route (re-qualify), or a
path-allowlist proxy in the pod.

## Limits stated to users

- One gateway replica per install; horizontal availability is not offered.
- At most 500 workloads per project and 20 live keys per workload.
- Budgets reject *new* requests once recorded spend reaches the limit;
  in-flight requests may overrun, and the overrun is shown.
- Bifrost prices requests from its own model catalog, which it refreshes from
  upstream on a schedule; that is an outbound call the gateway makes, beside
  the provider calls it exists to make. It is documented, not hidden.
- RTK figures are estimates of shell-output reduction, not billing savings.
