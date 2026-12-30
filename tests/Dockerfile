ARG GO_IMAGE=golang:1.26.12-bookworm
FROM ${GO_IMAGE}
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    make git chromium fonts-liberation postgresql-15 python3 \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home tester && install -d -o tester -g tester /work
ENV PGBIN=/usr/lib/postgresql/15/bin AGEUI_TEST_CHROME=/usr/bin/chromium \
    AGEUI_TEST_CHROME_NO_SANDBOX=1 GOPATH=/home/tester/go
WORKDIR /work
USER tester
COPY --chown=tester:tester go.mod go.sum ./
RUN go mod download && go mod verify
COPY --chown=tester:tester Makefile ./
COPY --chown=tester:tester backend/ backend/
COPY --chown=tester:tester frontend/ frontend/
COPY --chown=tester:tester internal/ internal/
COPY --chown=tester:tester tests/ tests/
COPY --chown=tester:tester scripts/ scripts/
COPY --chown=tester:tester monitoring/ monitoring/
RUN make check-go && go build ./...
CMD ["make", "test", "vet", "test-integration", "test-postgres", "test-ui"]
