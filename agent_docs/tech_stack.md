# Tech Stack & Pinned Versions

Reuse over rewrite: upstream OSS components are consumed as-is and pinned.
Upgrades are deliberate PRs that update this file, the lockfiles, and the
relevant Dockerfile/manifest together.

## Components we REUSE (pinned)

| Component | Pin | Notes |
|---|---|---|
| OBI (OpenTelemetry eBPF Instrumentation) | `v0.12.x` (pin exact in `sensor/`) | Pre-1.0: expect breaking changes; never float the tag. GA expected late 2026 |
| OTel Collector — gateway distro (OCB) | **`0.166.0`** (`gateway/ocb-manifest.yaml`; `k8sattributesprocessor` is stable at `v1.5.0` on this line) | Collector upgrade = deliberate MR that re-verifies ClickHouse DDL parity (see `gateway/schemas/README.md`). The OCB manifest also carries the v0.6 compat set — `jaeger`, `zipkin`, `prometheusremotewrite`, `loki` receivers and the `otlp`/`otlphttp`/`kafka` forward exporters — all on the same 0.166.0 line; the binary always carries them, the chart decides which are wired (`design/2026-07-27-wider-ingest-compat.md`) |
| OTel Collector — node-agent distro (OCB) | **`0.166.0`** (`sensor/agent/ocb-manifest.yaml`) | **Free to track a different line from the gateway** (today both are on 0.166.0). The agent exports OTLP to the gateway and writes no ClickHouse, so moving it re-runs no DDL contract freeze. It is first-party for a security reason, not a packaging one: only a distro we build can pin a dependency floor the day an advisory lands (CVE-2026-56854 in `x/crypto` sat unfixed in every stock contrib image up to 0.159.0). At 0.166.0 it carries one floor, `golang.org/x/net` v0.64.0 (CVE-2026-97044, CVE-2026-97047), the same as the gateway. Component set = exactly what `sensor-config.yaml` renders |
| OTel eBPF profiler | pin exact (Collector receiver form) | OTLP Profiles signal is ALPHA — all profile ingestion goes through `hub/internal/storage/profilesadapter` |
| Kepler (CNCF, rebooted Go line) | **`v0.11.4`** (`quay.io/sustainable_computing_io/kepler`, pinned in `deploy/helm/avuruobs/values.yaml` `sensor.green.image`) | **Never float the tag** — the green module's metric names, config keys and port track this exact pin (`design/2026-07-22-green-carbon.md` metric table). CI validates the path via the dev fake-cpu-meter (`make e2e-helm`); **re-verify on real RAPL hardware before prod use** — that check is an open AEP item and blocks production. Upstream image is linux/amd64 only as of v0.11.4 (arm64 dev hosts run it via binfmt emulation in kind) |
| Bifrost (AI gateway, OSS) | **`v2.2.1`** by digest `sha256:a8942692af7b4b89196cd8fc33653b7353488dfd58b24078fe793b8574a8084b` (`deploy/compose/docker-compose.aigateway-e2e.yaml`; chart `aiGateway.image.digest`) | One replica with its own embedded SQLite store on a PVC — OSS multi-node governance is not offered, and the product says so. Management API shares the inference port (8080) and is never routed by the chart's Ingress. Qualified against `tools/mockllm` by `make e2e-aigateway`; the capability matrix is `docs/runbooks/ai-gateway-qualification.md`. A version bump re-runs that matrix — the exported span attribute names are a contract plans 2–4 build on (`design/2026-09-22-ai-gateway.md`) |
| RTK (`rtk-ai/rtk`) | **`v0.49.0`** | Local CLI whose `rtk gain --all --format json` the opt-in exporter polls (plan 4). Tokens are a bytes/4 ESTIMATE and the product labels them so. Its history store is global per machine (`~/.local/share/rtk/history.db`, 90-day retention), which is why v1 binds an exporter to one project and one runner |
| ClickHouse | **`26.3` LTS** (`clickhouse/clickhouse-server:26.3`) | Single-node default with tuned config (8 GB recommended / 4 GB floor); compose uses `low-resources.xml` + 2 GB cap |
| clickhouse-go | latest stable v2 | Official Go client |
| opamp-go | pin exact | Hub's OpAMP server |
| Demo app: HotROD (`jaegertracing/example-hotrod`) | pin exact in compose | One container simulating 4 services via stock OTel SDK, configured ONLY by `OTEL_EXPORTER_OTLP_ENDPOINT` — doubles as the Jaeger drop-in proof. Astronomy shop (minimal profile) reserved for the M5 kind/TTV gate |

## Components we BUILD

| Component | Stack | Key crates/libs |
|---|---|---|
| `hub/` | Go (see `hub/go.mod`) | stdlib `net/http`, `opamp-go`, `clickhouse-go`, `modernc.org/sqlite` (CGO-free SQLite) |
| `ui/` | Next.js (App Router, `output: 'export'`), TypeScript strict | Tailwind v4 CSS-first + daisyUI 5 (two custom themes, Explorer), next-themes (`data-theme`, light default), TanStack Query, lucide-react, CVA + clsx/tailwind-merge. Three.js **0.180.0** + @types/three **0.180.0** for the lazy-loaded Cluster X-Ray view only; heatmap = CSS grid, waterfall = flex bars |

## Hard rules

- **No CGO in the hub** — single static binary is the deliverable
  (`modernc.org/sqlite`, not `mattn/go-sqlite3`).
- **UI must keep `output: 'export'` working** — no SSR, server actions, API
  routes, or middleware. CI fails the build otherwise.
- Toolchain versions live in `hub/go.mod` (toolchain directive) and
  `ui/package.json` (`engines`). Update them there, not in CI files.
