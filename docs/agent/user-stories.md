# User stories

Backlog opened on 2026-12-07 from the maintainer's adoption research: what a
stranger needs to see, read and run before they install Avuru Obs, and what
would make them tell someone else. The goal is adoption. Nothing here is a paid
feature.

How to read a story:

- **Priority** is relative to the public launch planned for 2027-01-19.
  P0 blocks the launch, P1 should be in before it, P2 follows within 30 days.
- **Size** is S (hours), M (one to three days), L (a week or more).
- **Stream** points at the workstream in
  [`plans/2026-12-07-adoption-readiness.md`](plans/2026-12-07-adoption-readiness.md).
- Use cases, page structures and copy live in
  [`specs/2026-12-07-adoption-readiness-design.md`](specs/2026-12-07-adoption-readiness-design.md).

Personas used below:

- **Home-cluster operator**: runs k3s on a few mini PCs or ARM boards, tries new
  tools at the weekend, pays the power bill.
- **Platform engineer with a stack**: already runs Prometheus and Grafana at
  work and has no wish to migrate.
- **Security engineer**: has to approve anything privileged on a node, and gets
  asked by auditors for inventories.
- **Engineer with an agent**: uses an AI coding agent and wants it to read
  telemetry.

---

## Epic A: judge it without installing

## US-001 The public demo is online

Priority: P0 · Size: M · Stream: WS1

As a platform engineer with a stack
I want to open a live instance from the README in one click
So that I can decide whether an install is worth an hour of my time

Acceptance criteria:
- `https://demo.avuruobs.io` answers over HTTPS and shows the service map to an
  anonymous visitor with the Viewer role on the `demo` project only.
- The instance runs the latest released version; the version is visible in the UI.
- The README link and the docs homepage button point at the demo; the words
  "coming soon" are gone from both.
- The demo has run for 21 days without manual intervention before the launch.
- A restore from backup is rehearsed once and takes under 10 minutes, following
  `docs/runbooks/public-demo.md`.
- An external uptime check alerts the maintainer when the demo is down.

## US-002 The demo tells one incident story

Priority: P0 · Size: M · Stream: WS1

As a platform engineer with a stack
I want to follow one failure from the map to the log line that explains it
So that I see what this gives me that a wall of dashboards would not

Acceptance criteria:
- The demo application fails in one known way, continuously, at a low rate, so
  the default 15-minute window always contains the failure.
- A "demo tour" page on the docs site walks the story in five links: the map,
  the unhealthy service, the error issue, one failing trace, the log line of
  that request.
- Every link is relative in time (no absolute timestamps) and lands on data on
  any day.
- The tour works at 390 px wide and with the keyboard alone.
- The README and the docs homepage link to the tour next to the demo link.
- The tour names what the demo does not show (the eBPF sensor is off on the
  public instance) and links to the quickstart for that part.

## US-003 An agent can read the demo over MCP

Priority: P1 · Size: M · Stream: WS6

As an engineer with an agent
I want to point my agent at the public demo
So that I can try the MCP server before installing anything

Acceptance criteria:
- A docs page explains the MCP server: the six read-only tools, how to enable
  the module, how to connect a client, with a copy-paste client configuration
  for the public demo.
- On the public demo, `POST /mcp` answers an anonymous caller with the same
  read scope as the anonymous web visitor: the `demo` project, nothing else.
- Requests to `/mcp` on the demo are rate limited per source address at the
  ingress; the limit and the answer on excess (HTTP 429) are documented.
- The anonymous and demo identities cannot create a personal API token
  (`POST /api/v1/tokens` answers 403 for them), covered by a test.
- Every MCP call on the demo is in the audit log with tool, project and row
  count, never content.
- The runbook says how to turn MCP off on the demo in one command.

---

## Epic B: install on the cluster you have

## US-004 Quickstart for a small k3s cluster

Priority: P0 · Size: L · Stream: WS2

As a home-cluster operator
I want an install path written for and tested on a three-node k3s cluster
So that the first hour ends with a service map, not with a debugging session

Acceptance criteria:
- A quickstart page covers k3s on amd64 and on arm64, and kind for a laptop
  trial. Each command on the page was run on a fresh cluster on the date stated
  on the page.
- The page states the time from `helm install` to the first service map on each
  tested setup.
- A small-cluster values profile exists and is the one the page uses.
- The page lists what is off or degraded on each architecture (energy
  measurement, continuous profiling) and why.
- An uninstall section removes the release, the namespace, the volume and the
  node directory the agent creates, and says how to check nothing is left.
- The page links to the platforms page (US-005), the footprint numbers (US-006)
  and the agent privileges (US-009).

## US-005 Supported platforms page

Priority: P1 · Size: S · Stream: WS2

As a home-cluster operator
I want one table of the distributions, architectures and kernels that are tested
So that I know before installing whether my hardware is in or out

Acceptance criteria:
- One page lists each tested combination (distribution, version, architecture,
  kernel, BTF present) with the date of the last test and the result.
