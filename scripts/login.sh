#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.." || exit 1

echo "Starting interactive Tailscale login (pass extra flags as arguments, e.g. --exit-node=...):"
docker compose exec tailscale tailscale up "$@"
