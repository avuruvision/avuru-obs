# AEP: A cryptographic inventory of the cluster, in one command

- **Date:** 2026-12-07
- **Author(s):** Berny ryders
- **Status:** Accepted

## Summary

Add `avuruobs crypto inventory` to the existing command-line client. It reads
what a Kubernetes cluster declares about its cryptography (certificates, TLS
entry points, mesh TLS policies) through the user's own kubeconfig, and prints
a table, a CSV, JSON or a CycloneDX CBOM. It installs nothing in the cluster,
needs no hub and no database, and never reads a Secret.

## Motivation

Organisations are being asked for a cryptographic inventory as the first step
of a post-quantum migration. On Kubernetes that list is built by hand today:
the tools that produce a CBOM read source code or container images, not a
running cluster. A security engineer who has to answer the request has no
reason to install an observability platform to do it, and would not be allowed
to install a privileged agent for a one-off list.

A command that runs from a laptop with read-only rights reaches that person
without any of the things that stop an install: no agent, no storage, no
cluster-wide write. It respects the wedge in the strictest sense, since time
to value is the time to download one binary.

This proposal is needed, and not a routine change, for two reasons. The CLI
gains a way to talk to the Kubernetes API, which it has never done. And it is a
new capability during a freeze on new modules, so the exception should be
decided in writing.

### Goals

- One command, read-only, that a security engineer can run in five minutes
  against any cluster they can `kubectl get` on.
- Output that can be handed over as it is: CSV for a spreadsheet, CycloneDX
  CBOM for tooling.
- A written list of what the command does not see, printed with every run.
- No new Go dependency in `clients/cli`, which has none today.

### Non-goals

- A verdict. The command lists algorithms and settings. It does not say whether
  a cluster is ready for anything, and it recommends no algorithm.
- Reading Secrets. A TLS Secret holds the private key next to the certificate,
  and Kubernetes cannot grant read access to one without the other.
- Node-level and network-level cryptography: SSH, IPsec, WireGuard, disk
  encryption, the control plane's own certificates.
- What is negotiated on the wire. Declared configuration is not observed
  behaviour; see the roadmap.
- A hub module, a UI screen, a stored history.

## Solution

### Command

```
avuruobs crypto inventory [--context NAME] [-n NAMESPACE | -A]
                          [-o table|csv|json|cyclonedx]
                          [--kubectl PATH] [--timeout 30s] [--dry-run]
```

`-A` (all namespaces) is the default. The global `-o` flag gains `csv` and
`cyclonedx` for this command only. Exit codes follow the client's convention:
0 on success, 1 when the command failed, 2 when `--fail-on` matched. The
existing predicate grammar (`clients/cli/internal/output`) works over every
field of a row, for example `--fail-on 'role=plaintext-endpoint'`. One trap is
documented with the command: `key_size` is a plain number, and an
elliptic-curve key is a few hundred bits by design, so a size threshold meant
for RSA trips on every ECDSA key.

`--mesh-root-namespace` (default `istio-system`) names where a
`PeerAuthentication` is mesh-wide, and where an Istio gateway's credential is
looked up when its own namespace has no matching `Certificate`.

### How it reads the cluster

The command runs `kubectl get <resources> -o json` as a child process and
parses the JSON.

- Authentication, exec plugins, OIDC, proxies and contexts are whatever the
  user's `kubectl` already does. Reimplementing kubeconfig handling is the part
  of a Kubernetes client that goes wrong.
- `clients/cli` stays a module with no dependencies. `client-go` would bring a
  large dependency tree and its advisories into a binary that has none.
- The rights are the user's own, and they can see the exact reads with
  `--dry-run`, which prints the `kubectl` commands without running them.

The child process sits behind one interface so tests never start a process:

```go
// Runner runs kubectl with args and returns its stdout.
type Runner interface {
    Run(ctx context.Context, args ...string) ([]byte, error)
}
```

### What it reads

