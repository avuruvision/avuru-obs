# Thin root dispatcher ONLY — build logic lives in each component
# (agent_docs/development.md). Keep it that way.
.PHONY: hub ui ui-image gateway-image agent-image check helm-check e2e e2e-compat e2e-helm e2e-ui dev dev-clean version version-set notices sync-hub-chart e2e-aigateway e2e-aigateway-content-on e2e-aigateway-attribution e2e-aigateway-auth

COMPOSE := docker compose -f deploy/compose/docker-compose.yaml

# Single source of truth for the version (see RELEASING.md). `make version`
# prints it; `make version-set V=x.y.z` stamps it into the components. The hub
# takes its version from the build tag (hub/Dockerfile ARG VERSION), so it has
# no file to stamp.
version:
	@cat VERSION

version-set:
	@test -n "$(V)" || { echo "usage: make version-set V=x.y.z[-SNAPSHOT]"; exit 1; }
	@printf '%s\n' "$(V)" > VERSION
	@perl -i -pe 's/"version": ".*"/"version": "$(V)"/ && ($$done=1) if !$$done' ui/package.json
	@perl -i -pe 's/^version: .*/version: $(V)/ && ($$done=1) if !$$done' deploy/helm/avuruobs/Chart.yaml
	@perl -i -pe 's/^appVersion: .*/appVersion: "$(V)"/ && ($$done=1) if !$$done' deploy/helm/avuruobs/Chart.yaml
	@perl -i -pe 's{(avuru-obs-(?:hub|ui|gateway|tdp-estimator)):\S+}{$$1:$(V)}g' deploy/helm/avuruobs/Chart.yaml
	@# The clone-free eval compose runs RELEASED images, so its default has to be
	@# the newest released minor — never the in-development one, because the
	@# README tells readers to curl that file straight off main. Snapshots are
	@# therefore skipped: a v0.9 tag does not exist until v0.9.0 ships.
	@case "$(V)" in *SNAPSHOT*) : ;; *) perl -i -pe 's/AVURUOBS_VERSION:-v[0-9]+\.[0-9]+/AVURUOBS_VERSION:-v$(shell echo $(V) | cut -d. -f1-2)/g' deploy/compose/docker-compose.release.yaml ;; esac
	@# The README names the latest RELEASE, so a snapshot leaves it alone.
	@# tools/check-readme-version.sh (in `make check`) fails when it lags the changelog.
	@case "$(V)" in *SNAPSHOT*) : ;; *) perl -i -pe 's/^> \*\*v[0-9]+\.[0-9]+\.[0-9]+\*\* released [0-9]{4}-[0-9]{2}-[0-9]{2}/> **v$(V)** released $(shell date +%F)/' README.md ;; esac
	@$(MAKE) --no-print-directory sync-hub-chart
	@echo "version set to $(V) (VERSION, ui/package.json, Chart.yaml, README status line on a release, hub chart copy)"

# Sync the sensor-relevant chart files into the hub so the collection applier
# can render them via go:embed — which cannot reach outside the hub module,
# hence the committed copy (design/2026-07-27-collection-control-plane.md).
# A unit test (hub/internal/collection/chartsync_test.go) fails when these
# drift from deploy/helm/avuruobs — rerun this target after editing them.
sync-hub-chart:
	mkdir -p hub/internal/collection/chart/templates
	cp deploy/helm/avuruobs/Chart.yaml hub/internal/collection/chart/Chart.yaml
	cp deploy/helm/avuruobs/values.yaml hub/internal/collection/chart/values.yaml
	cp deploy/helm/avuruobs/templates/_helpers.tpl hub/internal/collection/chart/templates/_helpers.tpl
	cp deploy/helm/avuruobs/templates/sensor-config.yaml hub/internal/collection/chart/templates/sensor-config.yaml
	cp deploy/helm/avuruobs/templates/sensor-daemonset.yaml hub/internal/collection/chart/templates/sensor-daemonset.yaml

