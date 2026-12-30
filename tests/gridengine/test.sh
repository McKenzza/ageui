#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
compose=(docker compose -p "ageui-gridengine-$$" -f tests/docker-compose.yml --profile gridengine)
"${compose[@]}" build qmaster
trap '"${compose[@]}" down' EXIT
"${compose[@]}" up --no-build --exit-code-from qmaster qmaster execd-01 execd-02
