# Bosun developer commands. `make` alone lists them.
# Keep the table in CLAUDE.md §10 in sync with this file.
.DEFAULT_GOAL := help

GO        ?= go
PYTHON    ?= python3
DOCS_VENV ?= .venv-docs
PLATFORMS ?= linux/amd64 linux/arm64
IMAGE     ?= ghcr.io/flogfr/bosun
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
PKG       ?= ./...
GOLANGCI_LINT_VERSION ?= v2.16.0
GOVERSION := $(shell $(GO) env GOVERSION 2>/dev/null)
GOLANGCI_LINT_DIR := bin/tools/golangci-lint-$(GOLANGCI_LINT_VERSION)-$(GOVERSION)
GOLANGCI_LINT := $(GOLANGCI_LINT_DIR)/golangci-lint
HELM_VERSION ?= v4.3.3
HELM_DIR  := bin/tools/helm-$(HELM_VERSION)
HELM      := $(HELM_DIR)/helm
# Kubernetes version of the kube-apiserver and etcd used by test-e2e.
ENVTEST_K8S_VERSION ?= 1.37.0
ENVTEST_DIR := bin/tools/envtest-$(ENVTEST_K8S_VERSION)
DIST_DIR  ?= dist
# Spec: DIST-007
LDFLAGS   := -s -w -X main.version=$(VERSION)

empty :=
space := $(empty) $(empty)
comma := ,

.PHONY: help check spec-check lint test test-chart test-e2e test-dist test-docker test-image bench \
        build build-all dist image images docs docs-serve clean

help: ## List available targets
	@grep -E '^[a-zA-Z0-9_-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "} {printf "  %-12s %s\n", $$1, $$2}'

check: spec-check lint test test-chart test-e2e test-dist docs ## Run all checks that need no Docker (before every commit)

spec-check: ## Verify traceability between specs and code/tests
	@hack/spec-check.sh

## ---- Tests -------------------------------------------------------------

test: ## Unit tests. Filters: SPEC=<ID|PREFIX>, RUN=<regex>, PKG=<package>
	@run='$(RUN)'; \
	if [ -n '$(SPEC)' ]; then \
	  run="$$(hack/spec-tests.sh '$(SPEC)')" || { echo "no test carries 'Verifies: $(SPEC)'" >&2; exit 1; }; \
	fi; \
	set -x; $(GO) test -race -count=1 $${run:+-run "$$run"} $(PKG)

test-chart: $(HELM) ## Render and check the Helm chart with a pinned helm
	HELM='$(abspath $(HELM))' $(GO) test -tags chart -count=1 ./test/chart/

test-e2e: $(ENVTEST_DIR)/.installed ## End-to-end tests against a real kube-apiserver (no cluster needed)
	ENVTEST_DIR='$(abspath $(ENVTEST_DIR))' $(GO) test -tags e2e -race -count=1 ./test/e2e/

# Decision: package a release with a fixed test version into bin/, so that
# the check never touches dist/, where a real release may be waiting.
test-dist: ## Package a test release and check its archives, checksums and chart
	@$(MAKE) --no-print-directory dist VERSION=v0.0.0-test DIST_DIR=bin/dist-test

# Decision: helm is installed at a pinned version from source, like
# golangci-lint, so the chart tests do not depend on what is on PATH.
$(HELM):
	GOBIN='$(abspath $(HELM_DIR))' GOTOOLCHAIN='$(GOVERSION)' \
	  $(GO) install helm.sh/helm/v4/cmd/helm@$(HELM_VERSION)

# Decision: test-e2e runs a real etcd and kube-apiserver as local processes
# (the envtest binaries of controller-tools), not kind: no Docker is needed,
# and the tests start in about a second on amd64 and arm64.
$(ENVTEST_DIR)/.installed: hack/envtest-install.sh
	hack/envtest-install.sh '$(ENVTEST_K8S_VERSION)' '$(ENVTEST_DIR)'
	@touch $@