# Regenerates THIRD-PARTY-NOTICES.md (Apache §4 attribution for bundled
# dependencies) — required fresh before every release (RELEASE-CHECKLIST.md).
notices:
	bash tools/notices/generate.sh

hub:
	$(MAKE) -C hub build

# UI is a separate deployable now — build the static export only (served by
# its own nginx image / the UI container), no longer copied into the hub.
ui:
	cd ui && npm run build

ui-image:
	docker build -f ui/Dockerfile -t avuru-obs-ui:local .

gateway-image:
	docker build -f gateway/Dockerfile -t avuru-obs-gateway:local .

agent-image:
	docker build -f sensor/agent/Dockerfile -t avuru-obs-agent:local .

# Every in-repo gateway module is its own Go module (OCB resolves them via
# `replaces`), so each needs building and testing explicitly — a module missing
# from this list is a module CI does not gate.
GATEWAY_MODULES := sentryreceiver avuruingestauth tenantfromauth aiattribution

# Every in-repo sensor module (like the gateway modules) is its own Go
# module — a module missing from this list is a module CI does not gate.
SENSOR_MODULES := tdp-estimator
# Client binaries under clients/ — separate modules with their own toolchains,
# so they never weigh on the hub build.
CLIENTS := cli grafana-datasource
# Test-support tools under tools/ that are their own Go module and ship as an
# image the e2e overlays build — a break there breaks an e2e, so `check` gates it.
TOOLS := mockllm

check:
	@tools/check-readme-version.sh
	cd hub && go build ./... && go test -race ./...
	@for m in $(GATEWAY_MODULES); do \
		echo "== gateway/$$m"; \
		( cd gateway/$$m && go build ./... && go vet ./... && go test ./... ) || exit 1; \
	done
	@for m in $(SENSOR_MODULES); do \
		echo "== sensor/$$m"; \
		( cd sensor/$$m && go build ./... && go vet ./... && go test ./... ) || exit 1; \
	done
	@for c in $(CLIENTS); do \
		echo "== clients/$$c"; \
		( cd clients/$$c && go build ./... && go vet ./... && go test ./... ) || exit 1; \
	done
	@for x in $(TOOLS); do \
		echo "== tools/$$x"; \
		( cd tools/$$x && go build ./... && go vet ./... && go test ./... ) || exit 1; \
	done
	cd ui && npm run lint && npm run build

# Fixed, known admin password so the authenticated e2e harness (e2e/auth_helpers.go)
# can log in deterministically. The normal dev/prod path (`make dev`) leaves
# AVURUOBS_AUTH_ADMIN_PASSWORD unset — empty means "generate one and log it once".
e2e: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e:
	$(COMPOSE) down -v --remove-orphans
	$(COMPOSE) up -d --build --wait clickhouse hub
	$(COMPOSE) up -d --build gateway demo
	sleep 3 && cd tools/seed && go run . -endpoint http://localhost:4318 -fixtures ../../deploy/compose/seed/fixtures
	cd e2e && go test -tags=e2e -count=1 -v ./... ; rc=$$? ; cd .. && $(COMPOSE) down -v && exit $$rc

# OPT-IN protocol conformance e2e (wider-ingest I-4): Jaeger/Zipkin/
# remote-write-v2/Loki receivers + enforce auth + dual-write forward-sink.
# Isolated project name and remapped host ports, so it can run next to a live
# stack on a shared machine (deploy/compose/docker-compose.compat-e2e.yaml).
COMPAT_COMPOSE := docker compose -p avuru-compat-e2e \
	-f deploy/compose/docker-compose.yaml \
	-f deploy/compose/docker-compose.compat-e2e.yaml

