# AI gateway qualification — Bifrost v2.2.1

Spec: `design/2026-09-22-ai-gateway.md`. Re-run on every Bifrost bump:
`make e2e-aigateway && make e2e-aigateway-content-on`, then
`make e2e-aigateway-attribution && make e2e-aigateway-auth` (the hub-managed
path, with governance auth off and on).

- Image: `maximhq/bifrost@sha256:a8942692af7b4b89196cd8fc33653b7353488dfd58b24078fe793b8574a8084b` (manifest list; see `agent_docs/tech_stack.md`)
- Bifrost version string reported at boot: `v2.2.1` (boot-banner ASCII art and `GET /api/version` both report `v2.2.1`, matching the pinned digest)
- Qualified on: 2026-09-23, by the plan-1 controller session (Claude Fable 5.1), against `tools/mockllm`

## Capability matrix

| # | Capability | Required by | Result | Evidence |
|---|---|---|---|---|
| 1 | OpenAI chat completions, non-streaming, usage passed through | plan 4 usage | PASS | `TestAIGatewayQual_ChatCompletionsWithUsage` |
| 2 | Streaming with usage in the final chunk, exported on the span | plan 4 usage | PASS (with a gap) | `TestAIGatewayQual_StreamingUsage`, green in both required `make e2e-aigateway` runs; see Gap **G-stream-usage-race** below — the export is intermittently (~20%) missing response-side attributes on a permanent basis, not a flush-timing issue |
| 3 | Embeddings | plan 4 usage | PASS | `TestAIGatewayQual_Embeddings` |
| 4 | Responses API | plan 4 usage | PASS | `TestAIGatewayQual_ResponsesAPI` |
| 5 | Anthropic Messages (native path: `/anthropic/v1/messages`) | plan 4 usage | PASS | `TestAIGatewayQual_AnthropicMessages` |
| 6 | Identity attributes on exported spans (**`bifrost.virtual_key.id`**, `gen_ai.request.model`, `gen_ai.provider.name`) | plan 2 attribution | PASS, with a correction | span attrs recorded below — the design doc's `virtual_key_id` is wrong; the live attribute is `bifrost.virtual_key.id` (see Corrections) |
| 7 | Content OFF at the OTel plugin — no prompt/completion in `otel_traces` without our redaction | spec: content off | PASS | `TestAIGatewayQual_ContentSuppressedAtBothControls` |
| 8 | Content OFF at the log store | spec: content off | PASS | `TestAIGatewayQual_NoContentInGatewayLogsSurface` |
| 9 | Content ON is detectable (the OFF assertion can fail) | test validity | PASS | `TestAIGatewayQual_ContentOnIsDetectable` (SKIPped under `make e2e-aigateway`, PASS under `make e2e-aigateway-content-on`) |
| 10 | No provider credential or raw virtual key in telemetry | spec: no credentials | PASS | `TestAIGatewayQual_NoCredentialInTelemetry` |
| 11 | No key → refused before the provider | spec: enforce auth | PASS | `TestAIGatewayQual_NoKeyIsRefusedBeforeProvider` |
| 12 | Revoked / deleted key → refused before the provider | plan 3 revoke | PASS | `TestAIGatewayQual_RevokedKeyFailsBeforeProvider` |
| 13 | Disallowed model / unlisted provider → refused before the provider | plan 3 policy | PASS | `TestAIGatewayQual_DisallowedModelFailsBeforeProvider` |
| 14 | Expired key → refused before the provider | plan 3 expiry | PASS | `TestAIGatewayQual_ExpiredKeyFailsBeforeProvider` |
| 15 | Request rate limit → 429 before the provider | plan 3 policy | PASS | `TestAIGatewayQual_RequestRateLimit` |
| 16 | Monetary budget → 402 after the limit; provider not reached | plan 3 policy | PASS | `TestAIGatewayQual_BudgetBlocksAndPersists` |
| 17 | Budget state and keys persist across a gateway restart | spec: embedded store | PASS | same test, after `composeAIGateway(t, "restart", "ai-gateway")` — the key stayed known and the 402 held post-restart |
| 18 | Missing provider usage → span without usage attributes (not zero) | plan 4 classification | PASS | `TestAIGatewayQual_MissingUsageIsAbsentNotZero` |
| 19 | Retry never double-counts usage | plan 4 classification | PASS | `TestAIGatewayQual_RetryDoesNotDoubleCount` |
| 20 | Cancelled stream → exactly one span | plan 4 classification | PASS | `TestAIGatewayQual_CancelledStreamProducesOneSpan` |
| 21 | Inference and enforcement continue with the hub stopped | spec: availability | PASS | `TestAIGatewayQual_InferenceSurvivesHubOutage` |
| 22 | Management API admin authentication (mechanism: **basic**) | plan 3 client | PASS | Task 12 step 1 probe, this document |
| 23 | Config file read-only inside the data volume | plan 2 chart (Secret subPath mount) | PASS | Task 4 step 6 fact 1 |
| 24 | Custom `network_config.base_url` on a stock provider | plan 1 only (mock) | PASS | Task 4 step 6 fact 4 |
| 25 | Key update semantics: a policy written through the hub replaces the held one (restrict, lift, clear budget, clear limits) | plan 3 policy | PASS (2026-12-08, after the fix) | `TestAIGatewayGovernance_PolicyWritesTakeEffect`; shapes under "Virtual-key update" below |
| 26 | Every management route on the inference port refuses a caller without the admin credentials (governance auth on, as the chart ships it) | chart management mode | PASS, with one finding | `TestAIGatewayAuth_ManagementRoutesRefuseUnauthenticated` under `make e2e-aigateway-auth`; finding **F-oauth2-register** below (mitigated by the chart NetworkPolicy, residual gap recorded) |
| 27 | Upgrade path: chart config changes against an existing SQLite store (e.g. providers edited after install) | operators editing the release | **OPEN** (parked, final-review ruling I7) | not qualified: operators editing provider config post-install may see no effect until it is |

