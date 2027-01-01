# Reuse the existing RAE checks at an immutable source revision.
.DEFAULT_GOAL := tools
SHELL := /bin/bash
.SHELLFLAGS := -e -o pipefail -c
GO ?= go
VALE ?= vale
TOOLS_BIN := $(CURDIR)/.tools/bin
export GOENV := off
export GOTOOLCHAIN := local
export GOWORK := off
export GOFLAGS := -mod=readonly
export PATH := $(TOOLS_BIN):$(PATH)
MODULE_DIRS = $(shell jq -er '.[].dir' .tools/verification-modules.json)
# Tooling packages can use PACKAGE=./implementations/tooling/go/cmd/releaseevidence.
TEST_MODULE = $(if $(filter ./implementations/tooling/go/% implementations/tooling/go/%,$(PACKAGE)),implementations/tooling/go,implementations/go)
TEST_PACKAGE = $(if $(filter implementations/tooling/go,$(TEST_MODULE)),./$(patsubst implementations/tooling/go/%,%,$(patsubst ./%,%,$(PACKAGE))),$(PACKAGE))

.PHONY: module-inventory fuzz-ci
module-inventory:
	mkdir -p .tools
	jq '.modules' implementations/architecture.json > .tools/verification-modules.json
	jq '.modules' implementations/architecture.json > .tools/osv-modules.json
	bash tools/check-module-inventory.sh "$(CURDIR)" .tools/verification-modules.json .tools/osv-modules.json > .tools/modules.json

.PHONY: tools check build lint format architecture wiring policy precommit test test-ci test-race-ci test-race-control-ci test-race-other-ci test-coverage-ci regression mutation design-acceptance docs

tools:
	bash tools/build-checks.sh

.PHONY: fixtures
fixtures:
	bash tools/fixtures.sh

build: module-inventory
	@for module in $(MODULE_DIRS); do mkdir -p ".tools/reports/$$module"; $(GO) -C "$$module" build ./... 2>&1 | tee ".tools/reports/$$module/build.txt"; done

lint: module-inventory
	@for module in $(MODULE_DIRS); do \
	  mkdir -p ".tools/reports/$$module"; \
	  $(GO) -C "$$module" mod tidy -diff 2>&1 | tee ".tools/reports/$$module/tidy.txt"; \
	  (cd "$$module" && "$(TOOLS_BIN)/golangci-lint" fmt --diff && "$(TOOLS_BIN)/golangci-lint" run ./...) 2>&1 | tee ".tools/reports/$$module/lint.txt"; \
	  $(GO) -C "$$module" vet ./... 2>&1 | tee ".tools/reports/$$module/vet.txt"; \
	  $(GO) -C "$$module" vet -vettool="$(TOOLS_BIN)/raesvet" ./... 2>&1 | tee ".tools/reports/$$module/raesvet.txt"; \
	done

format: module-inventory
	@for module in $(MODULE_DIRS); do (cd "$$module" && "$(TOOLS_BIN)/golangci-lint" fmt ./...); done

architecture:
	"$(TOOLS_BIN)/archcheck"

wiring:
	"$(TOOLS_BIN)/archcheck" -view

policy: architecture
	git diff --check
	jq -r '.files[] | "\(.sha256)  \(.destination_path)"' docs/source-manifest.json | sha256sum --check --strict

# Refuse product dependencies with a licence outside the permitted list.
.PHONY: licenses
licenses:
	$(GO) -C implementations/go mod download
	SYFT_GOLANG_LOCAL_MOD_CACHE_DIR="$$($(GO) env GOMODCACHE)" "$(TOOLS_BIN)/syft" scan dir:implementations/go \
	  --config implementations/tooling/release/syft.yaml --quiet --output cyclonedx-json=.tools/licenses.cdx.json
	"$(TOOLS_BIN)/grant" check --config implementations/tooling/release/grant.yaml .tools/licenses.cdx.json

