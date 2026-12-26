#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.." || exit 1
docker compose down