Every row required by plans 2–4 is PASS, or carries a stated non-blocking gap (row 2 / G-stream-usage-race). Row 26 carries a finding (F-oauth2-register), mitigated by the chart NetworkPolicy with a residual gap; row 27 is open by ruling (final review I7, parked).

## Recorded shapes (plans 2–4 build on these)

### Virtual-key create — request and response

Request:
```json
{"name":"probe","allow_all_providers":true}
```

Response (200):
```json
{
  "message": "Virtual key created successfully",
  "virtual_key": {
    "allow_all_providers": true,
    "calendar_aligned": false,
    "config_hash": "",
    "created_at": "2026-09-23T08:15:48.711035311Z",
    "id": "b2919f35-db8c-44c9-9538-d321c76d6689",
    "is_active": true,
    "mcp_configs": [],
    "name": "probe",
    "provider_configs": [],
    "updated_at": "2026-09-23T08:15:48.711035311Z",
    "value": "sk-bf-0cfaef80-5a7c-418a-a0e5-b085d4b34cbd"
  }
}
```
Both the id and the key material clients send as `x-bf-vk` (`value`) live
**under `virtual_key`**, not top-level.

Budget create request (`budgets` array, confirmed against the `1M` reset
format):
```json
{"name":"probe-budget","allow_all_providers":true,"budgets":[{"max_limit":0.001,"reset_duration":"1M"}]}
```
Response excerpt:
```json
"budgets": [
  {
    "id": "a4f49f65-3c8c-46a2-954d-520ded3a1914",
    "max_limit": 0.001,
    "reset_duration": "1M",
    "last_reset": "2026-09-23T08:15:51.364829851Z",
    "current_usage": 0,
    "model_config_id": "a8513084-5eb2-4095-bf6c-704652737c1a"
  }
]
```

- Budget field on create: **`budgets` (array)**, not a `budget` object — confirmed.
- Reset-duration format accepted: `1M` — confirmed round-tripped unmodified. (A separate field, `vkRateLimit.RequestResetDuration`, also accepted `1h` in the rate-limit test — that is the request-limit reset, not the budget reset; not cross-tested against `budgets.reset_duration`.)
- Usage read-back: CONFIRMED by plan 3 Task 6 (`TestAIGatewayGovernance_IsolationRevokeAndBudget`, through the hub usage endpoint). `GET /api/governance/virtual-keys/{id}` returns `{"virtual_key": {...}, "virtual_mcp_ids": [...]}` and `virtual_key.budgets[].current_usage` carries the spend (`9e-05` after one call against a `1e-05` limit). It lags enforcement: the 402 is served while the read still shows 0, so treat spend as eventually consistent (seconds). Previously this field path was inferred from the create response shape.