docs:
	$(VALE) README.md AGENTS.md CONTRIBUTING.md THIRD_PARTY_NOTICES.md .gc/plan-rules.md docs/architecture.md docs/extraction.md \
	  docs/public/guides/*.md docs/public/api/*.md docs/explain/sdl/*.md docs/migration/*.md \
	  docs/explain/reference/go-release.md implementations/tooling/release/README.md docs/explain/reference/consumer-licenses.md docs/explain/reference/api-404-clause-evidence.md docs/decisions/issue-14-*.md \
	  docs/decisions/issue-15-*.md docs/decisions/issue-17-*.md docs/decisions/adrs/adr-125-*.md

check: module-inventory build lint policy docs
	@for module in $(MODULE_DIRS); do mkdir -p ".tools/reports/$$module"; $(GO) -C "$$module" mod verify 2>&1 | tee ".tools/reports/$$module/verify.txt"; done

precommit: policy
	"$(TOOLS_BIN)/gitleaks" git --staged --redact --no-banner

.tools/fixtures: tools/fixtures.sh
	bash tools/fixtures.sh

# Local test runs always name the relevant package and case.
test: | .tools/fixtures
	@test -n "$(PACKAGE)" -a -n "$(TEST)" || { echo 'Set PACKAGE and TEST for a targeted test run.' >&2; exit 2; }
	$(GO) -C '$(TEST_MODULE)' test -race -run '$(TEST)' '$(TEST_PACKAGE)'

# CI only: preserve race detection and the existing 90% statement floor.
test-ci: test-race-ci test-coverage-ci

test-race-ci: test-race-control-ci test-race-other-ci

test-race-control-ci: module-inventory
	@test "$$CI" = true || { echo 'Full tests run in CI only.' >&2; exit 2; }
	$(MAKE) .tools/fixtures
	mkdir -p .tools
	mkdir -p .tools/reports/implementations/go
	$(GO) -C implementations/go test -race -p 1 -timeout 75m ./runtime/control 2>&1 | tee .tools/reports/implementations/go/race-control.txt

test-race-other-ci: module-inventory
	@test "$$CI" = true || { echo 'Full tests run in CI only.' >&2; exit 2; }
	$(MAKE) .tools/fixtures
	mkdir -p .tools
	@for module in $(MODULE_DIRS); do \
	  packages=$$($(GO) -C "$$module" list ./... | sed '\|^github.com/OpenRAE/runtime/implementations/go/runtime/control$$|d'); \
	  mkdir -p ".tools/reports/$$module"; \
	  $(GO) -C "$$module" test -race -p 1 -timeout 55m $$packages 2>&1 | tee ".tools/reports/$$module/race-other.txt"; \
	done

test-coverage-ci: module-inventory
	@test "$$CI" = true || { echo 'Full tests run in CI only.' >&2; exit 2; }
	$(MAKE) .tools/fixtures
	@for module in $(MODULE_DIRS); do \
	  coverage="$(CURDIR)/.tools/coverage/$$module"; \
	  report="$(CURDIR)/.tools/cover.out"; \
	  if test "$$module" != implementations/go; then report="$(CURDIR)/.tools/tooling-cover.out"; fi; \
	  mkdir -p "$$coverage"; \
	  $(GO) -C "$$module" test -json -ldflags="-s -w" -p 1 -timeout 25m -covermode=atomic -coverpkg=./... ./... -args -test.gocoverdir="$$coverage" | tee "$$coverage/tests.json"; \
	  if test "$$module" = implementations/go; then bash tools/check-runtime-test-results.sh "$$coverage/tests.json"; fi; \
	  $(GO) -C "$$module" tool covdata textfmt -i="$$coverage" -o="$$report"; \
	  test "$$(wc -l < "$$report")" -gt 1; \
	  $(GO) -C "$$module" tool cover -func="$$report" | awk '/^total:/ { print; sub(/%/, "", $$3); found=1; if ($$3 < 90) exit 1 } END { if (!found) exit 1 }'; \
	done

regression: module-inventory
	@test -n "$(BASE)" || { echo 'Set BASE to the comparison commit.' >&2; exit 2; }
	@for module in $(MODULE_DIRS); do mkdir -p ".tools/reports/$$module"; (cd "$$module" && "$(TOOLS_BIN)/regressiontest" -base "$(BASE)") 2>&1 | tee ".tools/reports/$$module/regression.txt"; done

# Gremlins selects module-relative files; its child Git must use the same paths.
# Match SDL's bounded baseline settings; explicit mutant deadlines take precedence.
# Tooling has one main package; whole-module mode avoids package-name inference.
mutation: module-inventory
	@test "$$CI" = true || { echo 'Mutation runs are CI only.' >&2; exit 2; }
	@test -n "$(BASE)" || { echo 'Set BASE to the comparison commit.' >&2; exit 2; }
	$(GO) -C "$$(jq -er .Dir .tools/rae-module.json)" build -o "$(TOOLS_BIN)/gremlins" github.com/go-gremlins/gremlins/cmd/gremlins
	@for module in $(MODULE_DIRS); do \
	  mkdir -p ".tools/reports/$$module"; \
	  mutation_args=(); if [[ "$$module" == implementations/tooling/go ]]; then mutation_args=(--integration); fi; \
	  (cd "$$module" && ulimit -Sn "$$(ulimit -Hn)" && \
	    RAES_RELEASE_TEST_REPO_ROOT="$(CURDIR)" \
	    GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=diff.relative GIT_CONFIG_VALUE_0=true \
	    GOFLAGS='-mod=readonly -p=1 -timeout=30m' GOGC=10 \
	    "$(TOOLS_BIN)/gremlins" unleash "$${mutation_args[@]}" --workers 2 --config "$(CURDIR)/implementations/.gremlins.yaml" --diff "$(BASE)") \
	    2>&1 | tee ".tools/reports/$$module/mutation.txt"; \
	done

design-acceptance:
	@bash tools/design-acceptance.sh

# CI only: list each module and run its declared fuzz targets.
fuzz-ci: module-inventory
	@test "$$CI" = true || { echo 'Fuzz runs are CI only.' >&2; exit 2; }
	@for module in $(MODULE_DIRS); do \
	  mkdir -p ".tools/fuzz/$$module"; \
	  $(GO) -C "$$module" test -list '^Fuzz' ./... | tee ".tools/fuzz/$$module/targets.txt" | \
	    awk '/^Fuzz/ { targets[++n] = $$1 } /^ok/ { for (i = 1; i <= n; i++) print $$2, targets[i]; n = 0 }' | \
	    while read -r package target; do \
	      $(GO) -C "$$module" test -run '^$$' -fuzz "^$${target}\$$" -fuzztime 20s "$$package"; \
	    done; \
	done

# Open the dev to main pull request. The commit subjects supply the issue links that PR Body Policy requires.
.PHONY: devmain
devmain:
	@changes="$$(gh api 'repos/{owner}/{repo}/compare/main...dev' --jq '.commits[].commit.message | split("\n")[0] | "- " + .')"; \
	gh pr create --base main --head dev --title 'chore(main): promote dev' \
	  --body "$$(printf '## Change\n\nPromote dev to main:\n\n%s\n\n## Verification\n\nThe required checks run on this pull request.' "$$changes")"
