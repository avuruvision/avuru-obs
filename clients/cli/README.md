# `avuruobs` — the command-line client

The Hub API is the client-agnostic contract; the web app is one client of it.
This is another, for the places a browser cannot go: a CI job, a deploy script,
a terminal at 3am.

```bash
# Binaries for linux, macOS and Windows are attached to every release.
curl -fsSL -o avuruobs https://github.com/avuruvision/avuru-obs/releases/latest/download/avuruobs_linux_amd64
chmod +x avuruobs

avuruobs login --url https://obs.example.com --token avurut_…
avuruobs services
avuruobs health --fail-on 'status!=healthy'
```

To check what you downloaded, see
[Verifying a release](../../RELEASING.md#verifying-a-release). From a clone:
`cd clients/cli && go build -o avuruobs ./cmd/avuruobs`.

## Cryptographic inventory

`avuruobs crypto inventory` lists what a Kubernetes cluster **declares** about
its cryptography. It talks to no hub: it runs your own `kubectl`, so it needs
no token, installs nothing in the cluster, and works with whatever
authentication `kubectl get` already uses.

```bash
avuruobs crypto inventory                      # every namespace, as a table
avuruobs crypto inventory -n shop -o csv       # one namespace, for a spreadsheet
avuruobs crypto inventory -o cyclonedx         # a CycloneDX 1.6 CBOM
avuruobs crypto inventory --dry-run            # print the six kubectl reads, run none
avuruobs crypto inventory --fail-on 'role=plaintext-endpoint'
```

What it reads, and nothing else:

| Resource | What is taken |
|---|---|
| cert-manager `Certificate` | key algorithm and size, hosts, issuer, expiry |
| `Ingress` | TLS hosts and the Secret they name; hosts with no TLS block |
| Gateway API `Gateway` | each listener's protocol, TLS mode and certificate reference |
| Istio `Gateway` | TLS mode, minimum version and cipher suites per server |
| Istio `PeerAuthentication` | the declared mutual-TLS mode and its scope |
| Istio `DestinationRule` | the declared client TLS mode per host |

It never reads a Secret: a TLS Secret holds the private key next to the
certificate, and Kubernetes cannot grant one without the other. An endpoint's
key is taken from the `Certificate` that writes its Secret. When no
`Certificate` describes it, the cell says `not declared (Secret not read)`.

Every run ends by saying what it did not look at: Secrets, the control plane's
certificates, SSH, IPsec, traffic outside those objects, and what is actually
negotiated on the wire. It lists; it does not assess, and it recommends no
algorithm.

Good to know:

- A resource whose API is not installed, or that you may not list, is named
  under `Skipped` and the command still succeeds. If nothing at all can be
  read, it fails.
- The `note` field (CSV, JSON and CBOM) carries what the table has no column
  for: a key size cert-manager defaulted because the `Certificate` sets none, a
  `Certificate` cert-manager reports as not Ready (its declared key may not be
  the one served yet), a declared maximum TLS version.
- `key_size` is a plain number. An elliptic-curve key is a few hundred bits by
  design, so `--fail-on 'key_size<2048'` trips on every ECDSA key. Gate on
  `role` or `key_algorithm` instead.
- With `-n`, a certificate that lives in another namespace (an Istio gateway's
  credential in `istio-system`, for instance) is not read, so the endpoint
  shows `not declared`.
- `--mesh-root-namespace` (default `istio-system`) is where a
  `PeerAuthentication` counts as mesh-wide.

The read-only role it needs:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: avuruobs-crypto-inventory-reader
rules:
  - apiGroups: ["cert-manager.io"]
    resources: ["certificates"]
    verbs: ["get", "list"]
  - apiGroups: ["networking.k8s.io"]
    resources: ["ingresses"]
    verbs: ["get", "list"]
  - apiGroups: ["gateway.networking.k8s.io"]
    resources: ["gateways"]
    verbs: ["get", "list"]
  - apiGroups: ["networking.istio.io"]
    resources: ["gateways", "destinationrules"]
    verbs: ["get", "list"]
  - apiGroups: ["security.istio.io"]
    resources: ["peerauthentications"]
    verbs: ["get", "list"]
```

Design: [`design/2026-12-07-crypto-inventory-command.md`](../../design/2026-12-07-crypto-inventory-command.md).

## Authentication

A [personal API token](../../design/2026-08-13-api-tokens.md), sent as
`Authorization: Bearer avurut_…`. A token resolves to its owner's *live*
permissions, so the CLI sees exactly what that person sees — no parallel
authorization, nothing to keep in sync.

`login` writes the hub URL and token to `~/.avuruobs/config.json` with `0600`
permissions. `AVURUOBS_URL` and `AVURUOBS_TOKEN` override the file, which is how
CI should supply them: a secret in the environment beats a secret on disk.

## Failing a pipeline on a predicate

`--fail-on` takes one comparison and exits **2** when it holds for any row:

```bash
avuruobs services --fail-on 'errorRate>0.05'     # any service over 5% errors
avuruobs services --fail-on 'p95Ms>800'
avuruobs health   --fail-on 'status!=healthy'
```

Exit codes are the contract: `0` nothing matched, `1` the command failed
(network, auth, bad predicate), `2` the predicate matched. A pipeline can tell
"the gate tripped" from "the gate could not run", which a single non-zero exit
cannot.

## Output

`-o table` (default) is for humans, `-o json` is the raw API response — so
anything the CLI does not model yet is still reachable with `jq`.
