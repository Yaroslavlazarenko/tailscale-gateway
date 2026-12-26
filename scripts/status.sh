#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.." || exit 1

load_env_var() {
  local key="$1" line val
  [ -f .env ] || return 0
  line=$(grep -E "^[[:space:]]*${key}=" .env | tail -n 1 || true)
  [ -n "$line" ] || return 0
  val="${line#*=}"
  val="${val#"${val%%[![:space:]]*}"}"
  val="${val%"${val##*[![:space:]]}"}"
  if [[ "$val" =~ ^\"(.*)\"$ ]] || [[ "$val" =~ ^\'(.*)\'$ ]]; then
    val="${BASH_REMATCH[1]}"
  fi
  printf '%s' "$val"
}

STATUS_PORT="${STATUS_PORT:-$(load_env_var STATUS_PORT)}"
STATUS_PORT="${STATUS_PORT:-9090}"
STATUS_BIND="${STATUS_BIND:-$(load_env_var STATUS_BIND)}"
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
  if command -v python3 >/dev/null 2>&1; then
    curl -fsS "http://${STATUS_BIND}:${STATUS_PORT}/status" | python3 -m json.tool || echo "Gateway status endpoint unreachable"
  else
    curl -fsS "http://${STATUS_BIND}:${STATUS_PORT}/status" || echo "Gateway status endpoint unreachable"
  fi
fi
