# Adoption Readiness Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Remove what stops a stranger from installing Avuru Obs before the public launch of 2027-01-19, and ship one small reason to come: a cryptographic inventory command.

**Architecture:** Eleven workstreams, one pull request each (two where the docs site is also touched). Nine are documentation, measurement and operations work and are specified to step level here. Two contain product code (WS6 in the hub, WS7 in the CLI); their first task is a step-level TDD plan of their own, because that code cannot be written responsibly before the handlers are read and the proposal is accepted. No workstream changes the telemetry path, the storage schema or the enterprise seam.

**Tech Stack:** Markdown and MDX (Docusaurus, EN and FR), Helm, Bash, k3s and k3d, kind, Go 1.26 standard library (CLI), GitHub Actions.

**Spec:** [`../specs/2026-12-07-adoption-readiness-design.md`](../specs/2026-12-07-adoption-readiness-design.md) for use cases, page structures and copy. [`../user-stories.md`](../user-stories.md) for acceptance criteria. [`../../../design/2026-12-07-crypto-inventory-command.md`](../../../design/2026-12-07-crypto-inventory-command.md) for WS7.

## Global Constraints

- Two repositories: the engine (`avuru-obs`) and the docs site (`avuru-obs-docs`). A workstream that touches both opens one pull request in each and links them.
- Branches: `feature/<topic>` from `main`, first push with `git push -u github <branch>`, never a push to `main`.
- Commits: conventional, signed in the engine repo, unsigned in the docs repo. No `Co-Authored-By` trailer.
- No other product is named in the README, the changelog, the roadmap, UI strings or the docs site outside its Compare section. Naming what we interoperate with (Prometheus, Grafana, cert-manager, k3s, kind) is allowed. Run the sweep from `AGENTS.md` before each engine pull request.
- A change to `deploy/helm/avuruobs/templates/sensor-daemonset.yaml` is followed by `make sync-hub-chart`.
- A feature pull request carries its `CHANGELOG.md` entry under `[Unreleased]`.
- Docs site pages follow the title rule: `title` ≤ 48 characters, H1 ≤ 80 with the same keyword, `description` 120 to 160. Every new page ships in English and French.
- Every command printed on a page was run on a fresh cluster; the page states the date.
- Numbers on a page come from a results file committed in the same pull request. No number is estimated.
- User-facing copy goes through the `humanizer` skill; page titles through `guide-title`.
- UI commands use the nvm Node (`~/.nvm/versions/node/v22.23.2/bin`), not the Homebrew one.
- Local Docker is arm64 with 8 GiB; stop other compose stacks before a local cluster test.
- Validation before each engine pull request: `make check`, `make helm-check`, and `cd hub && ~/go/bin/golangci-lint run` when Go changed. Docs site: `npm run lint:docs && npm run build && npm run test:seo`.

## Order and dates

Launch is Tuesday 2027-01-19. The demo must have been stable since 2027-01-05.

| Stream | What | Stories | Due | Depends on |
|---|---|---|---|---|
| WS0 | The released version shown everywhere | US-016 | Tue 8 Dec | none |
| WS1 | Public demo online, with the incident tour | US-001, US-002 | Fri 11 Dec online · Fri 18 Dec tour | none |
| WS2 | Small-cluster quickstart and platforms page | US-004, US-005 | Fri 18 Dec | none |
| WS3 | Footprint measured and published | US-006 | Tue 22 Dec | WS2 |
| WS4 | Security page and the test that pins it | US-009 | Wed 23 Dec | none |
| WS5 | README first screen, coexistence, licence, continuity | US-007, US-008, US-010, US-011, US-017 | Sun 3 Jan | WS2, WS3, WS4 |
| WS7 | Inventory command, signed CLI | US-012, US-013, US-014 | Tue 12 Jan (release) | proposal accepted |
| WS8 | Energy validated on hardware | US-015 | Fri 8 Jan first result | physical server |
| WS9 | Docs site search hygiene | US-018 | Fri 8 Jan | WS2 to WS5 pages exist |
| WS6 | MCP on the public demo | US-003 | Thu 14 Jan | WS1 stable |
| WS10 | CI on k3s and arm64 | US-019 | Thu 18 Feb | WS2 |

Critical path: WS1 → (demo stable three weeks) → launch. WS2 → WS3 → WS5. Everything else can slip without moving the date. If WS7 is not released by 12 January it ships after the launch and is announced on its own.

---

## WS0: the released version shown everywhere

**Stories:** US-016. **Branches:** `feature/readme-status-line` (engine), `docs/chart-version-0-20` (docs site).

**Files:**
- Modify: `README.md:33-37`
- Create: `tools/check-readme-version.sh`
- Modify: `Makefile` (the `check` target), `RELEASE-CHECKLIST.md`
- Docs site, modify: `src/components/installCommands.ts:2`, `docs/status.mdx`, `i18n/fr/docusaurus-plugin-content-docs/current/status.mdx`

