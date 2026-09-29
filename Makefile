SHELL := /usr/bin/env bash

BIN_DIR       ?= bin
AGENT_BIN     ?= $(BIN_DIR)/lb-health-agent
EXT_BIN       ?= $(BIN_DIR)/lb-e2e-tests-ext
IMAGE         ?= quay.io/$(USER)/lb-health-agent:latest
CONTAINER_CLI ?= podman

# The default suite is the live scenario set; revived historical scenarios carry
# the "legacy" label and are opt-in (see docs/test-cases.md).
LABEL_FILTER  ?= !legacy
GINKGO_FLAGS  ?=
TEST_TIMEOUT  ?= 90m

.PHONY: all
all: lint unit build

.PHONY: build
build: agent ext

.PHONY: agent
agent:
	go build -o $(AGENT_BIN) ./cmd/lb-health-agent

.PHONY: ext
ext:
	go build -o $(EXT_BIN) ./cmd/lb-e2e-tests-ext

.PHONY: image
image:
	$(CONTAINER_CLI) build -t $(IMAGE) cmd/lb-health-agent/

.PHONY: image-push
image-push: image
	$(CONTAINER_CLI) push $(IMAGE)

# Plain Ginkgo entrypoint. Requires KUBECONFIG and LB_HEALTH_AGENT_IMAGE.
# Every spec creates real, billable cloud resources — see AGENTS.md.
.PHONY: test
test:
	@if [ -z "$$KUBECONFIG" ]; then \
		echo "KUBECONFIG is not set — running the suite needs a real cluster."; \
		echo "(Enumerating specs does not: try 'make dry-run' or 'make spec-names'.)"; \
		exit 1; \
	fi
	go test ./test/e2e -timeout $(TEST_TIMEOUT) -args \
		-ginkgo.label-filter='$(LABEL_FILTER)' -ginkgo.v $(GINKGO_FLAGS)

# Cheap structural check: builds the whole spec tree and runs nothing. No
# cluster, no kubeconfig, no network. This is what proves a revived scenario
# still compiles into a valid spec.
.PHONY: dry-run
dry-run:
	go test ./test/e2e -v -timeout 5m -args \
		-ginkgo.dry-run -ginkgo.v -ginkgo.no-color \
		-ginkgo.label-filter='$(LABEL_FILTER)'

# Spec names as the run commands, the docs and the aggregator see them.
# `make spec-names > f` on two revisions and diff: a change that only moves
# code must not change this list. Offline, like dry-run.
.PHONY: spec-names
spec-names:
	@report=$$(mktemp); log=$$(mktemp); \
	if ! go test ./test/e2e -args -ginkgo.dry-run -ginkgo.no-color \
		-ginkgo.label-filter='$(LABEL_FILTER)' \
		--ginkgo.json-report=$$report >$$log 2>&1; then \
		echo "spec discovery failed:" >&2; cat $$log >&2; \
		rm -f $$report $$log; exit 1; \
	fi; \
	python3 hack/spec-names.py $$report; status=$$?; \
	rm -f $$report $$log; exit $$status

# Plain Go unit tests for the non-e2e packages. Offline; no cluster.
# ./test/e2e is excluded on purpose — it is a Ginkgo suite, covered by dry-run.
.PHONY: unit
unit:
	go test ./cmd/... ./pkg/...

.PHONY: lint
lint:
	go vet ./...
	@out=$$(gofmt -l . | grep -v '^vendor/' || true); \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

.PHONY: aggregate
aggregate:
	python3 hack/aggregate-results.py results $(AGG_FLAGS)

# Optional: only for hermetic builds. vendor/ is gitignored on purpose.
.PHONY: vendor
vendor:
	go mod tidy
	go mod vendor

.PHONY: clean
clean:
	rm -rf $(BIN_DIR)
