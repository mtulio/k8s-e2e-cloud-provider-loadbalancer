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
all: lint build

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
.PHONY: test
test:
	go test ./test/e2e -timeout $(TEST_TIMEOUT) -args \
		-ginkgo.label-filter='$(LABEL_FILTER)' -ginkgo.v $(GINKGO_FLAGS)

# Cheap structural check: builds the whole spec tree without touching a cluster.
# This is what proves a revived scenario still compiles into a valid spec.
# KUBECONFIG must point at a readable file; the cluster need not be reachable.
.PHONY: dry-run
dry-run:
	go test ./test/e2e -v -timeout 5m -args \
		-ginkgo.dry-run -ginkgo.v -ginkgo.no-color \
		-ginkgo.label-filter='$(LABEL_FILTER)'

# Spec names as the tooling and the docs see them. `make spec-names > f` on two
# revisions and diff: a refactor must not change this list.
.PHONY: spec-names
spec-names:
	@report=$$(mktemp); \
	go test ./test/e2e -args -ginkgo.dry-run -ginkgo.no-color \
		--ginkgo.json-report=$$report >/dev/null 2>&1; \
	python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print("\n".join(sorted(" ".join(s["ContainerHierarchyTexts"]+[s["LeafNodeText"]]) for s in d[0]["SpecReports"] if s.get("LeafNodeText"))))' $$report; \
	rm -f $$report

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