- [ ] **Step 1: write the check that fails today**

Create `tools/check-readme-version.sh`:

```bash
#!/usr/bin/env bash
# Fails when the README status line names another version than the latest
# release in CHANGELOG.md. Wired into `make check`.
set -euo pipefail
cd "$(dirname "$0")/.."
latest="$(grep -m1 -oE '^## \[[0-9]+\.[0-9]+\.[0-9]+\]' CHANGELOG.md | tr -d '#[] ')"
readme="$(grep -m1 -oE '^> \*\*v[0-9]+\.[0-9]+\.[0-9]+\*\*' README.md | tr -d '>*v ' || true)"
if [ "$latest" != "$readme" ]; then
  echo "README status line says 'v${readme:-none}', CHANGELOG's latest release is v$latest" >&2
  exit 1
fi
echo "README status line matches v$latest"
```

- [ ] **Step 2: run it and read the failure**

Run: `chmod +x tools/check-readme-version.sh && tools/check-readme-version.sh`
Expected: exit 1 with `README status line says 'vnone', CHANGELOG's latest release is v0.20.0`.

- [ ] **Step 3: replace the status block in `README.md`**

Replace lines 33 to 37 (the five-line quote starting `> **Status: v0.16.0 released**`) with:

```markdown
> **v0.20.0** released 2026-09-23 · [Changelog](CHANGELOG.md) · [Roadmap](docs/agent/roadmap.md) · [Architecture](agent_docs/architecture.md)
```

- [ ] **Step 4: run the check, expect success**

Run: `tools/check-readme-version.sh`
Expected: `README status line matches v0.20.0`.

- [ ] **Step 5: wire it in**

In `Makefile`, add as the first recipe line of `check:`:

```make
	@tools/check-readme-version.sh
```

In `RELEASE-CHECKLIST.md`, add an unchecked item: "README status line names this release and its date (`tools/check-readme-version.sh` passes after the changelog is finalised)". In `RELEASING.md`, step 2 of "Cutting a release", append: "Update the README status line in the same commit."

- [ ] **Step 6: validate and commit**

Run: `make check`
Commit: `docs(readme): name the current release and check it in make check`

- [ ] **Step 7: docs site, first sync the local clone**

The local clone sits on `docs/cluster-xray-v0.18`, behind `main`.

Run: `cd ../avuru-obs-docs && git fetch origin && git switch -c docs/chart-version-0-20 origin/main`

- [ ] **Step 8: docs site edits**

- `src/components/installCommands.ts:2`: `export const CHART_VERSION = '0.20.0';`
- `docs/status.mdx:14` and its French copy: name v0.20.0 as released.
- `docs/status.mdx`: remove the blank line that splits the feature table (line 116 on `main`) and the duplicate Cluster X-Ray row; same in the French copy.

- [ ] **Step 9: validate and commit**

Run: `npm run lint:docs && npm run build && npm run test:seo`
Commit: `docs: show v0.20.0 as the current release`

Add to the `docs-align` skill's checklist that `CHART_VERSION` and the status line are bumped at each release.

---

## WS1: public demo online, with the incident tour

**Stories:** US-001, US-002. **Branches:** `feature/demo-incident-story` (engine), `docs/demo-tour` (docs site).

**Files:**
- Modify: `deploy/demo/astronomy/values-avuru.yaml` (the failure flag)
- Modify: `docs/runbooks/public-demo.md` (the flag, the restore rehearsal, the uptime check)
- Modify: `README.md` (links line), after the demo is live
- Docs site, create: `guides/demo-tour.mdx` and its French copy
- Docs site, modify: `src/components/home/content.ts` (tour link next to the demo button)

**Task 1.1: bring the demo up (due Fri 11 Dec)**

- [ ] Rent the cluster and install with `deploy/demo/public/install.sh` and `values-public-demo.yaml`, following `docs/runbooks/public-demo.md` from "Prerequisites" to "Install".
- [ ] Run the nine items of the runbook's hardening checklist and tick each one in the pull request description. Item 4 (rate limiting at the edge) means uncommenting the annotation block in `values-public-demo.yaml`.
- [ ] From a network that is not yours and from a phone: the map loads, an anonymous visitor cannot change anything, `/api/v1/tokens` and the settings pages refuse.
- [ ] Point an external uptime monitor at `https://demo.avuruobs.io/healthz`.
- [ ] Take a ClickHouse backup, destroy the release, restore, and time it. Record the time and the commands in the runbook's Day-2 section. Target: under 10 minutes.

**Task 1.2: the failure (due Mon 14 Dec)**

- [ ] Read the feature flags the demo chart ships at the pinned version:

