# Adoption readiness: use cases and UX design

- **Date:** 2026-12-07
- **Status:** Draft, for the maintainer's review
- **Stories:** [`../user-stories.md`](../user-stories.md) (US-001 to US-019)
- **Plan:** [`../plans/2026-12-07-adoption-readiness.md`](../plans/2026-12-07-adoption-readiness.md)

## 1. What this designs

The path a stranger takes from first hearing of Avuru Obs to telling someone
else about it, and every surface on that path: the README, the docs site, the
public demo, the install on a small cluster, and one new command.

The research behind it said one thing clearly. Changing the pitch did not
change who would install. What stopped people came before the pitch: no
numbers on footprint, no page on what the node agent can touch, no word about
k3s or ARM, a licence badge with no sentence, and no way to judge without
installing. So this design changes almost no product screen. It changes what a
visitor can verify in the first ten minutes.

Out of scope: pricing, any paid feature, new modules other than the inventory
command.

## 2. Personas

| Persona | Where they run it | First question | What makes them leave |
|---|---|---|---|
| **Home-cluster operator** | k3s on three mini PCs or ARM boards, at home | "Does it fit on my nodes, and does it run on ARM?" | No number, no mention of their distribution |
| **Platform engineer with a stack** | Prometheus and Grafana at work | "Do I have to replace what I run?" | Anything that reads as a migration; a second database to operate |
| **Security engineer** | Reviews what others want to install | "What can this agent do on a node?" | A privileged DaemonSet with no page explaining it |
| **Engineer with an agent** | Laptop, an AI coding agent | "Can my agent read this?" | Having to install a platform to find out |

The first persona installs soonest and talks about it. The second is the
largest group and installs last. The third decides for the second. Design for
the first to succeed, and for the second and third to find their answer
without asking.

## 3. Use cases

### UC-1 Judge it in five minutes without installing

- **Actor:** platform engineer with a stack. **Trigger:** a link to the repository.
- **Flow:** reads the README first screen → opens the demo tour → follows five
  links through one failing checkout → comes back to "Before you install".
- **Alternate:** on a phone. The tour and the demo must work at 390 px.
- **Success:** they can say what the product showed them that their dashboards
  would not, and they know the footprint and the licence position.
- **Stories:** US-001, US-002, US-017.

### UC-2 Install on a small k3s cluster

- **Actor:** home-cluster operator. **Trigger:** a free evening.
- **Preconditions:** three nodes, k3s, Helm, a default StorageClass.
- **Flow:** platforms table (is my setup in?) → footprint (does it fit?) →
  quickstart with the small profile → service map → optional: energy on x86.
- **Alternates:** kind on a laptop; arm64 nodes (energy estimated, profiler off).
- **Exit:** the uninstall section. Leaving cleanly is part of the trial.
- **Success:** first map inside the time the page states for their setup.
- **Stories:** US-004, US-005, US-006, US-019.

### UC-3 Vet the node agent in ten minutes

- **Actor:** security engineer. **Trigger:** a colleague asks to install it.
- **Flow:** security page → reads the privileges table → renders the chart to
  confirm it (`helm template | grep`) → verifies one image signature → reads
  the non-privileged option.
- **Success:** a yes, a no, or a yes with `sensor.obi.privileged=false`, with no
  question sent to the maintainer.
- **Stories:** US-009, US-012.

### UC-4 Add it next to an existing stack for 30 days

- **Actor:** platform engineer with a stack.
- **Flow:** coexistence guide → enables remote-write ingest and dual-write →
  adds the Grafana data source → after 30 days keeps it or follows the removal
  section.
- **Success:** the existing stack was never modified beyond one remote-write
  target, and removal leaves nothing behind.
- **Stories:** US-007, US-008, US-010, US-011.

### UC-5 Produce a cryptographic inventory for an audit request

- **Actor:** security engineer. **Trigger:** a request with a date on it.
- **Flow:** docs page → downloads and verifies the CLI → applies the read-only
  role → `avuruobs crypto inventory -o csv` → hands over the file.
- **Alternate:** cert-manager absent. The command says what it skipped.
- **Success:** a file handed over the same day, and a clear idea of what the
  list does not cover.
