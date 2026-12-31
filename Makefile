GO ?= go
MIN_GO_VERSION := 1.26.12
GOVULNCHECK ?= $(GO) run golang.org/x/vuln/cmd/govulncheck@v1.11.0
CGO_ENABLED ?= 0
VERSION ?=

export AGEUI_BUILD_VERSION := $(VERSION)

.PHONY: all backend frontend agent check-go govulncheck security-test

all: backend frontend agent

check-go:
	@version="$$($(GO) env GOVERSION)" || exit 1; \
	if ! echo "$$version" | awk -F. -v minimum="$(MIN_GO_VERSION)" '\
		/^go[0-9]+[.][0-9]+[.][0-9]+$$/ { \
			sub(/^go/, "", $$1); split(minimum, required, /[.]/); \
			for (i = 1; i <= 3; i++) { \
				if ($$i + 0 > required[i] + 0) exit 0; \
				if ($$i + 0 < required[i] + 0) exit 1; \
			} \
			exit 0; \
		} { exit 1 }'; then \
		echo "Go $(MIN_GO_VERSION) or newer (stable) required, found $$version" >&2; exit 1; \
	fi; \
	echo "Using $$version"

security-test: check-go
	$(GO) vet ./...
	$(GO) test -race -count=1 ./...
	$(GO) test -count=1 -tags=integration ./tests

# Ensure govulncheck resolves the same Go toolchain and build tags as the binaries.
govulncheck: check-go
	@root="$$($(GO) env GOROOT)" || exit 1; \
	PATH="$$root/bin:$$PATH" CGO_ENABLED=$(CGO_ENABLED) $(GOVULNCHECK) ./...

ifneq ($(strip $(VERSION)),)
backend frontend agent: govulncheck
endif

backend frontend agent: check-go
	@mkdir -p bin
	@version="$$AGEUI_BUILD_VERSION"; \
	case "$$version" in \
		*[!A-Za-z0-9._-]*) echo "VERSION may contain only letters, digits, dots, underscores and hyphens" >&2; exit 1 ;; \
	esac; \
	set --; \
	if [ -n "$$version" ]; then \
		set -- -ldflags "-X ageui/internal/buildinfo.Version=$$version"; \
	fi; \
	package="./$@"; if [ "$@" = agent ]; then package=./backend; set -- "$$@" -tags ageui_agent; fi; \
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -mod=readonly "$$@" -o "bin/ageui-$@$${version:+-$$version}" "$$package"

PROMTOOL ?= promtool

.PHONY: monitoring-test
monitoring-test:
	$(PROMTOOL) check config monitoring/prometheus.yml
	$(PROMTOOL) test rules monitoring/ageui.test.yml
	python3 monitoring/check_dashboard.py "$(PROMTOOL)"

# Local development helpers. Keep CI targets and ordinary builds independent.
.PHONY: test test-ui test-rbac test-postgres check screenshot release-check
export GO RUN VIEW LOCALE SIZE OUT PGBIN
export VERBOSE CHECKS
TEST_FLAGS = $(if $(filter 1,$(AGEUI_CHECK_LOG)),-v)

.PHONY: check-summary vet diff-check
check-summary:
	@python3 scripts/check_summary.py

test: check-go
	$(GO) test $(TEST_FLAGS) -count=1 ./...

test-rbac: check-go
	$(GO) test $(TEST_FLAGS) -count=1 -run 'Test(Audit|AdminActions|AdminUsers|AppRoles|GridRole|Permission|BuiltinPermissions|ProfilePermissions)' ./backend

test-postgres: check-go
	@bash scripts/test-postgres.sh

test-ui: check-go
	@bash scripts/browser.sh test

screenshot:
	@bash scripts/browser.sh screenshot

check: test vet diff-check

vet: check-go
	$(GO) vet ./...

diff-check:
	git diff --check
	git diff --cached --check

release-check: security-test govulncheck
	git diff --check
	git diff --cached --check
	@test -s frontend/static/changelog.html
	@echo "Local checks passed. Verify the release notes, target commit and versioned binaries separately."

.PHONY: test-changed test-selection docs-check locales-check test-integration
export BASE PLAN
test-changed:
	@python3 scripts/test_changed.py

test-selection:
	@python3 scripts/test_selection.py

docs-check:
	@python3 -B scripts/test_check_docs.py
	@python3 scripts/check_docs.py

locales-check: check-go
	$(GO) test $(TEST_FLAGS) -count=1 -run '^TestLocalesMatchEnglishKeysAndPlaceholders$$' ./frontend

.PHONY: test-gridengine
test-gridengine:
	@bash tests/gridengine/test.sh

test-integration: check-go
	$(GO) test $(TEST_FLAGS) -count=1 -tags=integration ./tests

.PHONY: agent-context handoff
agent-context handoff:
	@python3 scripts/agent_context.py $@

.PHONY: test-deployment test-kind
test-deployment: check-go
	@bash tests/deployment/test.sh compose

test-kind: check-go
	@bash tests/deployment/test.sh kind