Run: `helm show values open-telemetry/opentelemetry-demo --version 0.40.10 | grep -n -i -A3 "flagd\|failure"`
Expected: the flag definitions, among them one that makes the payment step fail for a share of requests. Use the names printed here; do not copy names from memory.

- [ ] In `deploy/demo/astronomy/values-avuru.yaml`, set that flag's default variant to its lowest non-zero failure rate. Add a comment above it: why it is on, and that the demo tour depends on it.
- [ ] Redeploy the demo app. Within 15 minutes confirm in the UI: one unhealthy edge on the map, one error issue with a growing count, failing traces, and a log line on the failing request.
- [ ] If no flag produces a failure visible on all four screens, stop and write down what each candidate flag produced. The tour is then rewritten around the one that shows on the most screens; the spec's table in section 7 is updated in the same pull request.

**Task 1.3: the tour page (due Fri 18 Dec)**

- [ ] Collect the five deep links from the live demo. Each must use a relative window. Open each in a private window the next morning to confirm it still lands on data.
- [ ] Write `guides/demo-tour.mdx` with the front matter from the spec, section 6.7, and one numbered step per link: one sentence, the link, one sentence on what to notice. End with what the demo leaves out and a link to the quickstart.
- [ ] Translate to `i18n/fr/docusaurus-plugin-content-docs-guides/current/demo-tour.mdx`.
- [ ] Check each step's target screen at 390, 768 and 1280 px: no horizontal overflow, tap targets at least 44 px, reachable by keyboard. A defect in a product screen is fixed in the shared component in its own pull request, with a Playwright spec.
- [ ] Add the tour to `src/components/home/content.ts` next to the demo button.

Run: `npm run lint:docs && npm run build && npm run test:seo`
Commit (docs site): `docs(guides): add the live demo tour`

**Task 1.4: flip the links (after 1.1 to 1.3)**

- [ ] `README.md` line 13: replace `Live demo at demo.avuruobs.io — coming soon` with `**[Live demo](https://demo.avuruobs.io)** · **[Demo tour](https://avuruobs.io/guides/demo-tour/)**`.
- [ ] Follow the runbook's "Post-deploy" section for the remaining "coming soon" links.

Commit (engine): `docs(demo): turn on the checkout failure and link the live demo`

---

## WS2: small-cluster quickstart and platforms page

**Stories:** US-004, US-005. **Branches:** `feature/small-cluster-profile` (engine), `docs/k3s-quickstart` (docs site).

**Files:**
- Create: `docs/agent/handover/2026-12-platform-tests.md` (the raw test log; one section per run)
- Create or reuse: `deploy/helm/values-small.yaml` (see step 6)
- Modify: `deploy/helm/README.md` (profiles table), `deploy/helm/template-test.sh` (lint the profile)
- Docs site, create: `docs/setup/k3s.mdx`, `docs/setup/platforms.mdx` and French copies
- Docs site, modify: `docs/setup/kubernetes.mdx` (link from Requirements), `docs/getting-started/30-seconds.mdx` (links)

The test matrix. Each row is one fresh cluster.

| Run | Distribution | Arch | Where |
|---|---|---|---|
| A | k3s, 1 server + 2 agents | amd64 | the rented physical server (three k3s nodes as VMs, or three small cloud VMs) |
| B | k3s through k3d, 1 server + 2 agents | arm64 | local Docker (colima) |
| C | kind, 2 nodes | arm64 | local, with `deploy/helm/e2e-kind.yaml` |
| D | k3s on ARM boards | arm64 | only if hardware is at hand; otherwise the row reads `untested` |

- [ ] **Step 1: for each run, create the cluster and record the facts**

```bash
# B, locally:
k3d cluster create obs --servers 1 --agents 2 --wait
kubectl get nodes -o wide                       # distribution version, kernel, arch
kubectl get storageclass                        # a default must exist
docker exec k3d-obs-server-0 ls /sys/kernel/btf/vmlinux   # BTF present?
```

Write the output under a heading for the run in the handover file.

- [ ] **Step 2: install with the staging profile and start a clock**

```bash
date +%s > /tmp/t0
helm install avuruobs oci://ghcr.io/avuruvision/charts/avuruobs --version 0.20.0 \
  -n avuruobs --create-namespace -f deploy/helm/values-staging.yaml \
  --set ingress.enabled=false --set gateway.tenant=default --set sensor.priorityClass.create=false
kubectl -n avuruobs get pods -w
```

- [ ] **Step 3: generate traffic and time the first map**

```bash
kubectl apply -f deploy/demo/wedge/wedge.yaml
kubectl -n avuruobs port-forward svc/avuruobs-ui 3001:80 &
# poll until at least one edge exists, then print elapsed seconds
until curl -fsS localhost:3001/api/v1/services | grep -q '"name"'; do sleep 5; done
echo "seconds to first service: $(( $(date +%s) - $(cat /tmp/t0) ))"
```