- **Stories:** US-012, US-013, US-014.

### UC-6 Point an agent at the demo

- **Actor:** engineer with an agent.
- **Flow:** MCP page → copies the client configuration for the demo → asks the
  agent why checkout fails → the agent calls `service_context`, then
  `get_trace`.
- **Success:** the agent names the failing service from the demo's own data.
- **Stories:** US-003.

### UC-7 See watts per service on bare metal

- **Actor:** home-cluster operator on x86.
- **Flow:** quickstart → enables the energy module → sees figures labelled
  measured → reads how they are produced.
- **Alternate:** ARM or a virtual machine. Figures are labelled estimated, with
  the error band.
- **Success:** they can name their most power-hungry service and know how far
  to trust the number.
- **Stories:** US-015.

## 4. Content map: one question, one page

Each question has one home. Other pages link to it; they do not repeat it.

| Question | Home | Linked from |
|---|---|---|
| What is it, in one line? | README line 1, docs homepage hero | everywhere |
| Can I see it working? | Demo tour (docs, guides) | README links line, homepage hero |
| Does it run on my cluster? | Supported platforms (docs, setup) | README table, quickstart, Kubernetes setup |
| Does it fit? | Sizing (docs, operations) | README table, quickstart, platforms |
| What can the agent touch? | Security (docs, operations) | README table, quickstart, eBPF mode |
| What does the licence ask? | `LICENSING.md` and the docs licensing page | README table, quickstart, footer |
| Do I have to migrate? | Coexistence guide (guides) | README table, compare pages |
| How do I install on k3s? | Small-cluster quickstart (docs, setup) | README quickstart, homepage |
| Can my agent read it? | MCP page (docs, signals) | README, modules page, homepage |
| Can it list my cluster's cryptography? | Inventory page (reference, CLI) | README, CLI reference |

## 5. README first screen

Order, top to bottom. Nothing else above "How it works".

1. Name and one-line promise.
2. Badges.
3. Links line: Documentation · Live demo · Demo tour · Quickstart.
4. Two-sentence description (unchanged).
5. The service map image, followed by the collapsed "More screenshots" block.
6. The status line, corrected and one line long.
7. **Before you install**, the table below.
8. The Helm install command, repeated here in its short form with a link to
   the full Quickstart section further down.

### Before you install

