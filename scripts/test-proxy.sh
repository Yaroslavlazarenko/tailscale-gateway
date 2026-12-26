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

BIND="${PROXY_BIND:-$(load_env_var PROXY_BIND)}"
BIND="${BIND:-127.0.0.1}"
if [ "$BIND" = "0.0.0.0" ] || [ "$BIND" = "::" ]; then
  BIND="127.0.0.1"
fi
SOCKS5_PORT="${SOCKS5_PORT:-$(load_env_var SOCKS5_PORT)}"
SOCKS5_PORT="${SOCKS5_PORT:-1080}"
HTTP_PORT="${HTTP_PORT:-$(load_env_var HTTP_PORT)}"
HTTP_PORT="${HTTP_PORT:-8080}"
PROXY_USER="${PROXY_USER:-$(load_env_var PROXY_USER)}"
PROXY_PASSWORD="${PROXY_PASSWORD:-$(load_env_var PROXY_PASSWORD)}"
TARGET_URL="${1:-https://ifconfig.me/ip}"

AUTH_ARGS=()
if [ -n "${PROXY_USER:-}" ] || [ -n "${PROXY_PASSWORD:-}" ]; then
  AUTH_ARGS=(--proxy-user "${PROXY_USER:-}:${PROXY_PASSWORD:-}")
fi

echo "Testing SOCKS5 (${BIND}:${SOCKS5_PORT}) -> ${TARGET_URL}:"
if [ "${#AUTH_ARGS[@]}" -gt 0 ]; then
  curl -fsS --socks5-hostname "${BIND}:${SOCKS5_PORT}" "${AUTH_ARGS[@]}" "${TARGET_URL}"
else
  curl -fsS --socks5-hostname "${BIND}:${SOCKS5_PORT}" "${TARGET_URL}"
fi
echo ""

echo "Testing HTTP/HTTPS (${BIND}:${HTTP_PORT}) -> ${TARGET_URL}:"
if [ "${#AUTH_ARGS[@]}" -gt 0 ]; then
  curl -fsS -x "http://${BIND}:${HTTP_PORT}" "${AUTH_ARGS[@]}" "${TARGET_URL}"
else
  curl -fsS -x "http://${BIND}:${HTTP_PORT}" "${TARGET_URL}"
fi
echo ""
