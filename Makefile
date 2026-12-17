GO ?= go
MIN_GO_VERSION := 1.26.12
GOVULNCHECK ?= $(GO) run golang.org/x/vuln/cmd/govulncheck@v1.11.0
CGO_ENABLED ?= 0
VERSION ?=

export AGEUI_BUILD_VERSION := $(VERSION)

.PHONY: all backend frontend check-go govulncheck security-test

all: backend frontend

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
backend frontend: govulncheck
endif

backend frontend: check-go
	@mkdir -p bin
	@version="$$AGEUI_BUILD_VERSION"; \
	case "$$version" in \
		*[!A-Za-z0-9._-]*) echo "VERSION may contain only letters, digits, dots, underscores and hyphens" >&2; exit 1 ;; \
	esac; \
	set --; \
	if [ -n "$$version" ]; then \
		set -- -ldflags "-X ageui/internal/buildinfo.Version=$$version"; \
	fi; \
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -mod=readonly "$$@" -o "bin/ageui-$@$${version:+-$$version}" "./$@"

PROMTOOL ?= promtool

.PHONY: monitoring-test
monitoring-test:
	$(PROMTOOL) check config monitoring/prometheus.yml
	$(PROMTOOL) test rules monitoring/ageui.test.yml
	python3 monitoring/check_dashboard.py "$(PROMTOOL)"