Record the number. Confirm in the browser that the map shows the edge. If the API needs a login on this profile, log in first and pass the session cookie; write the exact command used into the log.

- [ ] **Step 4: record what is degraded**

For each run note: OBI container started or not and why; whether `sensor.obi.privileged=false` works (kernel 5.11 or later); profiler; energy (Kepler does not run on arm64; the estimator does).

- [ ] **Step 5: uninstall and check nothing is left**

```bash
helm uninstall avuruobs -n avuruobs
kubectl delete namespace avuruobs
kubectl get pv | grep avuruobs || echo "no volume left"
kubectl get clusterrole,clusterrolebinding | grep avuruobs || echo "no cluster role left"
# on each node:
ls /var/lib/avuruobs 2>/dev/null && echo "node directory left behind"
```

Whatever is left behind is written into the page's Uninstall section with the command that removes it.

- [ ] **Step 6: decide the profile's name**

If the staging profile ran unchanged on runs A and B, copy only its small-cluster settings (ClickHouse resources, volume size, retention; not the ingress host, tenant or priority class) into `deploy/helm/values-small.yaml`, and add a line to `template-test.sh` next to the other lint lines:

```bash
helm lint "$CHART" -f values-small.yaml >/dev/null || fail "helm lint (small overlay)"
```

If it needed changes, the changes go into `values-small.yaml` and the reason for each is a comment above it. Add the row to the profiles table in `deploy/helm/README.md`.

Run: `make helm-check`

- [ ] **Step 7: write the two pages**

`docs/setup/k3s.mdx` with the eight sections of the spec, section 6.1; `docs/setup/platforms.mdx` with the table of section 6.2 filled from the handover log. A run that was not done is `untested`. Translate both.

- [ ] **Step 8: link them**

`docs/setup/kubernetes.mdx` Requirements: add "Tested distributions and architectures: [Supported platforms](./platforms)". `docs/getting-started/30-seconds.mdx`: add links to platforms, sizing, security and licensing in its "Next" list.

- [ ] **Step 9: validate and commit**

Engine: `make helm-check` · Commit: `feat(helm): add the small-cluster values profile`
Docs site: `npm run lint:docs && npm run build && npm run test:seo` · Commit: `docs(setup): add the k3s quickstart and the supported platforms page`

---

## WS3: footprint measured and published

**Stories:** US-006. **Branch:** `feature/footprint-measurement` (engine), `docs/sizing-measured` (docs site). **Depends on:** WS2 run A still installed, or reinstalled.

**Files:**
- Create: `tools/footprint/sample.sh`, `tools/footprint/README.md`
- Create: `tools/footprint/results/2026-12-<day>-k3s-amd64-3n.csv`
- Docs site, rewrite: `docs/operations/scaling.mdx`

- [ ] **Step 1: the sampler**

Create `tools/footprint/sample.sh`:

```bash
#!/usr/bin/env bash
# Samples per-container CPU and memory in a namespace, plus ClickHouse's disk
# use, once a minute, and appends CSV rows. Needs metrics-server (k3s ships it).
# Usage: tools/footprint/sample.sh <namespace> <out.csv> [minutes]
set -euo pipefail
ns="${1:?namespace}"; out="${2:?output csv}"; minutes="${3:-1440}"
[ -s "$out" ] || echo "ts,pod,container,cpu_m,mem_mi,ch_disk_bytes" > "$out"
ch_pod="$(kubectl -n "$ns" get pods -o name | grep -m1 clickhouse)"
for _ in $(seq "$minutes"); do
  ts="$(date -u +%FT%TZ)"
  disk="$(kubectl -n "$ns" exec "$ch_pod" -- clickhouse-client -q \
    "SELECT sum(bytes_on_disk) FROM system.parts WHERE active" 2>/dev/null || echo "")"
  kubectl -n "$ns" top pods --containers --no-headers | while read -r pod c cpu mem; do
    echo "$ts,$pod,$c,${cpu%m},${mem%Mi},$disk"
  done >> "$out"
  sleep 60
done
```

- [ ] **Step 2: check it on one minute**

Run: `tools/footprint/sample.sh avuruobs /tmp/fp.csv 1 && cat /tmp/fp.csv`
Expected: a header and one row per container, with a number in every column. If `clickhouse-client` needs credentials on this install, add them from the chart's secret and note it in `tools/footprint/README.md`.

- [ ] **Step 3: idle hour, then 24 hours under load**

Idle: 60 minutes with no demo app. Load: install `deploy/demo/astronomy` and sample for 1440 minutes. Keep the two files.

- [ ] **Step 4: reduce to the table**

For each container: median and peak memory, median and peak CPU, for idle and for load. For disk: bytes at the end of the 24 hours, and bytes per day (last value minus the value 24 hours earlier). Write the reduction command used into `tools/footprint/README.md` so the next run is comparable. Commit the CSV files under `tools/footprint/results/`.