e2e-compat: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e-compat:
	$(COMPAT_COMPOSE) down -v --remove-orphans
	$(COMPAT_COMPOSE) up -d --build --wait clickhouse hub
	$(COMPAT_COMPOSE) up -d --build gateway forward-sink
	cd e2e && AVURUOBS_E2E_COMPAT=1 \
		AVURUOBS_E2E_HUB_URL=http://localhost:18085 \
		AVURUOBS_E2E_CH_URL=http://localhost:18124 \
		go test -tags=e2e -count=1 -v -run Compat ./... ; rc=$$? ; \
	cd .. && $(COMPAT_COMPOSE) down -v && exit $$rc

# OPT-IN AI-gateway qualification (design/2026-09-22-ai-gateway.md, plan 1):
# Bifrost by digest + mockllm + a collector WITHOUT content redaction, so the
# gateway's own content controls are what gets measured. Isolated project name
# and remapped host ports (deploy/compose/docker-compose.aigateway-e2e.yaml).
AIGATEWAY_COMPOSE := docker compose -p avuru-obs-aigateway-e2e \
	-f deploy/compose/docker-compose.yaml \
	-f deploy/compose/docker-compose.aigateway-e2e.yaml
# The same prefix, relative to e2e/ — the suite drives `docker compose restart`
# and `stop hub` itself for the persistence and outage checks.
AIGATEWAY_COMPOSE_ARGS := -p avuru-obs-aigateway-e2e \
	-f ../deploy/compose/docker-compose.yaml \
	-f ../deploy/compose/docker-compose.aigateway-e2e.yaml

e2e-aigateway: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e-aigateway:
	$(AIGATEWAY_COMPOSE) down -v --remove-orphans
	$(AIGATEWAY_COMPOSE) up -d --build --wait clickhouse hub
	$(AIGATEWAY_COMPOSE) up -d --build gateway mockllm ai-gateway
	cd e2e && AVURUOBS_E2E_AIGATEWAY=1 \
		AVURUOBS_E2E_HUB_URL=http://localhost:18086 \
		AVURUOBS_E2E_CH_URL=http://localhost:18125 \
		AVURUOBS_E2E_COMPOSE_ARGS="$(AIGATEWAY_COMPOSE_ARGS)" \
		go test -tags=e2e -count=1 -v -run 'AIGatewayQual' ./... ; rc=$$? ; \
	cd .. && $(AIGATEWAY_COMPOSE) down -v && exit $$rc

# Content ON at both controls: the sentinel MUST show up. This is the run that
# proves the suppression test in e2e-aigateway is capable of failing.
e2e-aigateway-content-on: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e-aigateway-content-on: export AVURUOBS_AIGATEWAY_CONFIG := bifrost.config.content-on.json
e2e-aigateway-content-on:
	$(AIGATEWAY_COMPOSE) down -v --remove-orphans
	$(AIGATEWAY_COMPOSE) up -d --build --wait clickhouse hub
	$(AIGATEWAY_COMPOSE) up -d --build gateway mockllm ai-gateway
	cd e2e && AVURUOBS_E2E_AIGATEWAY=1 AVURUOBS_E2E_AIGATEWAY_CONTENT_ON=1 \
		AVURUOBS_E2E_HUB_URL=http://localhost:18086 \
		AVURUOBS_E2E_CH_URL=http://localhost:18125 \
		go test -tags=e2e -count=1 -v -run 'AIGatewayQual_ContentOnIsDetectable' ./... ; rc=$$? ; \
	cd .. && $(AIGATEWAY_COMPOSE) down -v && exit $$rc