| Resource | API group | What is taken |
|---|---|---|
| `Certificate` | `cert-manager.io/v1` | `spec.privateKey.algorithm` and `.size` (when unset, the cert-manager defaults: RSA, 2048 bits, or 256 bits for ECDSA; the line says the value is a default), `spec.dnsNames`, `spec.commonName`, `spec.issuerRef`, `spec.secretName`, `status.notAfter`, the Ready condition (a `Certificate` that is not Ready is flagged in the note) |
| `Ingress` | `networking.k8s.io/v1` | `spec.tls[].hosts`, `spec.tls[].secretName`; rules without a TLS block are listed as plaintext entry points |
| `Gateway` | `gateway.networking.k8s.io/v1` | per listener: protocol, hostname, `tls.mode`, `tls.certificateRefs` |
| `Gateway` | `networking.istio.io` | per server: hosts, `tls.mode`, `tls.minProtocolVersion`, `tls.maxProtocolVersion`, `tls.cipherSuites`, `tls.credentialName` |
| `PeerAuthentication` | `security.istio.io` | `spec.mtls.mode` with its scope (mesh, namespace, workload) |
| `DestinationRule` | `networking.istio.io` | `spec.trafficPolicy.tls.mode` per host |

An Ingress or Gateway that names a Secret is joined to the `Certificate` that
writes that Secret (same namespace, `spec.secretName`). When no `Certificate`
declares it, the key algorithm is reported as `not declared (Secret not read)`.

A resource whose API is absent from the cluster is skipped and named in the
footer. A resource the user may not list is reported the same way with the
reason `forbidden`. Neither fails the command.

The `spec` paths were confirmed on 2026-12-07: objects carrying them were
created under `kubectl apply --validate=strict` against the published
cert-manager, Gateway API and Istio definitions, and the command was run
against that cluster. The two `status` paths (`status.notAfter` and the Ready
condition) are written by the cert-manager controller, which was not running
there: they were checked against the published `Certificate` definition and
are covered by fixtures, not yet by a live run.

`tls.maxProtocolVersion` is reported in the note, not as a field of its own. A
`DestinationRule` with no `tls` block is read and not listed: it says nothing
about cryptography. `spec.usages` and `status.renewalTime` were in the first
draft of this table and are not read: no output field carries them.

### Rights

The minimum is `get` and `list` on the six resources above. The docs publish a
ready `ClusterRole` named `avuruobs-crypto-inventory-reader`. It contains no
rule on Secrets.

### Output

One row per item. Fields, in every format:

`kind`, `namespace`, `name`, `role` (`certificate`, `tls-endpoint`,
`plaintext-endpoint`, `mtls-policy`, `client-tls-policy`), `hosts`,
`key_algorithm`, `key_size`, `issuer`, `not_after`, `min_tls_version`,
`cipher_suites`, `tls_mode`, `declared_by`, `note`.

Rows are sorted by role, namespace, name. The same cluster state gives the same
bytes, apart from the generation time in the CBOM metadata.

Table output ends with a fixed footer:

```
Inspected: <count and resource, ...>
Skipped: <resource (reason), ...>
Not inspected by this command: Secrets, the control plane's certificates, SSH,
IPsec, traffic outside the objects listed under inspected, and what is
negotiated on the wire. This is a list of what the cluster declares. It is not
an assessment.
```

The JSON and CBOM outputs carry the same three lists, so the limits travel
with the data. The table has no column for the note; CSV, JSON and CBOM do.

The CycloneDX output is a CBOM in CycloneDX 1.6 JSON, pinned by a golden file:

| Inventory line | In the CBOM |
|---|---|
| certificate | a `cryptographic-asset` with `assetType: certificate` (subject, issuer, `notValidAfter`), depending on its algorithm |
| a certificate's key | one `assetType: algorithm` component per distinct algorithm and size. RSA is filed under the `pke` primitive, ECDSA and Ed25519 under `signature`, anything else under `unknown` |
| TLS endpoint, mesh policy, client TLS policy | `assetType: protocol`, type `tls`, with the declared minimum version and cipher suites; an endpoint depends on its certificate when one was joined |
| plaintext endpoint | a document-level property, `avuruobs:plaintext-endpoint`. It is the absence of an asset, so it cannot be a component, and it must not be dropped |
| skipped resources, what is never inspected | document-level properties `avuruobs:skipped` and `avuruobs:not-inspected` |

