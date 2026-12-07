# Avuru Obs

**All-in-one observability — traces, metrics, logs, continuous profiling.
Live in 5 minutes, zero code changes.**

[![CI](https://github.com/avuruvision/avuru-obs/actions/workflows/ci.yml/badge.svg)](https://github.com/avuruvision/avuru-obs/actions/workflows/ci.yml)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL_v3-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/avuruvision/avuru-obs?color=blue)](https://github.com/avuruvision/avuru-obs/releases)
[![Docs](https://img.shields.io/badge/docs-avuruobs.io-2ea44f)](https://avuruobs.io)

**[Documentation](https://avuruobs.io)** ·
**[How it compares](https://avuruobs.io/docs/compare)** ·
**[Quickstart](#quickstart)** · Live demo at demo.avuruobs.io — coming soon

Avuru Obs keeps every signal — traces, metrics, logs, profiles — in one storage
engine (ClickHouse), behind one binary control plane and one UI. eBPF
auto-discovers your services: install the Helm chart and watch the service map
light up — no SDK, no sidecars, no YAML archaeology.

![Avuru Obs service map — auto-discovered, no code changes](docs/images/service-map.png)

<details>
<summary><b>More screenshots</b> — trace waterfall, error tracking, service health, alerting, Green Obs</summary>

| | |
|---|---|
| ![Trace waterfall](docs/images/trace-waterfall.png) | ![Error tracking](docs/images/error-tracking.png) |
| ![Service health tiers](docs/images/service-health.png) | ![Alerting](docs/images/alerting.png) |
| ![Green Obs — energy & carbon per service](docs/images/green-dashboard.png) | |

</details>

> **Status: v0.16.0 released** (2026-09-07); `main` is under active development
> toward v0.17. See [CHANGELOG.md](CHANGELOG.md) for what shipped,
> [docs/agent/roadmap.md](docs/agent/roadmap.md) for where it's headed and
> [`agent_docs/architecture.md`](agent_docs/architecture.md) for the living
> architecture.

## How it works

```
sensor DaemonSet (eBPF: traces · RED · logs · profiles)
        │ OTLP
        ▼
gateway (minimal OTel Collector) ──► ClickHouse (all signals)
                                          ▲ SQL
hub (Go binary: API + OpAMP config plane)   ◄── UI (static SPA, own pod)
```

- **Zero-code**: OpenTelemetry eBPF Instrumentation (OBI) for traces + RED
  metrics, with the live service map derived from those traces; OTLP ingest
  for apps you've already instrumented. The map includes the dependencies that
  send no telemetry at all — the databases, caches and message brokers your
  services call — derived from those same traces, so the thing your latency is
  actually spent in is on the picture from the first five minutes.
- **One store**: ClickHouse for traces, metrics, logs, profiles, and flows.
- **Drop-in, and not only for OTLP**: point the exporters you already run at
  the gateway — OTLP, Jaeger, Zipkin, Prometheus remote-write or Loki push,
  one values flag per protocol, all default off. No SDK or code changes (a
  hard product requirement), and per-project ingest keys are enforced the
  same way whatever protocol the data arrived on. Dual-write to your existing
  backend while you evaluate, so adopting avuru-obs is a reversible decision.

Beyond the core signals, the day-2 layer:

- **Error tracking** — deduplicated, triageable issues derived in-database
  from spans and logs; browser SDKs report by changing a Sentry DSN (opt-in
  ingest endpoint).
- **Service health & alerting** — criticality tiers (T0/T1/T2) with
  critical-dependency propagation, and webhook notifications on health
  transitions.
- **Green Obs — energy & carbon** *(opt-in)* — per-service and per-node Wh and
  gCO2e from Kepler/RAPL, carbon budgets, and a CSRD-ready export that states
  its methodology. Before trusting the numbers in production, walk
  [the RAPL validation runbook](docs/runbooks/green-rapl-validation.md).
- **Auth & SSO** — secure-by-default login, per-project roles, OIDC single
  sign-on, and opt-in anonymous read access for public demos.
- **Modules** — one switch per signal family gates schema, pipeline, API and
  UI together; run only what you need. The newest is **MCP** (off by default):
  a Model Context Protocol server your agent reads the estate through — service
  health, dependencies, traces, logs and error issues — using a personal API
  token, with every call logged. Turning it on means telemetry leaves the
  cluster for your model provider, which is why it is yours to switch on.
- **Secure by default**: login + per-project RBAC out of the box, and
  enterprise SSO via any OIDC IdP (Keycloak, Entra, Okta, ...) in OSS — IdP
  groups map to per-project roles, `forceSSO` for IdP-only fleets — with no
  extra components (no oauth2-proxy, no Dex).
- **Projects you administer, and telemetry that proves whose it is** *(v0.3)* —
  create, rename and delete projects from the UI, then mint **per-project
  ingest keys**: in `enforce` mode the key decides where data lands, so a
  sender that lies about its tenant lands where its key says. Default `log`
  mode changes nothing about the pipeline, so the drop-in promise survives the
  upgrade.
- **Bring the senders you already run** *(v0.6)* — a fleet that already emits
  Jaeger, Zipkin, Prometheus remote-write or Loki push points those senders
  straight at the gateway: one values flag per protocol, every one default off,
  and ingest keys enforced identically whatever arrived. You can dual-write to
  the backend you run today while you decide, so adoption is reversible — and
  every protocol is exercised in CI against a real Helm install, so the
  compatibility claim is a gate rather than a sentence.
- **One instance, many clusters** *(v0.6)* — a second cluster installs the
  ingest half of the chart (`hub.enabled=false`) and writes to the central
  instance's store under its own project; one screen already spans them. No
  federation, no second UI, no second login — and the combinations that cannot
  work are refused at install time instead of rolling out and failing quietly.
- **A project keeps only what it is worth keeping** *(v0.6)* — set a shorter
  retention window on any UI-managed project: a noisy staging tenant need not
  hold thirty days of traces because production does. The hub trims that
  tenant's telemetry hourly, scoped by project, while the install-wide TTL stays
  the backstop — so the saving is real storage, not a dashboard filter.
- **Green that works on cloud VMs** *(v0.3)* — public-cloud instances expose no
  RAPL, so an opt-in power model fills the gap; every estimated number is
  labeled as such end to end and never blended with measured joules.
- **A demo you can hand to anyone** *(v0.3)* — one click signs a visitor in as
  a read-only viewer scoped to a single project; the shared password never
  reaches the browser.
- **Accounts you can administer** *(v0.4)* — the full user lifecycle from the
  UI (edit, reset, disable-first delete) plus self-service password rotation,
  with the review that built it closing three account-takeover paths.
- **Operate it from the UI** *(v0.5)* — per-signal collection switches the
  sensor follows in seconds (opt-in, behind a deliberately narrow Role),
  service groups, storage and access visibility, and the SSO group→role
  mapping all authored in Settings instead of `values.yaml`; a Dashboard
  landing screen answers "how is the estate doing" at a glance.
- **A map that survives a service mesh** *(v0.9)* — on a meshed cluster every
  call is intercepted, so a dependency graph either draws hops that are not
  dependencies or draws nothing at all. avuru-obs walks each trace's own
  ancestry across the proxies and shows the dependency underneath, naming the
  proxy it came through. The mesh toggle swaps representations rather than
  stacking them, so the same request is never counted twice.
- **The workload page an operator expects, and the logs no other screen joins**
  *(v0.16)* — on the mesh screen a workload opens on the cluster's own record
  of it: created when and by which controller, type, app and version, every
  label, the controller's annotations, each pod with the rollout it belongs
  to, a health verdict with the reason that decided it, and the routes and
  rules that reach it through its Services beside the policies that select
  it. Then a Logs tab that puts the workload's own lines, the ztunnel lines
  naming its pods and the waypoint lines naming its Service in one table
  under one cursor — three services the logs screen files apart, joined by
  the hub that knows the pods. When it cannot know them, it says so.
- **What the mesh was told, and what it did** *(v0.15)* — the sensor reads what
  ztunnel and the Envoy proxies report about themselves, per request and per
  connection, and the hub joins it to the PeerAuthentication that actually
  governs each workload. Every namespace, workload and edge gets a lock;
  "declared strict, observed plaintext" is a finding, not a silence; a proxy
  explains its refusals by response flag; every workload the cluster runs has
  a row whether or not it ever sent a span.
- **The mesh, and the control plane that programs it** *(v0.9)* — every proxy's
  load, latency and success rate, with the calls it carried in and out counted
  apart, so a proxy that has stopped forwarding is visible even while its own
  error rate looks fine. Plus the configuration your proxies **refused** — the
  one signal that says control plane and data plane disagree while the fleet
  keeps serving what it last accepted. With nothing scraped, the screen says so
  rather than reporting a comfortable zero.
- **Link faults the kernel already sees** *(v0.9)* — TCP retransmits beside RTT
  and failed connections on every edge: a link can lose packets and still
  measure fast, which is exactly the fault latency alone hides. And the
  per-edge attribution the map depends on is now asserted on a real eBPF
  cluster in CI, not assumed.
- **Health when nothing is calling** *(v0.9)* — a service with no traffic at
  3 a.m. is either idle or dead, and no amount of observed telemetry can tell
  you which. Scheduled probes attached to your health groups answer it, and
  because each probe emits a span of its own, a failing check links straight to
  the trace of the request that failed. Two consecutive failures move a group,
  never one.
- **What the cluster is costing, and what that buys** *(v0.10)* — a cluster is
  sized and billed for what its workloads *reserve*, so the gap between that and
  what they draw is money buying nothing. Every workload and node is ranked by
  that gap, with idle measured against the **peak** a workload reached and never
  its average — you cannot cut a request below the peak without risking the
  eviction that peak would cause. A workload declaring no request at all is
  called out as its own state, not shown as a zero. Rates are your numbers in
  `values.yaml`: there is no pricing API here, and nothing leaves the cluster to
  produce the figure.
- **A gateway you named anything at all** *(v0.10)* — transport classification
  could only read workload names, so a gateway an operator called `public-edge`
  had its hops drawn as application dependencies. The map now reads the labels
  a mesh writes on its own data plane — Gateway API, Istio, Linkerd — and
  believes them. Labels only ever promote a workload to transport, never demote
  one, so an install with none of them classifies exactly as it did before.
- **The model calls you are already sending** *(v0.11)* — an application
  calling a model emits spans like any other client, so the AI screen is built
  out of traces already in the store: which models the estate calls, how often,
  how they fail, and what they cost — priced from rates you declare, because
  there is no pricing API here and nothing leaves the cluster to produce the
  figure. A call whose instrumentation reported no token usage is counted and
  named rather than averaged in as zero, so the total is honestly a floor
  instead of a confident wrong number. Prompt and completion text is dropped at
  the gateway by default; the token counts survive.
- **Spend with a line you set, and the shape of a turn** *(v0.12)* — monthly
  budgets on tokens or money, per calling service or across the estate, firing
  through the alerting that already exists rather than a second notification
  path. A budget over models you have not priced is refused when the config is
  parsed, since a threshold measured against a floor comes in under it by being
  ignorant of half the spend. And an agent turn is drawn as the graph it is —
  weighted by time spent *inside* each node, with a tool the turn hit four
  times shown as one node and a count, because the loop is the thing worth
  seeing.
- **An agent can read the estate** *(v0.12)* — an MCP server at `POST /mcp`
  with six read-only tools over the traces, logs, error issues and health this
  install already stores, so a client investigates an incident instead of a
  person reading a screen and retyping what they saw. It authenticates with the
  personal tokens below, on the same permission model as every other endpoint.
  **Off by default**: what an agent reads leaves the cluster for whichever model
  provider you chose, and that is a decision to hand over rather than make for
  you.
- **A service's neighbourhood, drawn** *(v0.13)* — callers on the left, the
  service in the middle, what it depends on on the right, each arrow labelled
  with that path's rate and caller-side p95. It costs no extra request: the page
  was already reading those edges to fill two tables. A hop recovered across a
  mesh proxy reads `via <proxy>`, an edge nobody timed carries no latency rather
  than `0ms`, and a peer that never sent a span is outlined rather than filled —
  the picture claims nothing the tables would not.
- **Images with nothing to allowlist** *(v0.13)* — the gateway and the node
  agent are both first-party collector distros, carrying only the components
  their rendered config uses and pinning security floors upstream releases do
  not. Every image the chart pulls by default scans free of a fixable Critical
  or High, so a registry policy that blocks Criticals has nothing to except.
- **Personal API tokens** *(v0.5)* — scripts and CI call the API with
  `Authorization: Bearer avurut_…` instead of a scraped cookie: hashed at
  rest, shown once, resolving to the owner's live permissions, so disabling a
  user silences every token they hold.

## Quickstart

**Kubernetes (the real install).** The chart is published to GHCR as an OCI
artifact — no repo to add:

```bash
helm install avuruobs oci://ghcr.io/avuruvision/charts/avuruobs \
  --version <X.Y.Z> -n avuruobs --create-namespace
```

Or let the installer resolve the latest release and wait for rollout (it only
runs `helm`/`kubectl` against your current context — read it first if you like,
`--dry-run` prints the exact command):

```bash
curl -fsSL https://raw.githubusercontent.com/avuruvision/avuru-obs/main/deploy/install.sh | sh
```

The chart and every image we build are cosign-signed and multi-arch; see
[RELEASING.md](RELEASING.md#verifying-a-release) to verify a release.

**Laptop (no cluster, no checkout).** One compose file pulls the released
images and a demo app so the service map lights up immediately:

```bash
curl -fsSLO https://raw.githubusercontent.com/avuruvision/avuru-obs/main/deploy/compose/docker-compose.release.yaml
docker compose -f docker-compose.release.yaml up --wait   # then open http://localhost:3001
```

Full setup, sizing, and configuration: [`deploy/helm/README.md`](deploy/helm/README.md).

**From a terminal or a pipeline.** The Hub API is the contract; the web app is
one client of it. [`avuruobs`](clients/cli/README.md) is another, and it can
fail a deploy on a predicate:

```bash
# pick your platform from the release page; RELEASING.md shows how to verify it
curl -fsSL -o avuruobs https://github.com/avuruvision/avuru-obs/releases/latest/download/avuruobs_linux_amd64
chmod +x avuruobs
./avuruobs login --url https://obs.example.com --token avurut_…
./avuruobs health --fail-on 'status!=healthy'   # exit 2 when a group is not healthy
```

One command needs no hub and no install in the cluster. It lists the
certificates, key algorithms and TLS settings your cluster declares, through
your own `kubectl`, and never reads a Secret (from v0.21.0):

```bash
./avuruobs crypto inventory                 # a table, and what it did not inspect
./avuruobs crypto inventory -o cyclonedx    # a CycloneDX 1.6 CBOM; also csv, json
```

## Repository layout

| Path | What | Stack |
|---|---|---|
| [`hub/`](hub/README.md) | Control plane: REST/WS API, OpAMP, alerting, storage interface | Go |
| [`ui/`](ui/README.md) | Static-export SPA (own nginx pod) | Next.js / TS |
| [`gateway/`](gateway/) | Minimal OTel Collector distro (OCB manifest) | OCB / YAML |
| [`sensor/`](sensor/README.md) | DaemonSet assembly (OBI + collector + profiler) | YAML |
| [`deploy/`](deploy/helm/README.md) | Helm chart (flagship) + [docker-compose sandbox](deploy/compose/README.md) | Helm / compose |
| [`clients/`](clients/) | Additional clients of the Hub API — the `avuruobs` CLI and the Grafana data source | Go / TS |
| [`e2e/`](e2e/) | End-to-end tests (Go + Playwright) | Go / TS |
| [`tools/`](tools/) | Dev tooling (e.g. OTLP fixture seeder) | Go |
| [`agent_docs/`](agent_docs/README.md) | Topic docs for contributors (and AI agents) | — |
| [`design/`](design/README.md) | Avuru Enhancement Proposals (AEPs) | — |

## Getting started (contributors)

Read [AGENTS.md](AGENTS.md) first (yes, even humans — it's the canonical
developer guide) and [`agent_docs/development.md`](agent_docs/development.md).

**Prerequisites:** Go 1.26, Node ≥22, Docker (Colima on macOS),
Helm 3, and GNU make.

```bash
make ui hub   # build the UI static export and the hub binary
make check    # everything CI runs (build + test + lint across components)
```

Per-component build/test/run lives in each component's README
([hub](hub/README.md), [ui](ui/README.md)) and in
[`agent_docs/`](agent_docs/README.md). To evaluate without building anything,
use the [Quickstart](#quickstart) above — both paths run released artifacts.

## How it compares

One store instead of four backends: every signal lands in the same ClickHouse,
so cross-signal correlation is a query, not a federation problem. The service
map comes from eBPF — no SDKs, no sidecars — and the day-2 layer (errors,
health, alerting, energy) ships in the same AGPL codebase, not a paid tier.
Detailed, honest comparisons live on the docs site:
[vs SigNoz](https://avuruobs.io/docs/compare/signoz) ·
[vs Coroot](https://avuruobs.io/docs/compare/coroot) ·
[vs the Grafana stack](https://avuruobs.io/docs/compare/grafana-stack) ·
[vs Datadog](https://avuruobs.io/docs/compare/datadog) ·
[vs Sentry](https://avuruobs.io/docs/compare/sentry) ·
[full matrix](https://avuruobs.io/docs/compare)

## Contributing & community

| Doc | Purpose |
|---|---|
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to propose and submit changes |
| [GOVERNANCE.md](GOVERNANCE.md) | How decisions are made; becoming a maintainer |
| [MAINTAINERS.md](MAINTAINERS.md) | Who maintains what |
| [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) | Community standards |
| [CLA.md](CLA.md) | Contributor License Agreement — signed automatically on your first PR |
| [LICENSING.md](LICENSING.md) | What the AGPL means for you; editions and sustainability |
| [SECURITY.md](SECURITY.md) | Reporting vulnerabilities (privately) |
| [AI_POLICY.md](AI_POLICY.md) | Using AI tools when contributing |
| [COMMIT-SIGNING-SETUP.md](COMMIT-SIGNING-SETUP.md) | Required signed-commit setup |
| [design/](design/README.md) | Enhancement-proposal (AEP) process |
| [RELEASING.md](RELEASING.md) · [docs/agent/roadmap.md](docs/agent/roadmap.md) · [CHANGELOG.md](CHANGELOG.md) | Release process, direction, history |

New here? Look for **good first issue** labels, and open an issue or
[discussion](CONTRIBUTING.md) before non-trivial work.

## Support the project

Avuru Obs is independent open-source software: AGPL-licensed, self-hosted,
no telemetry phoning home. If it replaces a per-host observability bill for
your team, consider funding the work that keeps it moving — CI, eBPF test
hardware across kernels, and signed multi-arch releases. Individual
sponsorship (GitHub Sponsors, Ko-Fi, Buy Me a Coffee) is being set up —
check back here for links once live.

Organizations that need an invoiceable arrangement: contact
**egilberny@lab.luxavuru.com** for commercial / dual licensing. Sponsors at
a sustained tier get their logo featured here.

## License

[AGPL-3.0](LICENSE) — the same license as Grafana. Self-hosting unmodified
puts zero obligations on you, and the [CLA (§2.2)](CLA.md) pledges that
everything shipped here stays open under AGPL-3.0 forever. The node agent is
upstream OBI (Apache-2.0). A commercial enterprise edition is planned as a
separate offering — it adds to the community edition, never removes from it.
Details, FAQ, and dual-licensing contact: [LICENSING.md](LICENSING.md).