| You may be wondering | Short answer |
|---|---|
| What does it use? | `<memory>` and `<disk>` on a three-node cluster, measured on `<date>`. [Method and full table](https://avuruobs.io/docs/operations/scaling/) |
| Does it run on my cluster? | Tested on k3s and kind, on amd64 and arm64. [What works where](https://avuruobs.io/docs/setup/platforms/) |
| What can the node agent touch? | Every capability, mount and role is listed, with a way to run it without privileged mode. [Read the list](https://avuruobs.io/docs/operations/security/) |
| What does the licence ask of me? | AGPL-3.0. Running it unmodified inside your company puts no obligation on you. [In plain words](LICENSING.md) |
| I already run Prometheus and Grafana. | Keep them. Avuru Obs takes remote-write, can dual-write to your backend, and ships a Grafana data source. [Run it next to what you have](https://avuruobs.io/guides/next-to-prometheus-grafana/) |
| Do I have to run ClickHouse? | It is bundled. You can also point the chart at your own with `clickhouse.external.enabled=true`. [How](https://avuruobs.io/docs/operations/scaling/#external-clickhouse) |

Rules for this table:

- A row is added only when its page is live and its fact is true. The footprint
  row waits for the measurement.
- The angle-bracket values in the first row are filled from the measurement
  results file; they are not estimates.
- No other product is named except the two the fifth row interoperates with.

Status line, replacing the three-line block:

```markdown
> **v0.20.0** released 2026-09-23 · [Changelog](CHANGELOG.md) · [Roadmap](docs/agent/roadmap.md)
```

## 6. Docs site pages

Title rule for every page below: the front-matter `title` is at most 48
characters, because the site appends ` | Avuru Obs`; the H1 keeps the same
keyword and may run to 80; the description is 120 to 160 characters. Lengths
were measured, not estimated. Each promise in a title is delivered by a named
section, listed under "Promise".

### 6.1 Small-cluster quickstart (new: `docs/setup/k3s.mdx`)

- **title (42):** Observability on k3s with one Helm install
- **H1 (71):** Observability on k3s: one Helm install, three nodes, measured footprint
- **description (158):** Install Avuru Obs on a three-node k3s cluster, amd64 or arm64: the Helm command, the small profile, what the node agent needs and the memory and disk it used.
- **Promise:** "one Helm install" → Install; "three nodes" → Test cluster; "measured footprint" → What it used; "amd64 or arm64" → Per-architecture notes.

Sections, in order:

1. **Before you start**: a four-line checklist (k3s version, Helm, default
   StorageClass, kernel with BTF) with one command to check each.
2. **Test cluster**: the exact setup the page was run on, with the date.
3. **Install**: one command with the small profile. Expected output shown.
4. **See the map**: port-forward or Ingress, first login, what to expect within
   the stated time.
5. **What it used**: three headline numbers and a link to the sizing page.
6. **Per-architecture notes**: a two-column table, amd64 and arm64.
7. **If something is off**: the three failures met during testing, each with
   its symptom and fix. Only failures that were actually met.
8. **Uninstall**: the commands and how to check nothing is left, including the
   node directory `/var/lib/avuruobs/otel-agent`.

A "kind on a laptop" variant sits in a tab of the Install section, not on a
separate page.

### 6.2 Supported platforms (new: `docs/setup/platforms.mdx`)

- **title (48):** Supported Kubernetes distributions and platforms
- **H1 (70):** Where Avuru Obs runs: distributions, architectures and kernels we test
- **description (138):** The Kubernetes distributions, CPU architectures and kernels Avuru Obs is tested on, and what degrades on each: k3s, kind, amd64 and arm64.
- **Promise:** each named distribution and architecture is a row in the table.

One table: Distribution · Version · Architecture · Kernel · BTF · Result ·
Limits · Last tested. Three result words only: `tested`, `tested with limits`,
`untested`. Below the table, one paragraph per limit.

### 6.3 Sizing (rework: `docs/operations/scaling.mdx`)

- **title (47):** Sizing a small cluster: measured CPU, RAM, disk
- **H1 (60):** Sizing a small cluster: the CPU, memory and disk we measured
- **description (157):** CPU, memory and disk used by ClickHouse, the hub, the gateway and the node agent on a three-node cluster, idle and under load, with the test method and date.
- **Promise:** "measured" → Results table and Method; "idle and under load" →
  two columns of the table.

Sections: the three headline numbers in the first 100 words · Results table
(component × idle, under load, chart request, chart limit) · Disk (used after
24 hours, growth per day, retention) · Method (cluster, version, load, sampling
script, date) · Profiles (small, default, production) · External ClickHouse
(US-007) · Retention.

### 6.4 Security (rework: `docs/operations/security.mdx`)

- **title (45):** What the eBPF node agent can access on a node
- **H1 (54):** What our eBPF agent can and cannot touch on your nodes
- **description (158):** The capabilities, host mounts and cluster roles the Avuru Obs node agent asks for, how to run it without privileged mode, and how to verify the signed images.
- **Promise:** each noun in the description is a section.

Sections:

1. **In one paragraph**: what runs on each node by default, and that nothing is
   sent outside the cluster.
2. **Per container**: table with Container · On by default · Privileged ·
   Capabilities · Value that changes it.
3. **Host access**: `hostPID`, `hostNetwork` and its condition, then every host
   path with its mode and the reason it is mounted.
4. **Running without privileged mode**: `sensor.obi.privileged=false`, the
   capability set, kernel 5.11 or later, what is lost.
5. **Cluster roles**: each role, its rules, and the value that creates it.
6. **Images and signatures**: every image with its registry; the `cosign
   verify` command; which artifacts are checksummed only.
7. **No call home**: the statement, then a NetworkPolicy the reader can apply
   to deny egress and the list of what still works.
8. **Check it yourself**: three commands that render the chart and print the
   security context, the mounts and the roles.
9. **Reporting a vulnerability**: link to `SECURITY.md`.

The upstream eBPF agent's own security page is linked from section 2.

### 6.5 Coexistence guide (new: `guides/next-to-prometheus-grafana.mdx`)

- **title (44):** Run Avuru Obs next to Prometheus and Grafana
- **H1 (69):** Run Avuru Obs next to Prometheus and Grafana for 30 days, then decide
- **description (153):** Keep Prometheus and Grafana. Send the same telemetry to Avuru Obs with remote-write and OTLP dual-write, read it from Grafana, and remove it if you stop.
- **Promise:** "30 days" → the trial plan; "remove it" → Removal section.

Sections: What changes in your stack (one remote-write target) · Send metrics ·
Send traces and logs · Read from Grafana · What does not exist (no PromQL API,
no remote-write output) · A 30-day trial plan in four checkpoints · Removal.

### 6.6 MCP (new: `docs/signals/mcp.mdx`)

- **title (47):** MCP server: let an AI agent read your telemetry
- **H1 (61):** Point an AI agent at your traces and logs with the MCP server
- **description (151):** Six read-only tools over services, traces, logs and error issues at POST /mcp. Enable the module, connect a client, or try it on the public demo first.
- **Promise:** "six tools" → Tools table; "public demo" → Try it first.

Sections: Try it first (client configuration for the demo, the limit, what the
demo identity can read) · The six tools · Enable on your install · Authentication
(token, OAuth) · What is logged · Limits (100 rows, no streaming).

### 6.7 Demo tour (new: `guides/demo-tour.mdx`)

- **title (42):** Live demo tour: follow one failed checkout
- **H1 (79):** Follow one failed checkout through the live demo (5 clicks, nothing to install)
- **description (156):** Open the public demo and follow a failing checkout from the service map to the error, the trace and the log line. Five links, read-only, nothing to install.
- **Promise:** "5 clicks" → five numbered steps, each with one link.

### 6.8 Cryptographic inventory (new: `reference/crypto-inventory.mdx`)

- **title (47):** Kubernetes cryptographic inventory, one command
- **H1 (79):** A cryptographic inventory of your Kubernetes cluster in one command (CSV, CBOM)
- **description (155):** List the certificates, key algorithms and TLS entry points your cluster declares, from your own kubeconfig, with no agent. Export a table, a CSV or a CBOM.
- **Promise:** "one command" → Run it; "CSV, CBOM" → Formats; "no agent" → What it needs.

Sections: What you get (a sample table) · What it needs (the binary, the
read-only role) · Run it · Formats · What it reads · What it does not see ·
Verify the binary.

The "What it does not see" section is as long as "What it reads".

### 6.9 Energy (rework: `docs/signals/green.mdx`, top of page only)

- **title (42):** Watts per service on bare-metal Kubernetes
- **H1 (79):** Watts per service on bare-metal Kubernetes: what is measured, what is estimated
- **description (160):** On x86 bare metal, energy per service comes from RAPL counters. On ARM boards and virtual machines it is estimated. How each number is produced, and its limits.
- **Promise:** "measured" and "estimated" → the first table on the page.

The new title ships only after US-015 passes. Until then the page keeps its
current title and gains the measured-or-estimated table.

### 6.10 Licensing (addition to `docs/licensing.mdx`)

New section, placed second:

- **H2:** AGPL for an internal tool: what it asks of you
- **description for the page (155):** What the AGPL asks of you when you self-host Avuru Obs unmodified: nothing. What changes if you modify it or offer it as a service, and what to tell legal.

## 7. The demo

### The story

The demo application is the OpenTelemetry Astronomy Shop that
`deploy/demo/astronomy` already installs. One of its built-in failure flags is
turned on at a low, constant rate so that a share of checkouts fail in the
payment step. The flag name and its variants are read from the demo chart at
the pinned version before the tour is written.

Why constant and low: a scheduled outage would leave most visitors looking at a
healthy system, and a full outage would hide the rest of the product.

### The tour, step by step

| Step | Link lands on | What the visitor should notice |
|---|---|---|
| 1 | Service map, last 15 minutes | One edge is not green |
| 2 | The unhealthy service | Error rate, and which caller is affected |
| 3 | The error issue for that failure | One fingerprint, a count, first and last seen |
| 4 | One failing trace | The span that failed, and how long the request waited |
| 5 | The logs of that request | The line that says why |

Each step has one sentence above the link and one below it. The closing
paragraph says what the demo leaves out (the eBPF sensor is off on the public
instance, so the map comes from instrumented services) and links to the
quickstart.

### States to design for

- **Demo down:** the tour page shows the uptime status at the top; the README
  link goes to the tour, not straight to the demo, so there is always a page
  that explains.
- **No failure in the window:** step 3 says what to do (widen the window to one
  hour) instead of showing an empty list with no explanation.
- **Phone:** each step's target screen is checked at 390 px for horizontal
  overflow and tap targets of at least 44 px.

No product screen changes for the tour. If a deep link cannot express a step,
the missing URL parameter is added in the UI as its own small change.

## 8. The inventory command

Design and data sources: [`design/2026-12-07-crypto-inventory-command.md`](../../../design/2026-12-07-crypto-inventory-command.md).
What the user sees:

```
$ avuruobs crypto inventory
ROLE            NAMESPACE  NAME          HOSTS             KEY        ISSUER             EXPIRES     TLS MIN
certificate     shop       shop-tls      shop.example.com  RSA 2048   letsencrypt-prod   2027-02-11  -
tls-endpoint    shop       shop          shop.example.com  RSA 2048   letsencrypt-prod   2027-02-11  not declared
tls-endpoint    edge       public-gw     *.example.com     not declared (Secret not read)            TLS 1.2
plaintext-endpoint  tools  wiki          wiki.internal     -          -                  -           -
mtls-policy     payments   default       -                 -          -                  -           STRICT

Inspected: 4 certificates, 6 ingresses, 1 gateway, 3 mesh policies
Skipped: gateways.gateway.networking.k8s.io (API not installed)
Not inspected by this command: Secrets, the control plane's certificates,
SSH, IPsec, traffic outside the objects above, and what is negotiated on the
wire. This is a list of what the cluster declares. It is not an assessment.
```

Rules:

- The footer prints on every run, in every terminal width. It is the product's
  honesty about its own reach, and it is what makes the output safe to forward.
- "not declared" is a value, shown in the cell. An empty cell would read as
  "none".
- Errors say what to do next: `kubectl not found on PATH. Install it or pass
  --kubectl /path/to/kubectl.`
- No colour is required to read the table; colour, when the terminal supports
  it, only dims the footer.
- `--dry-run` prints the exact `kubectl` commands, so a reviewer can see the
  reads before allowing them.

## 9. Energy: measured or estimated

Wherever an energy or carbon figure appears (the Green screens, exports, docs)
it carries its quality. The stored series already has it
(`avuruobs_quality`). The UI change is one label next to the figure and one
line in the tooltip: "Measured from RAPL counters on this node" or "Estimated
from CPU use and the node's rated power, ±N %", where N is the band measured in
US-015. If the Green screens already show this, the story only checks it and
aligns the wording.

## 10. UX checks before any of this is called done

For each new or reworked page and for each tour target screen:

- Rendered and read at 390, 768 and 1280 px; no horizontal overflow with the
  longest real content (the mesh page's table is the stress case).
- WCAG 2.2 AA contrast; visible focus; every link reachable by keyboard.
- Tables keep their header visible or collapse to cards on a phone.
- Code blocks have a copy button and never contain a placeholder that would run
  as a command.
- The first screen of each page answers the question in the content map
  without scrolling.
- Every page states the date its commands were last run.

## 11. How we will know it worked

The product sends no telemetry, so nothing is counted automatically.

| Signal | Where it comes from | Read as |
|---|---|---|
| Installs confirmed by strangers | Issues, messages, replies to "what broke first?" | The main number |
| Time to first map reported by installers | Asked of each one | Over 15 minutes at two installers: the quickstart is wrong for their setup |
| Questions the pages should have answered | Issues and chat | Each one is a defect in a page from section 4 |
| Tour completion | Visits to the tour page and to step 5's target, from the site analytics | A drop between steps points at a broken link or a confusing screen |
| Inventory runs | Cannot be counted. Count docs page visits and release downloads of the CLI | Interest, not use |