- [ ] **Step 5: write the sizing page**

Rewrite `docs/operations/scaling.mdx` per the spec, section 6.3. The first paragraph gives three numbers from step 4: total memory under load, total CPU under load, disk after 24 hours. The results table has a column for the chart's request and limit next to what was used. Remove the "This page is expanding" notice. Include the External ClickHouse section here (from WS5, step 3) or leave its heading out until WS5 merges; no empty heading.

- [ ] **Step 6: if it does not fit**

If ClickHouse was killed for memory or a pod stayed pending on the reference cluster, the page says so in its first paragraph and gives the smallest cluster on which the run completed.

- [ ] **Step 7: validate and commit**

Engine: `make check` · Commit: `chore(tools): add the footprint sampler and the first results`
Docs site: build and SEO test · Commit: `docs(operations): replace the sizing stub with measured numbers`

---

## WS4: security page and the test that pins it

**Stories:** US-009. **Branches:** `feature/agent-privileges-pinned` (engine), `docs/security-page` (docs site).

**Files:**
- Modify: `deploy/helm/template-test.sh` (new block at the end)
- Modify: `deploy/helm/README.md` (new section "What the node agent can touch"; fix "What it deploys")
- Modify: `deploy/helm/avuruobs/templates/meshconfig-rbac.yaml:6` (the comment)
- Modify: `sensor/README.md` (link to the section)
- Docs site, rewrite: `docs/operations/security.mdx`; create its French copy

- [ ] **Step 1: write the failing assertions**

Append to `deploy/helm/template-test.sh`:

```bash
echo "== default render: node agent privileges match the documented list"
# The security section of deploy/helm/README.md and the docs site's Security
# page state exactly this. If one of these assertions fails, the DaemonSet
# changed: update both documents in the same pull request, then this block.
out="$(render)"
ds="$(awk '/^kind: DaemonSet/{f=1} f; /^---/{if(f&&seen)exit; if(f)seen=1}' <<<"$out")"
grep -q 'hostPID: true' <<<"$ds" || fail "sensor: hostPID is no longer true by default"
grep -q 'hostNetwork: true' <<<"$ds" && fail "sensor: hostNetwork is on by default; the docs say it is off"
[ "$(grep -c 'privileged: true' <<<"$ds")" = "1" ] || fail "sensor: expected exactly one privileged container (obi) by default"
want_paths="/sys/fs/cgroup /var/lib/avuruobs/otel-agent /var/lib/docker/containers /var/log/pods"
got_paths="$(grep -A1 'hostPath:' <<<"$ds" | grep -oE 'path: \S+' | sed 's/path: //' | sort -u | tr '\n' ' ' | sed 's/ $//')"
[ "$got_paths" = "$want_paths" ] || fail "sensor: host paths are [$got_paths], documented [$want_paths]"
ok "node agent privileges (hostPID, hostNetwork, privileged count, host paths)"

out="$(render --set sensor.obi.privileged=false)"
want_caps="BPF CHECKPOINT_RESTORE DAC_READ_SEARCH NET_RAW PERFMON SYS_PTRACE SYS_RESOURCE"
got_caps="$(awk '/capabilities:/{f=1} f&&/add:/{a=1;next} a&&/- /{print $2} a&&/drop:/{exit}' <<<"$out" | sort -u | tr '\n' ' ' | sed 's/ $//')"
[ "$got_caps" = "$want_caps" ] || fail "sensor (unprivileged): capabilities are [$got_caps], documented [$want_caps]"
grep -q 'privileged: true' <<<"$out" && fail "sensor (unprivileged): a container is still privileged"
ok "node agent capability set without privileged mode"
```

- [ ] **Step 2: run it and read the result**

Run: `deploy/helm/template-test.sh 2>&1 | tail -20`
Expected: both new `ok` lines. The block was run against the default render on 2026-12-07 and every assertion held. If one fails now, the template has moved since: print `"$ds"`, find what changed, and update the documents and the expected list together. Then prove the test bites: change `hostPID: true` to `false` in the template, run again, expect `FAIL: sensor: hostPID is no longer true by default`, and revert.

- [ ] **Step 3: the source section in the chart README**

Add "What the node agent can touch" to `deploy/helm/README.md` with the per-container table, host access, the non-privileged option, the cluster roles and when each is created, the image list, and the three "check it yourself" commands:

```bash
helm template t oci://ghcr.io/avuruvision/charts/avuruobs --version <X.Y.Z> | grep -n -A12 "securityContext:"
helm template t oci://ghcr.io/avuruvision/charts/avuruobs --version <X.Y.Z> | grep -n -B2 -A3 "hostPath:"
helm template t oci://ghcr.io/avuruvision/charts/avuruobs --version <X.Y.Z> | grep -n -A30 "kind: ClusterRole"
```