Governance-API contract gaps found along the way (both real, both load-bearing
for plan 3's admin client):
- `provider_configs` needs `key_ids:["*"]` (or explicit key UUIDs) — a bare
  `{provider, allowed_models, weight}` object leaves the stored config with
  zero usable keys and 400s `no_key_supports_model` even for an allowed
  model. Found by grepping the Bifrost binary's bundled UI JS
  (`key_ids:e.allow_all_keys?['*']:e.keys?.map(e=>e.key_id)||[]`).
- `expires_at` must be a future timestamp at creation time — Bifrost
  refuses to create an already-expired key (`400 "expires_at must be a
  future timestamp"`). To exercise the expired-key path, create a key that
  expires a couple of seconds out and wait for it to lapse.

### Virtual-key update (`PUT /api/governance/virtual-keys/{id}`)

Read at tag `transports/v2.2.1`
(`transports/bifrost-http/handlers/governance.go`, `UpdateVirtualKeyRequest`
and `updateVirtualKey`; the binary pins `framework v1.7.1` and
`plugins/governance v1.8.1`) and confirmed against the running image on
2026-12-08:

- An **absent or null field means "leave unchanged"**, for
  `allow_all_providers`, `provider_configs`, `budgets` and `rate_limit` alike.
- `provider_configs` and `budgets`, when present, **replace** the stored set:
  `[]` removes them. A budget whose `reset_duration` matches a stored one
  keeps its usage.
- `rate_limit: {}` (no field set) removes the limit; a `rate_limit` with any
  field set replaces all four fields (an unset one is cleared).
- Under `allow_all_providers: true`, provider configs "remain optional
  overrides": a provider that has one is still held to its `allowed_models`
  (`framework/grant/permit.go`, `WithAllowAllProviders`). Lifting an allowlist
  therefore needs `provider_configs: []` too.
- `expires_at: ""` clears an expiry (not used by the hub).

What the hub's first policy body did against the live gateway (it omitted
every empty field):

```
A. open key, then {"provider_configs":[openai:[gpt-4o], anthropic:[gpt-4o]]}
   held: allow_all_providers=true, both configs; gpt-4o-mini -> 403
B. then {"allow_all_providers":true}            (the "lift")
   held: unchanged;                              gpt-4o-mini -> 403
C. key with budget 5 and 1000 req/min, then {"allow_all_providers":true}
   held: budgets=[5], request_max_limit=1000     (nothing cleared)
D. same key, {"allow_all_providers":true,"provider_configs":[],"budgets":[],"rate_limit":{}}
   held: budgets=[], no rate limit
```

The hub now sends the D shape for an open policy and
`allow_all_providers: false` with one config per provider for an allowlist,
then reads the key back.

**Key values are not masked at v2.2.1.** `GET /api/governance/virtual-keys`
and `.../{id}` return every key's `value` in clear, and `redact_values=true`
is ignored (it arrived in v2.8.0; the live gateway returned the full
`sk-bf-...` value with it set). The hub therefore never decodes a value
outside a create, looks keys up by exact name (`search=<name>&limit=10`)
instead of listing them, and sends `redact_values=true` anyway so a bump needs
no change.

### Rejection codes

| Case | HTTP | Body `error.type` / message |
|---|---|---|
| No key | 401 | not observed verbatim — `TestAIGatewayQual_NoKeyIsRefusedBeforeProvider` asserts only the status code (401, `enforce_auth_on_inference`); no RECORD line captured the body |
| Revoked (`is_active: false`) | 403 | `access_blocked` / `"virtual key is inactive"` |
| Deleted | not observed exactly | `TestAIGatewayQual_RevokedKeyFailsBeforeProvider`'s DELETE half only asserts non-2xx (`r.Status/100 == 2` is the failure condition) and that the provider was not reached; the exact status/body was not logged |
| Disallowed model | 403 | `model_blocked` / `"Model 'gpt-4o' is not allowed for virtual key 'qual-models'"` |
| Unlisted provider | not observed exactly | same test, second half — only non-2xx and "provider not reached" were asserted, no exact code/body logged |
| Expired | 403 | `access_blocked` / `"virtual key has expired"` |
| Request limit | 429 | not observed verbatim — `TestAIGatewayQual_RequestRateLimit` asserts only the status code (429); no RECORD line captured the body |
| Budget exceeded | 402 | `budget_exceeded` / `"Budget exceeded: vk_model_config * budget exceeded: 0.0001 >= 0.0000 dollars"` — names the internal component (`vk_model_config`) and compares in dollars; the pricing catalog priced a ~9-token `gpt-4o` call at `$0.0001`, well over the `$0.00001` budget |