test-docker: ## Unit tests inside Docker (no local Go needed)
	docker build --target test .

test-image: ## Build the image for every platform and check it (needs Docker)
	PLATFORMS='$(PLATFORMS)' hack/image-test.sh

bench: ## Benchmarks with memory stats (RUN=<regex> to filter)
	$(GO) test -run '^$$' -bench '$(or $(RUN),.)' -benchmem $(PKG)

lint: $(GOLANGCI_LINT) ## gofmt, go vet and golangci-lint (pinned version, built on first run)
	@out="$$(gofmt -l $$(git ls-files --cached --others --exclude-standard '*.go'))"; \
	if [ -n "$$out" ]; then echo "gofmt needed on:"; echo "$$out"; exit 1; fi
	$(GO) vet -tags chart,e2e $(PKG)
	$(GOLANGCI_LINT) run $(PKG)

# Decision: golangci-lint is installed at a pinned version, not taken from
# PATH, and built with the project's Go toolchain (GOTOOLCHAIN): a linter built
# with an older Go refuses newer code, and every contributor gets the same
# linters. The path holds both versions, so a bump of either rebuilds it.
$(GOLANGCI_LINT):
	GOBIN='$(abspath $(GOLANGCI_LINT_DIR))' GOTOOLCHAIN='$(GOVERSION)' \
	  $(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

## ---- Build -------------------------------------------------------------

build: ## Build bin/bosun for this machine
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/bosun ./cmd/bosun

# Verifies: DIST-001 — the binary half: every platform must cross-compile.
build-all: ## Cross-compile bin/bosun-<os>-<arch> for every platform in PLATFORMS
	@for p in $(PLATFORMS); do \
	  os=$${p%/*}; arch=$${p#*/}; \
	  echo "build $$os/$$arch -> bin/bosun-$$os-$$arch"; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags '$(LDFLAGS)' \
	    -o bin/bosun-$$os-$$arch ./cmd/bosun || exit 1; \
	done

# Spec: DIST-005, DIST-007
dist: build-all $(HELM) ## Package and check a release in dist/: archives, SHA256SUMS, chart (VERSION=vX.Y.Z)
	hack/dist.sh '$(VERSION)' '$(DIST_DIR)' '$(abspath $(HELM))' '$(PLATFORMS)'
	hack/dist-check.sh '$(DIST_DIR)' '$(VERSION)' '$(abspath $(HELM))' '$(PLATFORMS)'

image: ## Build the container image for this machine ($(IMAGE):$(VERSION))
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) .

# Spec: DIST-001, DIST-006
images: ## Build the image for all PLATFORMS in one manifest; PUSH=1 pushes it, LATEST=1 also tags latest
	docker buildx build --platform $(subst $(space),$(comma),$(strip $(PLATFORMS))) \
	  --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) $(if $(LATEST),-t $(IMAGE):latest) \
	  $(if $(PUSH),--push,--output type=cacheonly) .

## ---- Docs --------------------------------------------------------------

# Decision: ADR-0002 — docs toolchain isolated in a virtualenv, reinstalled
# only when docs/requirements.txt changes.
$(DOCS_VENV)/.installed: docs/requirements.txt
	$(PYTHON) -m venv $(DOCS_VENV)
	$(DOCS_VENV)/bin/pip install --quiet --disable-pip-version-check -r docs/requirements.txt
	@touch $@

docs: $(DOCS_VENV)/.installed ## Build the HTML documentation into site/ (strict)
	$(DOCS_VENV)/bin/zensical build --strict

docs-serve: $(DOCS_VENV)/.installed ## Live preview on http://localhost:8000
	$(DOCS_VENV)/bin/zensical serve

# print-VAR prints a variable, for scripts: `make -s print-IMAGE`.
print-%:
	@echo '$($*)'

clean: ## Remove build outputs and the docs toolchain
	rm -rf bin dist site $(DOCS_VENV)
