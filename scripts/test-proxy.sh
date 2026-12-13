#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
source .env 2>/dev/null || true

BIND="${PROXY_BIND:-127.0.0.1}"
if [ "$BIND" = "0.0.0.0" ] || [ "$BIND" = "::" ]; then
  BIND="127.0.0.1"
fi
SOCKS5_PORT="${SOCKS5_PORT:-1080}"
HTTP_PORT="${HTTP_PORT:-8080}"
TARGET_URL="${1:-https://ifconfig.me/ip}"

AUTH_ARGS=()
if [ -n "${PROXY_USER:-}" ] || [ -n "${PROXY_PASSWORD:-}" ]; then
  AUTH_ARGS=(--proxy-user "${PROXY_USER:-}:${PROXY_PASSWORD:-}")
fi

echo "Testing SOCKS5 (${BIND}:${SOCKS5_PORT}) -> ${TARGET_URL}:"
curl -fsS --socks5-hostname "${BIND}:${SOCKS5_PORT}" "${AUTH_ARGS[@]}" "${TARGET_URL}"
echo ""

echo "Testing HTTP/HTTPS (${BIND}:${HTTP_PORT}) -> ${TARGET_URL}:"
curl -fsS -x "http://${BIND}:${HTTP_PORT}" "${AUTH_ARGS[@]}" "${TARGET_URL}"
echo ""
