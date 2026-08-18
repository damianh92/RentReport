#!/usr/bin/env bash
# Build and run the add-on outside Home Assistant.
#
# Reads rentreport/src/options.json, keeps its state in rentreport/src/devdata
# and serves the panel on http://127.0.0.1:8099.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
src="$root/rentreport/src"

if [[ ! -f "$src/options.json" ]]; then
  echo "Missing $src/options.json — copy options.example.json and fill it in." >&2
  exit 1
fi

mkdir -p "$src/devdata"
cd "$src"

go build -o ./rentreport ./cmd/rentreport

RENTREPORT_OPTIONS="$src/options.json" \
RENTREPORT_ADDR="${RENTREPORT_ADDR:-127.0.0.1:8099}" \
RENTREPORT_DATA="$src/devdata" \
  exec ./rentreport
