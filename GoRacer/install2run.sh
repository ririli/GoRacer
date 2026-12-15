#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
go install ./GoRacer/cmd/GoRacer
exec go run ./GoRacer/cmd/GoRacer "$@"
