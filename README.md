# Tailscale Gateway (Docker)

Run **Tailscale in Docker** and route traffic through your Tailnet across all common setups:

1. **SOCKS5 and HTTP/HTTPS CONNECT proxies** (with optional username/password authentication) — for browsers, `curl`, scripts, services, and other containers.
2. **Remote Exit Node routing** — send all proxied (or sidecar) traffic out through a chosen Tailscale Exit Node.
3. **Self-hosted Exit Node / Subnet Router** — expose the container itself as an Exit Node or subnet gateway for devices in your Tailnet.
4. **Sidecar mode (`network_mode: "service:tailscale"`)** — route 100% of another Docker container's network traffic through `tailscale0`.
5. **TCP Port Forwarding (`PORT_FORWARDS`)** — expose local ports directly mapped to services inside your Tailnet (e.g., databases or internal APIs).

## Project Structure

```text
tailscale-gateway/
├── cmd/gateway/main.go          # Go gateway: SOCKS5, HTTP CONNECT, TCP forward, /health, /status
├── internal/
│   ├── auth/                    # Proxy auth (SOCKS5 RFC1929 + HTTP Basic)
│   ├── dialer/                  # Auto routing: TUN (tailscale0) or userspace SOCKS5 + MagicDNS
│   ├── forward/                 # TCP port forwarding (PORT_FORWARDS)
│   ├── proxy/                   # SOCKS5 and HTTP/HTTPS CONNECT servers
│   └── stats/                   # Traffic counters, /status and /health endpoints
├── scripts/
│   ├── start.sh                 # Start stack (auto-selects TUN or userspace mode)
│   ├── stop.sh                  # Stop stack
│   ├── login.sh                 # Interactive `tailscale up` login
│   ├── status.sh                # Tailscale status, IPs, and gateway metrics
│   └── test-proxy.sh            # Verify SOCKS5 and HTTP proxies via curl
├── Dockerfile                   # Multi-stage static Go build
├── docker-compose.yml           # Default configuration (kernel TUN mode)
├── docker-compose.userspace.yml # Override for hosts without /dev/net/tun
└── .env.example                 # Environment variables template
```

## Quick Start

```bash
git clone https://github.com/Yaroslavlazarenko/tailscale-gateway.git
cd tailscale-gateway
cp .env.example .env
```

Edit `.env`:
- Set `TS_AUTHKEY` (from the [Tailscale Admin Console](https://login.tailscale.com/admin/settings/keys)), or leave it empty and log in interactively via `./scripts/login.sh`.
- If binding proxies publicly (`PROXY_BIND=0.0.0.0`), always set `PROXY_USER` and `PROXY_PASSWORD`.

Start:
```bash
chmod +x scripts/*.sh
./scripts/start.sh
```

If `TS_AUTHKEY` was left empty:
```bash
./scripts/login.sh
```

Check status and test proxies:
```bash
./scripts/status.sh
./scripts/test-proxy.sh
```

## Usage Scenarios

### 1. Proxy Application Traffic via Tailscale (SOCKS5 / HTTP)

Default listen addresses:
- **SOCKS5**: `127.0.0.1:1080`
- **HTTP/HTTPS**: `127.0.0.1:8080`
- **Status/Health**: `127.0.0.1:9090` (`/health`, `/status`)

Examples:
```bash
# SOCKS5 (resolves MagicDNS hostnames on the proxy side)
curl --socks5-hostname 127.0.0.1:1080 https://ifconfig.me/ip

# HTTP proxy with authentication
curl -x http://user:pass@127.0.0.1:8080 https://ifconfig.me/ip

# Environment variables for CLI / Python / Node.js
export HTTP_PROXY=http://127.0.0.1:8080
export HTTPS_PROXY=http://127.0.0.1:8080
export ALL_PROXY=socks5h://127.0.0.1:1080
```

### 2. Route Outbound Traffic Through a Remote Exit Node

Set your Exit Node IP or hostname in `.env`:
```env
TS_EXTRA_ARGS=--exit-node=100.x.y.z --exit-node-allow-lan-access=true
```
All traffic through SOCKS5, HTTP proxy, `PORT_FORWARDS`, and sidecar containers will exit through that node.

> To also resolve public domains via Tailscale DNS (`100.100.100.100:53`), set `TS_ACCEPT_DNS=true` and `MAGICDNS_ALL=true`.

### 3. Forward TCP Ports to Tailnet Services (`PORT_FORWARDS`)

Expose a Tailnet service as a plain local TCP port (no proxy support needed in the client):
```env
PORT_FORWARDS=15432->100.64.0.10:5432,18080->my-service.tail123.ts.net:80
```
Publish the corresponding ports under `ports:` of the `tailscale` service in `docker-compose.yml` (or connect to `tailscale:15432` from containers on `tailscale-gateway-net`).

### 4. Route Another Docker Container Through Tailscale

Option A — shared network stack (`network_mode: "service:tailscale"`):
```yaml
services:
  my-app:
    image: curlimages/curl:latest
    network_mode: "service:tailscale"
    depends_on:
      - tailscale
```

Option B — connect over the `tailscale-gateway-net` bridge network:
```yaml
services:
  my-app:
    image: my-app:latest
    environment:
      HTTP_PROXY: http://tailscale-gateway:8080
      HTTPS_PROXY: http://tailscale-gateway:8080
      ALL_PROXY: socks5h://tailscale-gateway:1080
    networks:
      - tailscale-gateway-net

networks:
  tailscale-gateway-net:
    external: true
```

### 5. Run as an Exit Node or Subnet Router

In `.env`:
```env
# As an Exit Node
TS_EXTRA_ARGS=--advertise-exit-node

# As a Subnet Router (expose local LAN to your Tailnet)
TS_ROUTES=192.168.1.0/24
```
Approve the advertised Exit Node or subnet routes in the Tailscale Admin Console.

## Userspace Mode (Hosts Without `/dev/net/tun`)

`./scripts/start.sh` automatically detects if `/dev/net/tun` is missing, or you can run it manually:
```bash
docker compose -f docker-compose.yml -f docker-compose.userspace.yml up -d --build
```
In this mode, `tailscaled` runs an internal SOCKS5 server on `127.0.0.1:1055`, and `gateway` automatically routes traffic through it.
