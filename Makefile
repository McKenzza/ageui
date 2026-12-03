GO ?= go
CGO_ENABLED ?= 0

.PHONY: all backend frontend

all: backend frontend

backend:
	@mkdir -p bin
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -mod=readonly -o bin/ageui-backend ./backend

frontend:
	@mkdir -p bin
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -mod=readonly -o bin/ageui-frontend ./frontend