In "What it deploys" (lines 23 to 29) add the sensor DaemonSet and call the gateway what the default is: the project's own collector build.

- [ ] **Step 4: correct the comment**

`deploy/helm/avuruobs/templates/meshconfig-rbac.yaml:6`: replace "The ONLY cluster-wide grant this product asks for" with "The only cluster-wide grant the hub asks for. The sensor has its own read-only ClusterRole, see sensor-rbac.yaml."

- [ ] **Step 5: the egress test for the page**

On a test cluster, apply a NetworkPolicy that denies all egress from the `avuruobs` namespace except to itself and to the cluster DNS. Confirm the map still fills. Record which features stop (alert webhooks, OIDC discovery, endpoint checks to external hosts) and put the policy and the list on the page.

- [ ] **Step 6: write the docs page**

Rewrite `docs/operations/security.mdx` per the spec, section 6.4, from the chart README section. Create the French copy. Remove the "expanding" notice.

- [ ] **Step 7: validate and commit**

Engine: `make helm-check && make check` · Commit: `test(helm): pin the node agent's privileges to the documented list`
Docs site: build and SEO test · Commit: `docs(operations): list what the node agent can touch`

---

## WS5: README first screen, coexistence, licence, continuity

**Stories:** US-007, US-008, US-010, US-011, US-017. **Branches:** `feature/readme-before-you-install` (engine), `docs/coexistence-licensing` (docs site). **Depends on:** WS2, WS3, WS4 merged and deployed, so every link resolves.

**Files:**
- Modify: `README.md` (first screen), `MAINTAINERS.md`, `agent_docs/architecture.md:30`
- Create: `ADOPTERS.md`
- Docs site, create: `guides/next-to-prometheus-grafana.mdx` and French copy
- Docs site, modify: `docs/operations/scaling.mdx` (External ClickHouse section), `docs/licensing.mdx`, `docusaurus.config.ts` (footer link), French copies

- [ ] **Step 1: the docs pages first**

Write the coexistence guide per the spec, section 6.5. Its commands are the ones in `deploy/helm/README.md` lines 244 to 304, run again on a cluster that has a Prometheus. The "What does not exist" section is two sentences: no PromQL-compatible API, no remote-write output.

- [ ] **Step 2: the licensing section**

Add the section of the spec, section 6.10, to `docs/licensing.mdx`. It quotes `LICENSING.md` lines 9 to 10 and 26 to 27, then answers "legal still says no" with what to send them (the two quoted passages and the licence text) and the options (run it unmodified; ask the maintainer about a commercial licence).

- [ ] **Step 3: external ClickHouse**

Add "External ClickHouse" to the sizing page: the `clickhouse.external` values, the secret key name `clickhouse-password`, the database that must exist, `hub.autoMigrate: false` for a managed cluster, the overlay file `values-external-clickhouse.yaml`, and the limit (no TLS option on the connection).

- [ ] **Step 4: footer and quickstart links to licensing**

`docusaurus.config.ts` footer: add "License" pointing at `/docs/licensing/`. The quickstart link was added in WS2 step 8.

- [ ] **Step 5: the README table**

Insert "Before you install" between the status line and "How it works", with the table from the spec, section 5. Fill the first row from `tools/footprint/results/`. Open every link in a private window. A row whose page is not live is left out.

Then repeat the short Helm command under the table with "Full quickstart below" linking to `#quickstart`.

- [ ] **Step 6: continuity**

- `ADOPTERS.md`: a title, two sentences on why the list exists, and the format of an entry (organisation or handle, since when, what for). No entry.
- `MAINTAINERS.md`: a section "Becoming a maintainer" with the path that `GOVERNANCE.md` already describes, in five lines.
- Docs FAQ on the licensing page: "There is one maintainer. What am I left with if the project stops?" answered with the four facts of US-011.
- `agent_docs/architecture.md:30`: the Grafana data source and the CLI shipped in v0.7; say so.

- [ ] **Step 7: sweep and validate**

Run the competitor sweep from `AGENTS.md`, then read the new README lines for any comparison phrased without a name.
Run: `tools/check-readme-version.sh && make check`
Commit (engine): `docs(readme): answer the first questions before the feature list`
Commit (docs site): `docs: add the coexistence guide, external ClickHouse and the licence FAQ`

---

## WS6: MCP on the public demo

**Stories:** US-003. **Branches:** `feature/demo-identity-no-tokens` (engine), `docs/mcp-page` (docs site). **Depends on:** WS1 stable.

The hub already lets the anonymous identity call `POST /mcp` when anonymous access and the MCP module are both on. The work is to make that safe to publish, then to document it.

- [ ] **Task 6.1: write the step-level plan for the hub change**

