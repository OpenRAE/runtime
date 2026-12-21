# Reuse the existing RAE checks at an immutable source revision.
GO ?= go
VALE ?= vale
TOOLS_BIN := $(CURDIR)/.tools/bin
export GOENV := off
export GOTOOLCHAIN := local
export GOWORK := off
export GOFLAGS := -mod=readonly

.PHONY: tools check build lint format architecture wiring policy precommit test test-ci test-race-ci test-race-control-ci test-race-other-ci test-coverage-ci regression mutation design-acceptance docs

tools:
	bash tools/build-checks.sh

.PHONY: fixtures
fixtures:
	bash tools/fixtures.sh

build:
	$(GO) -C implementations/go build ./...

lint:
	cd implementations/go && "$(TOOLS_BIN)/golangci-lint" run ./...
	$(GO) -C implementations/go vet -vettool="$(TOOLS_BIN)/raesvet" ./...

format:
	cd implementations/go && "$(TOOLS_BIN)/golangci-lint" fmt ./...

architecture:
	"$(TOOLS_BIN)/archcheck"

wiring:
	"$(TOOLS_BIN)/archcheck" -view

policy: architecture
	git diff --check
	jq -r '.files[] | "\(.sha256)  \(.destination_path)"' docs/source-manifest.json | sha256sum --check --strict

docs:
	$(VALE) README.md AGENTS.md CONTRIBUTING.md THIRD_PARTY_NOTICES.md .gc/plan-rules.md docs/architecture.md docs/extraction.md \
	  docs/public/guides/*.md docs/public/api/*.md docs/explain/sdl/*.md docs/migration/*.md

check: build lint policy docs
	$(GO) -C implementations/go mod tidy -diff
	$(GO) -C implementations/go mod verify

precommit: policy
	"$(TOOLS_BIN)/gitleaks" git --staged --redact --no-banner

.tools/fixtures: tools/fixtures.sh
	bash tools/fixtures.sh

# Local test runs always name the relevant package and case.
test: | .tools/fixtures
	@test -n "$(PACKAGE)" -a -n "$(TEST)" || { echo 'Set PACKAGE and TEST for a targeted test run.' >&2; exit 2; }
	$(GO) -C implementations/go test -race -run '$(TEST)' '$(PACKAGE)'

# CI only: preserve race detection and the existing 90% statement floor.
test-ci: test-race-ci test-coverage-ci

test-race-ci: test-race-control-ci test-race-other-ci

test-race-control-ci:
	@test "$$CI" = true || { echo 'Full tests run in CI only.' >&2; exit 2; }
	$(MAKE) .tools/fixtures
	mkdir -p .tools
	$(GO) -C implementations/go test -race -ldflags="-s -w" -p 1 -run '^(TestAssignedTrialPublicRoundTripKeepsTheOriginalAttempt|TestTemporalOperationProcessLoss)$$' ./runtime/control
	$(GO) -C implementations/go test -race -ldflags="-s -w" -p 1 -timeout 75m ./runtime/control

test-race-other-ci:
	@test "$$CI" = true || { echo 'Full tests run in CI only.' >&2; exit 2; }
	$(MAKE) .tools/fixtures
	mkdir -p .tools
	$(GO) -C implementations/go test -race -ldflags="-s -w" -p 1 -run '^TestTemporalSuccessfulWarningIsValueFreeInStatusAndReports$$' ./runtime/conformance
	$(GO) -C implementations/go test -race -ldflags="-s -w" -p 1 -timeout 55m $$(cd implementations/go && $(GO) list ./... | sed '\|/runtime/control$$|d')

test-coverage-ci:
	@test "$$CI" = true || { echo 'Full tests run in CI only.' >&2; exit 2; }
	$(MAKE) .tools/fixtures
	mkdir -p .tools/coverage
	$(GO) -C implementations/go test -ldflags="-s -w" -p 1 -timeout 25m -covermode=atomic -coverpkg=./... ./... -args -test.gocoverdir="$(CURDIR)/.tools/coverage"
	$(GO) -C implementations/go tool covdata textfmt -i="$(CURDIR)/.tools/coverage" -o="$(CURDIR)/.tools/cover.out"
	@if test "$$(wc -l < .tools/cover.out)" -gt 1; then \
	  $(GO) -C implementations/go tool cover -func="$(CURDIR)/.tools/cover.out" | awk '/^total:/ { print; sub(/%/, "", $$3); found=1; if ($$3 < 90) exit 1 } END { if (!found) exit 1 }'; \
	else echo 'Missing runtime coverage.' >&2; exit 1; fi

regression:
	@test -n "$(BASE)" || { echo 'Set BASE to the comparison commit.' >&2; exit 2; }
	cd implementations/go && "$(TOOLS_BIN)/regressiontest" -base "$(BASE)"

mutation:
	@test "$$CI" = true || { echo 'Mutation runs are CI only.' >&2; exit 2; }
	@test -n "$(BASE)" || { echo 'Set BASE to the comparison commit.' >&2; exit 2; }
	$(GO) -C "$$(jq -er .Dir .tools/rae-module.json)" build -o "$(TOOLS_BIN)/gremlins" github.com/go-gremlins/gremlins/cmd/gremlins
	cd implementations/go && "$(TOOLS_BIN)/gremlins" unleash --workers 2 --config ../.gremlins.yaml --diff "$(BASE)"

design-acceptance:
	@bash tools/design-acceptance.sh
