FROM golang:1.26.12-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY backend/ backend/
COPY internal/ internal/
RUN go build -tags ageui_agent -o /ageui-agent ./backend && go test -tags gridengine -c -o /backend.test ./backend

FROM debian:bookworm-slim
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    gridengine-master gridengine-exec gridengine-client procps \
    && rm -rf /var/lib/apt/lists/* && useradd -m tester
ENV SGE_ROOT=/var/lib/gridengine SGE_CELL=default
COPY --from=build /backend.test /ageui-agent /
COPY tests/gridengine/run.sh /run-gridengine
ENTRYPOINT ["timeout", "180", "bash", "/run-gridengine"]
