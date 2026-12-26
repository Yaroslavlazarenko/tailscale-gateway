#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.." || exit 1

if [ ! -f .env ]; then
  cp .env.example .env
  echo "Created .env from .env.example. Edit .env if needed."
fi

mkdir -p state

if [ ! -e /dev/net/tun ]; then
  echo "Warning: /dev/net/tun not found, starting in userspace mode..."
  docker compose -f docker-compose.yml -f docker-compose.userspace.yml up -d --build
else
  docker compose up -d --build
fi

echo ""
echo "Containers started:"
docker compose ps
echo ""
echo "If TS_AUTHKEY is not set, run: ./scripts/login.sh"
echo "Check status:                  ./scripts/status.sh"