# The shipped collection path (design/2026-09-22-ai-gateway.md, plan 2):
# Bifrost exports to the bearer-authenticated receiver, and aiattribution
# lands each span under the project its key belongs to — or drops it.
e2e-aigateway-attribution: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e-aigateway-attribution: export AVURUOBS_AIGATEWAY_CONFIG := bifrost.config.attributed.json
e2e-aigateway-attribution:
	$(AIGATEWAY_COMPOSE) down -v --remove-orphans
	$(AIGATEWAY_COMPOSE) up -d --build --wait clickhouse hub
	$(AIGATEWAY_COMPOSE) up -d --build gateway mockllm ai-gateway
	cd e2e && AVURUOBS_E2E_AIGATEWAY=1 AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION=1 \
		AVURUOBS_E2E_HUB_URL=http://localhost:18086 \
		AVURUOBS_E2E_CH_URL=http://localhost:18125 \
		AVURUOBS_E2E_COMPOSE_ARGS="$(AIGATEWAY_COMPOSE_ARGS)" \
		go test -tags=e2e -count=1 -v -run 'AIGatewayAttribution|AIGatewayGovernance' ./... ; rc=$$? ; \
	cd .. && $(AIGATEWAY_COMPOSE) down -v && exit $$rc

# The chart's management mode: Bifrost governance auth ON (HTTP Basic), the
# hub holding the admin credentials. Runs the attribution and governance
# suites through it, plus the probe that every management route sharing the
# inference port refuses a caller without those credentials.
e2e-aigateway-auth: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e-aigateway-auth: export AVURUOBS_AIGATEWAY_CONFIG := bifrost.config.auth.json
e2e-aigateway-auth: export AVURUOBS_AIGATEWAY_ADMIN_USERNAME := avuru-hub
e2e-aigateway-auth: export AVURUOBS_AIGATEWAY_ADMIN_PASSWORD := e2e-gateway-admin-pw
e2e-aigateway-auth:
	$(AIGATEWAY_COMPOSE) down -v --remove-orphans
	$(AIGATEWAY_COMPOSE) up -d --build --wait clickhouse hub
	$(AIGATEWAY_COMPOSE) up -d --build gateway mockllm ai-gateway
	cd e2e && AVURUOBS_E2E_AIGATEWAY=1 AVURUOBS_E2E_AIGATEWAY_ATTRIBUTION=1 \
		AVURUOBS_E2E_AIGATEWAY_ADMIN=avuru-hub:e2e-gateway-admin-pw \
		AVURUOBS_E2E_HUB_URL=http://localhost:18086 \
		AVURUOBS_E2E_CH_URL=http://localhost:18125 \
		AVURUOBS_E2E_COMPOSE_ARGS="$(AIGATEWAY_COMPOSE_ARGS)" \
		go test -tags=e2e -count=1 -v -run 'AIGatewayAttribution|AIGatewayGovernance|AIGatewayAuth' ./... ; rc=$$? ; \
	cd .. && $(AIGATEWAY_COMPOSE) down -v && exit $$rc

# Chart render assertions (lint + template matrix) — fast, no cluster.
helm-check:
	bash deploy/helm/template-test.sh

# Helm install smoke: kind cluster + helm install + seed + assert (traces +
# correlated logs). Owns the kind lifecycle (deploy/helm/e2e-helm.sh).
e2e-helm:
	bash deploy/helm/e2e-helm.sh

# UI smoke (Playwright) against the seeded stack — Playwright hits the UI
# origin (:3001), which serves the SPA and proxies /api to the hub.
# Same pinned admin password as `make e2e`: ui/e2e/global-setup.ts signs in with
# it once and hands every spec the session. Without it the hub generates a
# password nobody knows, every spec bounces to /login, and the only way to run
# the suite was an out-of-band anonymous-access override — which is exactly why
# it went years without being a CI gate.
e2e-ui: export AVURUOBS_AUTH_ADMIN_PASSWORD := e2e-admin-pw
e2e-ui:
	$(COMPOSE) down -v --remove-orphans
	$(COMPOSE) up -d --build --wait clickhouse hub
	$(COMPOSE) up -d --build gateway demo ui
	sleep 3 && cd tools/seed && go run . -endpoint http://localhost:4318 -fixtures ../../deploy/compose/seed/fixtures
	cd ui && npx playwright test ; rc=$$? ; cd .. && $(COMPOSE) down -v && exit $$rc

dev:
	$(COMPOSE) up --build

dev-clean:
	$(COMPOSE) down -v