- Combinations that are untested say "untested", not "supported".
- Known limits are listed per row: Kepler is amd64 only, the profiler state on
  arm64, the kernel needed to run the agent without privileged mode.
- The Kubernetes setup page links to it from its Requirements section.

## US-006 Measured footprint, published

Priority: P0 · Size: M · Stream: WS3

As a home-cluster operator
I want the memory, CPU and disk this takes on a three-node cluster
So that I can tell whether it fits before I try

Acceptance criteria:
- The numbers are measured, not derived from chart requests: memory and CPU per
  component at idle and under the demo load, disk used after 24 hours and the
  growth per day at the profile's retention.
- The method, the cluster, the version and the date are published with the
  numbers, and the sampling script is in the repository.
- The README carries the headline numbers in its first screen; the docs sizing
  page carries the full table and replaces today's stub.
- The chart defaults (requests, limits, volume size, retention) are in the same
  table so readers can compare asked and used.
- If the product does not fit the reference small cluster, the page says so and
  says what does fit.

## US-007 External ClickHouse documented

Priority: P1 · Size: S · Stream: WS5

As a platform engineer with a stack
I want to point the chart at a ClickHouse I already run
So that I do not operate a second database

Acceptance criteria:
- The docs site has a section for `clickhouse.external` with the values, the
  secret, the database that must exist beforehand and `hub.autoMigrate`.
- The section states the current limit: the connection to an external
  ClickHouse has no TLS option.
- The README first screen says in one sentence that an external ClickHouse is
  possible and links to the section.

## US-008 Run it next to Prometheus and Grafana

Priority: P1 · Size: M · Stream: WS5

As a platform engineer with a stack
I want to add Avuru Obs beside what I run and remove it if I stop
So that trying it costs me no migration

Acceptance criteria:
- One guide covers the three existing bridges: Prometheus remote-write ingest,
  OTLP dual-write to an existing backend, and the Grafana data source.
- The guide states what does not exist: no PromQL-compatible API, no
  remote-write output.
- The guide ends with removal: what to delete and how to confirm the existing
  stack is untouched.
- The Grafana data source and the CLI are no longer described as "planned" in
  `agent_docs/architecture.md`.

---

## Epic C: trust before privileges

## US-009 What the node agent can touch

Priority: P0 · Size: M · Stream: WS4

As a security engineer
I want to check in ten minutes what the node agent can do on my nodes
So that I can approve or refuse it on facts

Acceptance criteria:
- One page lists, per container of the node agent: privileged or not, Linux
  capabilities, `hostPID`, `hostNetwork`, every host path with its mode, and the
  value that turns each one off.
- The page gives the non-privileged configuration and its kernel requirement.
- The page lists the cluster roles the chart creates and when each is created.
- The page lists every image with its registry and gives the command that
  verifies each first-party signature.
- The page states that the product sends no data to the maintainer and gives a
  test the reader can run (an egress-deny NetworkPolicy and what still works).
- A chart test fails when the DaemonSet's privileges change without the page's
  source table being updated.
- The chart comment that calls the mesh-config role "the only cluster-wide
  grant" is corrected.

## US-010 The licence in plain words, where people look

Priority: P1 · Size: S · Stream: WS5

As a platform engineer with a stack
I want one sentence on what the AGPL asks of me for internal use
So that I do not stop at the licence badge

Acceptance criteria:
- The README first screen carries the sentence and links to `LICENSING.md`.
- The docs quickstart and the docs footer link to the licensing page (today no
  page links to it).
- The licensing page has a short section for the reader whose legal team still
  says no: what to send them, and what the options are.

## US-011 What happens if the maintainer stops

Priority: P1 · Size: S · Stream: WS5

As a platform engineer with a stack
I want to know what I am left with if the project goes quiet
So that I can weigh a single-maintainer project honestly

Acceptance criteria:
- A FAQ entry states the facts: one maintainer, the licence that lets anyone
  fork, the data in a ClickHouse the user owns, the open formats in and out.
- `MAINTAINERS.md` says how a contributor becomes a maintainer.
- An `ADOPTERS.md` file exists with the way to add an entry by pull request. It
  starts empty; no entry is written by the project on anyone's behalf.

## US-012 The CLI installs the way the README says

Priority: P1 · Size: S · Stream: WS7

As a security engineer
I want to install the command-line tool from a verified binary
So that I can run it against a cluster without building it

Acceptance criteria:
- The `go install` line in the README works from a clean machine, or is
  replaced by a download-and-verify snippet that does.
- Release binaries for the CLI are signed like the images, and the verification
  command is documented.
- `RELEASING.md` lists the CLI among the release artifacts.

---

## Epic D: a reason to come

## US-013 Cryptographic inventory in one command

Priority: P1 · Size: L · Stream: WS7

As a security engineer
I want a list of the certificates, key algorithms and TLS settings my cluster declares
So that I can answer an inventory request without building the list by hand