Fields CycloneDX has no slot for (namespace, hosts, mode, the declaring
object) travel as component properties under the `avuruobs:` prefix. The
serial number is derived from the content, so only the timestamp changes
between two runs over the same cluster state.

### Layout

```
clients/cli/internal/cryptoinv/
  item.go          Item, the role constants, sorting
  runner.go        Runner interface, the kubectl implementation
  collect.go       the list of sources, skip-or-stop, orchestration
  parse_k8s.go     Certificate, Ingress, Gateway API: JSON in, []Item out
  parse_istio.go   Istio Gateway, PeerAuthentication, DestinationRule
  join.go          endpoint-to-certificate join
  render.go        table and footer, CSV, JSON
  cbom.go          CycloneDX 1.6 CBOM
  testdata/        one JSON fixture per resource, golden outputs
clients/cli/cmd/avuruobs/crypto.go   flag parsing, wiring
tools/cbom-validate/validate.py      schema check used by CI
```

Each file stays under the repository's 300-line guideline.

### Enterprise seam

The command does not touch the hub, tenants, auth or storage. Nothing in the
seam changes.

### Alternatives considered

- **`client-go` in the CLI.** Typed access and no child process, at the price
  of the module's first dependencies and a standing advisory burden on a binary
  that security teams will scrutinise. Rejected for the first version.
- **A hub module with a cluster role.** Gives history and a UI, and requires
  the install that the target user will not do. It also adds a cluster-wide
  grant to the hub's default footprint. Rejected; can be revisited once the
  command has users.
- **Reading TLS Secrets to parse the certificate.** Would fill every "not
  declared" cell, and would pull private keys to the laptop. Rejected.
- **Observing handshakes with the node agent.** The only way to see what is
  negotiated for all traffic. It depends on what the upstream eBPF agent
  exposes, which has not been verified, and it needs the full install.
  Deferred.

## Verification

- Unit tests per collector over fixtures, with a fake `Runner`: each field in
  the table above has a test that reads it, and a test for its absence.
- Join tests: Ingress with a matching `Certificate`, without one, and with a
  Secret in another namespace.
- Skip tests: API absent, list forbidden, `kubectl` missing from `PATH` (a
  clear message and exit code 1).
- Golden files for table, CSV, JSON and CBOM from one fixture set; a test that
  runs the command twice and compares bytes.
- The cases the fixture set does not carry have inline tests: a `Certificate`
  that is not Ready, a declared maximum TLS version, passthrough, a TLS block
  that names no Secret, a certificate reference into another namespace.
- CI validates the golden CBOM against the published CycloneDX 1.6 schema
  with `tools/cbom-validate/validate.py`, as a tool step, not a module
  dependency. The same script passed on the output of a real cluster run.
- A test asserts that no `kubectl` invocation names `secrets`.
- One manual run against a kind cluster carrying the cert-manager, Gateway API
  and Istio definitions (done 2026-12-07: a bare cluster skips five resources
  and succeeds; with the objects, 16 lines, joins correct, gate exits 2). A run
  against the staging mesh is still to do.
- An end-to-end test drives the built command through a scripted `kubectl`, so
  the child process, the flags and the exit codes are covered without a cluster.

## Roadmap

1. **This proposal:** declared objects, four output formats, the docs page and
   the published role. Release binaries for the CLI are signed in the same
   release, since the audience is the one that checks.
2. **Probe mode, opt-in:** a TLS handshake against each declared host, reporting
   the certificate's algorithm and the negotiated version, cipher suite and key
   exchange group. Fills the "not declared" cells without reading a Secret.
   Needs its own decision, because it sends traffic.
3. **Hub enrichment:** when the client is logged in to a hub with the mesh
   module, add the links observed in plaintext.
4. **Wire observation:** only after the upstream agent's capability is verified.