Read `hub/internal/api/tokens.go`, `hub/internal/api/router.go` (the token routes and the `/mcp` mount) and `hub/internal/api/auth_middleware.go` (how the anonymous and demo identities are represented). Write `docs/agent/plans/<date>-demo-identity-no-tokens.md` with the failing tests first:

- `POST /api/v1/tokens` as the anonymous identity returns 403.
- `POST /api/v1/tokens` as the demo viewer (`auth.demo.enabled`) returns 403.
- `POST /api/v1/tokens` as an ordinary viewer still returns 201.

This touches an auth path: run the `owasp-review` skill and record it with `kit mark owasp-review`.

- [ ] **Task 6.2: implement it from that plan** (fix lane: failing test, then the change, then `make check` and the linter). CHANGELOG entry under `[Unreleased]`, Security.

- [ ] **Task 6.3: the demo's values**

In `deploy/demo/public/values-public-demo.yaml`: `modules.mcp.enabled: true`; in the ingress annotations, a per-source-address request limit for the `/mcp` path (the controller's own annotation; read its documentation for the exact key and write the chosen number of requests per minute into the runbook). `modules.mcp.oauth.enabled` stays false on the demo.

- [ ] **Task 6.4: verify from outside**

```bash
curl -sS https://demo.avuruobs.io/mcp -H 'content-type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' | head -c 400
```

Expected: six tools. Then loop the call past the limit and expect HTTP 429. Then ask for a service in another project and expect an empty or refused answer. Then check the audit log shows the calls with actor `anonymous`.

- [ ] **Task 6.5: runbook**

Add to `docs/runbooks/public-demo.md`: the limit, the one command that turns MCP off (`helm upgrade ... --set modules.mcp.enabled=false`), and what to look for in the audit log.

- [ ] **Task 6.6: the docs page**

Write `docs/signals/mcp.mdx` per the spec, section 6.6, and its French copy. The "Try it first" block is a client configuration with the demo URL and no credential. Link the page from `docs/setup/modules.mdx`, which the homepage already points to for MCP.

---

## WS7: inventory command, signed CLI

**Stories:** US-012, US-013, US-014. **Branch:** `feature/crypto-inventory`. **Gate:** passed. The maintainer accepted `design/2026-12-07-crypto-inventory-command.md` on 2026-12-07. It is the one exception to the freeze on new capabilities before 2027-02-18.

- [ ] **Task 7.1: confirm the facts the proposal marks as to be confirmed**

- Each field path in the proposal's "What it reads" table, against the API reference of cert-manager, Gateway API and Istio at the versions on the staging cluster. Correct the table in the proposal where it differs.
- Whether `clients/cli/internal/output`'s predicate grammar can express a condition on a row field.
- The CycloneDX 1.6 `cryptoProperties` fields for a certificate, an algorithm and a protocol, from the published schema. Write the row-to-CBOM mapping table.
- Whether `go install github.com/avuru/avuru-obs/clients/cli/cmd/avuruobs@latest` resolves from a clean module cache (`GOFLAGS=-modcacherw GOMODCACHE=$(mktemp -d) go install ...`). The module path names `avuru`, the repository is under `avuruvision`.

- [ ] **Task 7.2: write the step-level TDD plan**

`docs/agent/plans/<date>-crypto-inventory.md`, one task per file of the proposal's Layout section, in this order: `item.go`, `runner.go`, `collect.go` (one sub-task per resource, fixture first), `join.go`, `render_table.go`, `render_csv.go`, `render_cbom.go`, `crypto.go`. Every task starts with its test over a fixture and a fake `Runner`. The plan includes the test that no `kubectl` argument list contains `secrets`.

- [ ] **Task 7.3: implement it from that plan**

Validation: `cd clients/cli && go build ./... && go vet ./... && go test ./...`, then one run against a kind cluster with cert-manager and an Ingress, and one against staging; paste both outputs into the pull request.

- [ ] **Task 7.4: CI and release**

- `.github/workflows/ci.yml`: a step that validates the golden CBOM file against the CycloneDX 1.6 schema with the CycloneDX command-line validator.
- `.github/workflows/release.yml` (the CLI job, around lines 207 to 237): sign each binary and `checksums.txt` with the same keyless cosign step the images use.
- `RELEASING.md` lines 11 to 18: add the CLI, the agent image and the Grafana plugin to the artifact table, and the verification command for a CLI binary.
- `README.md` lines 260 to 263: replace the `go install` line with the result of task 7.1, or with a download-and-verify snippet.

- [ ] **Task 7.5: the docs page and the role**

`reference/crypto-inventory.mdx` per the spec, section 6.8, with the `ClusterRole` YAML and one sample of each format, and its French copy. Update `reference/cli.mdx` (today a 35-character description and a stub) to list every subcommand.

- [ ] **Task 7.6: release**

CHANGELOG entry under `[Unreleased]`, Added. Cut v0.21.0 by Tuesday 12 January following `RELEASING.md`, then run `docs-align`.

---

## WS8: energy validated on hardware

**Stories:** US-015. **Branch:** `feature/green-rapl-validated`. **Needs:** the rented physical x86 server.

- [ ] Run `docs/runbooks/green-rapl-validation.md` from Stage 0 to the end. Stage 0 on the day the server arrives: an empty `/sys/class/powercap/` means the wrong machine; return it.
- [ ] Commit the outputs the runbook asks for, and tick the two open items in `design/2026-07-22-green-carbon.md` (lines 290 to 293) and in `design/2026-07-28-green-tdp-estimation.md` (line 250), with the measured error band replacing the literature figure.
- [ ] Check the Green screens show measured or estimated next to each figure, as the spec's section 9 describes. If they do not, write a UI story with the `frontend-design` skill and a Playwright spec; it is a separate pull request.
- [ ] Docs site: add the measured-or-estimated table at the top of `docs/signals/green.mdx`; change the title to the one in the spec, section 6.9, only now.
- [ ] If the validation fails: remove the energy screenshot caption claims from the README and the homepage section until it passes, and say why in the changelog.

Commit: `docs(green): record the RAPL validation and the measured error band`

---

## WS9: docs site search hygiene

**Stories:** US-018. **Branch:** `docs/search-hygiene` (docs site).

- [ ] `docusaurus.config.ts`: set `blogTitle` and `blogDescription` on the blog preset (a real title and a 120 to 160 character description); same in `i18n/fr/docusaurus-plugin-content-blog/options.json`.
- [ ] `src/pages/index.tsx`: add `FAQPage` structured data built from the four homepage FAQ entries, next to the existing JSON-LD.
- [ ] Delete `static/examples/__pycache__/` and add `__pycache__/` to `.gitignore`.
- [ ] The 23 English pages served under `/fr/`: translate the four operations pages and `ebpf-mode` (they are on the evaluation path). The rest have no French file to carry a flag, so exclude them from the French sitemap with the sitemap plugin's `ignorePatterns`, and add a `noindex` head tag through a swizzled `DocItem` when a page is rendered without a translation. Extend `tests/seo.test.mjs`: no URL in `/fr/sitemap.xml` serves a page whose `<html lang>` content is English.
- [ ] `tests/seo.test.mjs`: add the new pages to the priority list (k3s, platforms, security, sizing, coexistence, MCP, demo tour, inventory) with the title-length rule: `<title>` at most 60 characters, description 120 to 160.
- [ ] Remove the "This page is expanding" notice from every page that WS2 to WS5 completed. Leave it on pages that are still stubs.
- [ ] Descriptions under 80 characters on pages that rank for a setup query: `reference/cli`, `docs/releases`, `reference/configuration`, `operations/troubleshooting`. Rewrite each to 120 to 160, stating what the page contains.

Run: `npm run lint:docs && npm run build && npm run test:seo`
Commit: `docs(seo): fix the blog metadata, the untranslated French pages and the FAQ markup`

---

## WS10: CI on k3s and arm64

**Stories:** US-019. **Branch:** `feature/ci-k3d-arm64`. Can follow the launch.

- [ ] `deploy/helm/e2e-helm.sh`: the script creates a kind cluster and loads images with `kind load` (lines 87 to 118). Introduce `CLUSTER_KIND="${CLUSTER_KIND:-kind}"` and two functions, `cluster_create` and `image_load`, with a `k3d` branch (`k3d cluster create "$CLUSTER" --servers 1 --agents 1 --wait`, `k3d image import "$img" -c "$CLUSTER"`). No other line of the script changes.
- [ ] Run it locally both ways: `deploy/helm/e2e-helm.sh` and `CLUSTER_KIND=k3d deploy/helm/e2e-helm.sh`. Both must pass the time-to-first-map gate.
- [ ] `.github/workflows/ci.yml`: turn the e2e-helm job into a matrix over `cluster: [kind, k3d]`. Add one job on GitHub's hosted arm64 Linux runner that runs the kind variant; confirm the runner label in GitHub's documentation before writing it.
- [ ] Add both to the checks a release requires in `RELEASE-CHECKLIST.md`.
- [ ] Update the platforms page: the "Last tested" column for these rows now reads "every pull request".

Commit: `ci: install the chart on k3s and on arm64`

---

## Self-review

- Every story US-001 to US-019 is assigned to a stream in the table at the top.
- WS6 and WS7 contain code and are deliberately not specified to step level here; their first tasks produce that plan. Everything else can be executed from this file and the spec.
- Three facts are marked for confirmation and are not assumed: the demo chart's failure flag name (WS1), the API field paths and CBOM mapping (WS7), the arm64 runner label (WS10).
- Numbers that do not exist yet (footprint, time to first map, energy error band) are produced by a step and read from a committed file. None is written in advance.
