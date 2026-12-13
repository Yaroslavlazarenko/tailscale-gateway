#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source .env 2>/dev/null || true

STATUS_PORT="${STATUS_PORT:-9090}"
STATUS_BIND="${STATUS_BIND:-127.0.0.1}"
if [ "$STATUS_BIND" = "0.0.0.0" ] || [ "$STATUS_BIND" = "::" ]; then
  STATUS_BIND="127.0.0.1"
fi

echo "=== Docker Compose ==="
docker compose ps

echo ""
echo "=== Tailscale IPv4 / IPv6 ==="
docker compose exec -T tailscale tailscale ip || true

echo ""
echo "=== Tailscale Status ==="
docker compose exec -T tailscale tailscale status || true

echo ""
echo "=== Gateway Metrics ==="
if command -v curl >/dev/null 2>&1; then
  curl -fsS "http://${STATUS_BIND}:${STATUS_PORT}/status" | python3 -m json.tool 2>/dev/null || \
    curl -fsS "http://${STATUS_BIND}:${STATUS_PORT}/status" || echo "Gateway status endpoint unreachable"
fi