All eight cases confirm the provider was **never reached** (`mockRequests`
delta stayed 0) regardless of whether the exact body was logged.

### Exported spans (`genai_extension`)

| Surface | Span name | Attribute keys observed |
|---|---|---|
| chat | `chat gpt-4o` | `bifrost.fallback_index`, `bifrost.provider.name`, `bifrost.retries`, `bifrost.selected_key.id`, `bifrost.selected_key.name`, `bifrost.virtual_key.id`, `bifrost.virtual_key.name`, `gen_ai.operation.name`, `gen_ai.provider.name`, `gen_ai.request.message_count`, `gen_ai.request.model`, `gen_ai.response.created`, `gen_ai.response.finish_reason`, `gen_ai.response.finish_reasons`, `gen_ai.response.id`, `gen_ai.response.model`, `gen_ai.response.object`, `gen_ai.usage.cost`, `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens`, `gen_ai.usage.total_tokens`, `request.type` (`chat_completion`) |
| chat, streaming | `chat gpt-4o` (same span name/operation as non-streaming; not re-printed by this test's own RECORD line) | Same shape as non-streaming chat when the export lands cleanly — confirmed fields: `HasUsage`, `OutputTokens` (== 7, matching the SSE `completion_tokens`). The full attribute map was not itself logged by this test (only these two derived fields were asserted); see **G-stream-usage-race** — ~20% of exports of this surface permanently drop every `gen_ai.response.*` / `gen_ai.usage.*` / `finish_reason` attribute with no error logged |
| embeddings | `embeddings text-embedding-3-small` | `bifrost.fallback_index`, `bifrost.provider.name`, `bifrost.retries`, `bifrost.selected_key.id`, `bifrost.selected_key.name`, `bifrost.virtual_key.id`, `bifrost.virtual_key.name`, `gen_ai.operation.name`, `gen_ai.provider.name`, `gen_ai.request.model`, `gen_ai.usage.cost`, `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens` (0), `gen_ai.usage.total_tokens`, `request.type` (`embedding`) |
| responses | `chat gpt-4o` (same span name as plain chat; distinguished only by `request.type`) | `bifrost.fallback_index`, `bifrost.provider.name`, `bifrost.retries`, `bifrost.selected_key.id`, `bifrost.selected_key.name`, `bifrost.virtual_key.id`, `bifrost.virtual_key.name`, `gen_ai.operation.name` (`chat`), `gen_ai.provider.name`, `gen_ai.request.message_count`, `gen_ai.request.model`, `gen_ai.response.id`, `gen_ai.response.model`, `gen_ai.usage.cost`, `gen_ai.usage.input_tokens` (0 in the recorded sample), `gen_ai.usage.output_tokens`, `gen_ai.usage.total_tokens`, `request.type` (`responses`) |
| messages | `chat claude-3-5-sonnet-20241022` | `bifrost.fallback_index`, `bifrost.provider.name` (`anthropic`), `bifrost.retries`, `bifrost.selected_key.id`, `bifrost.selected_key.name`, `bifrost.virtual_key.id`, `bifrost.virtual_key.name`, `gen_ai.operation.name` (`chat`), `gen_ai.provider.name` (`anthropic`), `gen_ai.request.message_count`, `gen_ai.request.model`, `gen_ai.response.finish_reason`, `gen_ai.response.finish_reasons`, `gen_ai.response.id`, `gen_ai.response.model`, `gen_ai.usage.cost` (`0` — mock model unpriced), `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens`, `gen_ai.usage.total_tokens`, `request.type` (`responses` — Bifrost routes the native Anthropic Messages call through its internal "responses"-shaped request type, same as row above) |
| missing usage | `chat gpt-4o` (via `modelChat`; not re-printed by this test's RECORD line) | Confirmed: `status=Ok`, `gen_ai.usage.cost:0` IS present, but `gen_ai.usage.input_tokens` / `gen_ai.usage.output_tokens` keys are ABSENT entirely (not present-and-zero) — this is the "absent, not zero" shape plan 4 classifies as usage unknown. The full attribute map beyond these facts was not printed verbatim in the RECORD line (truncated in the source report) |
| retry (per attempt) | `chat gpt-4o` (via `modelChat`; not re-printed by this test's RECORD line) | One span per provider attempt: `[[failonce]]` produced 2 spans for 1 client call (`max_retries: 1`); summed `OutputTokens` across both spans = 7 — i.e. usage is counted for exactly the one attempt that succeeded, never doubled. Per-span attribute map not printed verbatim by this test's RECORD line (only span count + summed tokens) |
| cancelled stream | not printed by this RECORD line (same operation as `chat gpt-4o`, inferred) | Confirmed: `status="Error"`, `StatusMessage="streaming request failed"`, `hasUsage=false`, `output=0`. Bifrost marks a client-cancelled stream as a span **error**, not `Ok`/cancelled — plan 4 should classify on this `StatusMessage` string if it needs to distinguish "client walked away" from a real provider error. Exactly one span was produced (no duplicate on cancel) |

Resource attributes observed: **not observed**. Every span query in this
suite (`gatewaySpans` in `e2e/aigateway_helpers_test.go`) selects only
`SpanAttributes` from `otel.otel_traces` — `ResourceAttributes` is read only
inside a `LIKE`-based credential sweep (`TestAIGatewayQual_NoCredentialInTelemetry`),
which confirms no provider secret appears there but never printed the
resource attribute set itself. `service.name` is set via the plugin's
`service_name: "ai-gateway"` config (confirmed in
`deploy/compose/aigateway/bifrost.config.json`), but its live on-span value
was not independently queried — plan 2 stamps `avuru.tenant` beside it and
should verify the exact resource-attribute shape when that processor is
built, rather than assuming this qualification observed it.

### RTK

- Version: `rtk 0.49.0`
- `rtk gain --all --format json` sample (re-run live on this machine during
  Task 12; identical to the sample captured during Task 1):

```json
{
  "summary": {
    "total_commands": 3,
    "total_input": 1599,
    "total_output": 395,
    "total_saved": 1204,
    "avg_savings_pct": 75.29706066291432,
    "total_time_ms": 69,
    "avg_time_ms": 23
  },
  "daily": [
    {
      "date": "2026-09-23",
      "commands": 3,
      "input_tokens": 1599,
      "output_tokens": 395,
      "saved_tokens": 1204,
      "savings_pct": 75.29706066291432,
      "total_time_ms": 69,
      "avg_time_ms": 23
    }
  ],
  "weekly": [
    {
      "week_start": "2026-09-21",
      "week_end": "2026-09-27",
      "commands": 3,
      "input_tokens": 1599,
      "output_tokens": 395,
      "saved_tokens": 1204,
      "savings_pct": 75.29706066291432,
      "total_time_ms": 69,
      "avg_time_ms": 23
    }
  ],
  "monthly": [
    {
      "month": "2026-09",
      "commands": 3,
      "input_tokens": 1599,
      "output_tokens": 395,
      "saved_tokens": 1204,
      "savings_pct": 75.29706066291432,
      "total_time_ms": 69,
      "avg_time_ms": 23
    }
  ]
}
```

Field names for plan 4's exporter to decode: `summary.total_commands`,
`summary.total_input`, `summary.total_output`, `summary.total_saved`,
`summary.avg_savings_pct`, `summary.total_time_ms`, `summary.avg_time_ms`;
per-entry keys of `daily[]` (also `weekly[]`/`monthly[]`, same shape):
`date`/`week_start`+`week_end`/`month`, `commands`, `input_tokens`,
`output_tokens`, `saved_tokens`, `savings_pct`, `total_time_ms`,
`avg_time_ms`.

### Management-API admin authentication (Task 12 step 1 probe)

Booted a temporary, uncommitted config (`bifrost.config.auth-probe.json`,
deleted after the probe) with
`governance.auth_config = {"is_enabled": true, "admin_username": "avuru", "admin_password": "probe-pw-1"}`
against compose project `avuru-obs-aigateway-e2e`,
`AVURUOBS_AUTH_ADMIN_PASSWORD=e2e-admin-pw` (the avuru-obs hub's own admin
password — unrelated to Bifrost's, set only so the hub itself boots).

```
$ curl -s -o /dev/null -w '%{http_code}\n' http://localhost:18090/api/governance/virtual-keys
401
$ curl -s -o /dev/null -w '%{http_code}\n' -u avuru:probe-pw-1 http://localhost:18090/api/governance/virtual-keys
200
$ curl -s -o /dev/null -w '%{http_code}\n' -H 'Authorization: Bearer probe-pw-1' http://localhost:18090/api/governance/virtual-keys
401
```

- No credentials → `401`.
- **HTTP Basic auth with `admin_username`/`admin_password` → `200`.** This is
  the mechanism plan 3's admin client implements.
- A bearer token of the admin password → `401` (not the mechanism).
- Basic auth answered `200`, so the `POST /api/auth/login`-or-similar
  fallback probe was not needed (the brief only calls for it when neither
  basic nor bearer succeeds).
- Inference is unaffected by admin auth: a virtual key created via the
  authenticated management API (`curl -u avuru:probe-pw-1 -X POST
  .../api/governance/virtual-keys ...`) then called `/v1/chat/completions`
  with **no** admin credentials at all (only the `x-bf-vk` header) and got
  `200` with a normal mock completion. The management API requires admin
  Basic auth; the inference API does not — it is gated purely by the
  virtual key.
- Stack was torn down with `down -v` and
  `deploy/compose/aigateway/bifrost.config.auth-probe.json` deleted; it was
  never committed.

### Management routes with governance auth on (`make e2e-aigateway-auth`, 2026-12-08)

Config: `deploy/compose/aigateway/bifrost.config.auth.json` (the attributed
config with `governance.auth_config.is_enabled: true`, as the chart renders
it; `logs_store` disabled, as the chart ships it).

- **401 without credentials:** every governance route probed
  (`virtual-keys` list/get/create/update/delete/rotate, `budgets`,
  `rate-limits`, `teams`, `customers`, `model-configs`, `providers`,
  `pricing-overrides`), `/api/providers` (list, get, create, update, keys),
  `/api/keys`, `/api/models`, `/api/models/catalog`, `/api/config` (GET, PUT,
  metadata), `/api/proxy-config`, `/api/pricing/force-sync`, `/api/plugins`
  (list, loaded, get, create, update, delete), `/api/mcp/clients`,
  `/api/mcp/client`, `/api/mcp/sessions`, `/api/oauth2/sessions`,
  `/api/prompt-repo/prompts`, `/api/feature-flags`, `/api/notifications`,
  `/api/session/ws-ticket`, `/api/cache/clear/{id}`, `/metrics`.
- **Not registered** under the chart's config: the logging routes
  (`/api/logs*`, `/api/mcp-logs*`), since `logs_store` is off. Bifrost's
  dashboard registers a catch-all GET last, so an unknown GET path answers
  200 with the dashboard's HTML shell, with or without credentials; the probe
  checks these routes answer byte-for-byte like a path that does not exist.
  At v2.2.1 the logging handler is registered with the same API middleware as
  the others (`server.go`, `RegisterAPIRoutes`), so it would be gated if the
  log store were turned on; that configuration is not exercised.
- **Public by design:** `/health`, `/api/version`,
  `/api/session/is-auth-enabled` (200); `/api/governance/virtual-keys/quota`
  (self-service, the virtual key is the credential: 401 without one);
  `/.well-known/*` (404, OAuth discovery off).
- Inference keeps working with only `x-bf-vk` (200), and the hub manages the
  gateway through HTTP Basic (the governance suite passes in this mode).

## Gaps

| Id | Capability | Blocking? | Consequence |
|---|---|---|---|
| G-stream-usage-race | Streaming chat spans reliably carrying usage (row 2) | No — non-blocking for the integration as a whole; load-bearing for plan 4's classification | ~20% of streaming chat completions export a span with only request-side attributes and none of the response-side ones (`gen_ai.response.*`, `gen_ai.usage.*`, `finish_reason`), permanently (not a flush-timing race — re-querying up to 30s later never recovers the attributes), even though the client always receives the full usage chunk over SSE. Non-streaming usage was 100% reliable across every full-suite run. Plan 4 must treat a streaming span with missing usage as "unknown" (its existing rule for missing usage generally) rather than assume streaming usage is always present; this is reported to Bifrost upstream, not forked around |
| F-oauth2-register | Nothing writes to the gateway's store without the admin credentials | **Mitigated, residual gap open** (2026-12-08). Mitigation: the chart renders a default-on NetworkPolicy (`aiGateway.networkPolicy`) so only the hub, pods carrying `avuru.obs/ai-gateway-client=true` and the listed namespaces can reach the gateway; it needs a CNI that enforces NetworkPolicy. It is layer 4: it narrows WHO connects and cannot block the path, so an allowed client can still call `/oauth2/register`. Follow-up: re-qualify after a Bifrost upgrade that gates the route, or put a path-allowlist proxy in the pod | `POST /oauth2/register` (MCP OAuth dynamic client registration) is registered with no middleware at v2.2.1 (`mcpoauth2issuance.go`: "These routes are public") and is not gated on OAuth mode either: with governance auth on and OAuth discovery off (404), a well-formed body answered **201** three times and wrote three client rows to Bifrost's SQLite store. A client alone grants nothing (the authorization step needs a consent flow), but anything that can reach the gateway Service can add rows without bound. `/oauth2/authorize` and `/oauth2/token` are reachable the same way (400 on a malformed request) |
| G-store-busy-after-restart | Writes right after a gateway restart | No | For a few seconds after Bifrost restarts, while its startup writes run, a key update can fail `500 "Failed to update virtual key: database is locked"` though reads already answer. The hub reports it as a 502 carrying that message; retrying succeeds. Seen in the auth-off fresh-stack runs of the policy e2e (`RECORD gateway store busy`), not in the auth-on run, and never outside that window (6/6 direct updates succeeded otherwise) |

No `G-pricing`: the budget test (`TestAIGatewayQual_BudgetBlocksAndPersists`)
passed cleanly against the real pricing catalog fetched at boot (12,574
model-parameter records from `https://getbifrost.ai/datasheet`) both required
runs — a ~9-token `gpt-4o` call priced at `$0.0001` and correctly tripped a
`$0.00001` budget.

## Gate decision

- [x] Every row required by plans 2–4 is PASS, or has a non-blocking gap with a stated consequence.
- [x] Decision: **proceed to plan 2** — `controller (Claude Fable 5.1 session for egilberny), 2026-09-23`

### Corrections plans 2–3 must apply

- **Key attribute name**: the span attribute carrying the virtual-key id is
  `bifrost.virtual_key.id`. `design/2026-09-22-ai-gateway.md`'s "Collection: a
  trusted attribution path" step 1 says `virtual_key_id` — that is wrong.
  Plan 2's `aiattribution` processor default (`key_attribute`) must be
  `bifrost.virtual_key.id`, or it drops every span (0 matches — the exact
  failure mode this qualification suite hit before the fix).
- **`budgets` array**: virtual-key budgets are created as `budgets: [{max_limit, reset_duration}]`,
  an array, never a singular `budget` object.
- **`key_ids`**: `provider_configs` entries need `key_ids: ["*"]` (or explicit
  key UUIDs) to be usable at all — a bare `{provider, allowed_models,
  weight}` object silently stores zero usable keys and 400s
  `no_key_supports_model` even for an allowed model. This is undocumented in
  Bifrost's own API docs; found by inspecting the bundled admin UI's JS.
- **Prefixed model names**: clients must address models as
  `<provider>/<model>` (e.g. `openai/gpt-4o`, `anthropic/claude-3-5-sonnet-20241022`)
  — a bare model name 400s with "could not auto resolve a provider for the
  request, please specify a provider explicitly". The exported span's
  `gen_ai.request.model` is nonetheless always the **bare** model name
  (`gpt-4o`), never provider-prefixed — plan 2/4 code that matches on this
  attribute must not expect the prefix.
- **Admin-auth mechanism**: the management API (`/api/governance/*`) is
  gated by HTTP Basic auth against `governance.auth_config.admin_username`/
  `admin_password` when `is_enabled: true`; a bearer token of the same
  password does not work. Inference (`/v1/chat/completions` etc., gated by
  `x-bf-vk`) is unaffected by this setting either way. Plan 3's admin client
  must send `Authorization: Basic base64(admin_username:admin_password)`.

- **Key updates are partial** (added 2026-12-08): an absent field in
  `PUT /api/governance/virtual-keys/{id}` means "unchanged", so the hub sends
  the whole policy every time and reads it back (see "Virtual-key update").

A gap that would require changing Bifrost is reported here and to the spec's
author. It does not start a fork.
