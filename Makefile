GO ?= go
CGO_ENABLED ?= 0
VERSION ?=

export AGEUI_BUILD_VERSION := $(VERSION)

.PHONY: all backend frontend

all: backend frontend

backend frontend:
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