Acceptance criteria:
- `avuruobs crypto inventory` runs from a laptop against the current kubeconfig
  context. It needs no hub, no agent and no database.
- It reads declared objects only and never reads a Secret.
- The table shows, per item: what it is, where it is, hosts, key algorithm and
  size, issuer, expiry, and for TLS endpoints the declared minimum version and
  cipher suites where the object declares them.
- An item whose algorithm is not declared anywhere says so, in those words.
- The output ends with what was not inspected (SSH, IPsec, the control plane,
  traffic outside declared objects) and gives no readiness verdict.
- A missing API (for example no cert-manager) is reported as skipped, and the
  command still succeeds.
- The read-only cluster role the command needs is published and is the minimum.
- Design: [`design/2026-12-07-crypto-inventory-command.md`](../../design/2026-12-07-crypto-inventory-command.md).

## US-014 Inventory exports: CSV, JSON and CycloneDX CBOM

Priority: P1 · Size: M · Stream: WS7

As a security engineer
I want to hand the inventory over in the format my auditor or tooling takes
So that the command's output is the deliverable

Acceptance criteria:
- `-o csv`, `-o json` and `-o cyclonedx` produce the same items as the table.
- The CycloneDX output validates against the CycloneDX 1.6 schema in CI.
- Output is deterministic for the same cluster state: stable ordering, no
  timestamps outside the metadata block.
- The docs page shows one example of each format.

## US-015 Watts per service, validated on hardware

Priority: P1 · Size: L · Stream: WS8

As a home-cluster operator
I want to see what each service draws on my own machines
So that I know which workload is behind the power bill

Acceptance criteria:
- Both open items of `docs/runbooks/green-rapl-validation.md` are closed on a
  physical x86 server, with the results committed.
- Every energy figure in the UI and the docs is labelled measured or estimated.
- The docs state where measurement is possible (x86 bare metal with RAPL) and
  where it is estimated (ARM boards, virtual machines), with the error band
  that was measured.
- If validation fails, the energy claims are removed from the README first
  screen and the docs homepage until it passes.

---

## Epic E: what the page says is true

## US-016 The released version is the one shown everywhere

Priority: P0 · Size: S · Stream: WS0

As a home-cluster operator
I want the README, the docs homepage and the status page to name the current release
So that I trust the rest of what they say

Acceptance criteria:
- The README status line names the latest release and its date.
- The install command on the docs homepage uses the latest chart version.
- The docs status page names the latest release, and its feature table renders
  as one table.
- The release checklist has a step that updates all three, and `make
  version-set` covers the README line.

## US-017 The README first screen answers the questions people ask first

Priority: P0 · Size: S · Stream: WS5

As a platform engineer with a stack
I want footprint, platforms, agent privileges, licence and coexistence answered before the feature list
So that I do not have to read 350 lines to find a reason to stop or go on

Acceptance criteria:
- Between the screenshot and "How it works", a "Before you install" table gives
  one line each for footprint, platforms, agent privileges, licence, existing
  stack and ClickHouse, each with one link.
- Every line states a fact that is true on the day it merges; a line whose page
  does not exist yet is not added.
- The text names no other product except the ones it interoperates with.
- The install command is reachable without scrolling past the feature list.

## US-018 Docs pages answer the search they are found by

Priority: P1 · Size: M · Stream: WS9

As a home-cluster operator
I want the page I land on from a search to be complete and to lead to the next one
So that I do not bounce off a stub

Acceptance criteria:
- The security, sizing and quickstart pages no longer carry the "this page is
  expanding" notice.
- New and reworked pages follow the title rule: the `title` is 48 characters or
  fewer, the H1 carries the same keyword, the description is 120 to 160
  characters.
- The quickstart links to platforms, sizing, security and licensing.
- English pages served untranslated under `/fr/` are either translated or
  excluded from the French sitemap and marked `noindex`.
- The blog index has a real title and description; the homepage FAQ carries
  FAQ structured data; the compiled Python file under `static/` is removed.
- `npm run test:seo` covers the new pages.

## US-019 CI keeps the small-cluster claim true

Priority: P2 · Size: M · Stream: WS10

As a home-cluster operator
I want the tested platforms to stay tested
So that the quickstart still works on the release after the one I read about

Acceptance criteria:
- CI installs the chart on k3s (through k3d) and passes the same
  time-to-first-map gate as the kind job.
- One CI job runs the install on an arm64 runner.
- A failure in either job blocks a release.

---

## Parked

Raised by the research, not scheduled. Each needs a decision before it becomes
a story.

- Energy figures exported to a Prometheus the user already runs, without the
  rest of the platform. There is no remote-write output today.
- Negotiated TLS parameters observed on the wire by the node agent. Depends on
  what the upstream eBPF agent exposes; unverified.
- An opt-in probe mode for the inventory command that performs a TLS handshake
  against declared hosts and reports what was negotiated.
- Inventory enriched with observed plaintext links when a hub is reachable.
- TLS for the connection to an external ClickHouse.
- Search on the docs site.
