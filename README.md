# Tailscale Gateway

[![CI](https://github.com/Yaroslavlazarenko/tailscale-gateway/actions/workflows/ci.yml/badge.svg)](https://github.com/Yaroslavlazarenko/tailscale-gateway/actions/workflows/ci.yml)
[![Release](https://img.shields.io/badge/version-1.0.0-0ea5e9)](https://github.com/Yaroslavlazarenko/tailscale-gateway/releases)
[![Go Version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?logo=docker&logoColor=white)](docker-compose.yml)

Run **Tailscale in Docker** with a lightweight, zero-dependency Go gateway sidecar that exposes your Tailnet across all common networking patterns:

1. **SOCKS5 and HTTP/HTTPS CONNECT proxies** (with optional username/password authentication) — for browsers, `curl`, scripts, services, and other containers.
2. **Remote Exit Node routing** — send all proxied, forwarded, and sidecar traffic out through a chosen Tailscale Exit Node.
3. **Self-hosted Exit Node / Subnet Router** — advertise this container itself as an Exit Node or subnet gateway for devices in your Tailnet.
4. **Sidecar mode (`network_mode: "service:tailscale"`)** — route 100% of another Docker container's network traffic through `tailscale0`.
5. **TCP Port Forwarding (`PORT_FORWARDS`)** — expose local TCP ports mapped directly to services inside your Tailnet (e.g., databases or internal APIs).

## Architecture

`tailscale-gateway-proxy` shares the network namespace of `tailscale-gateway-ts` (`network_mode: "service:tailscale"`), allowing it to bind host-mapped ports while dialing targets directly through `tailscale0` (kernel TUN mode) or falling back automatically to `tailscaled`'s internal SOCKS5 listener (`127.0.0.1:1055`) on hosts without `/dev/net/tun`.

```mermaid
flowchart LR
    Client["Host / LAN / Bridge Clients"]
    Sidecar["Sidecar Containers<br/>(network_mode: service:tailscale)"]

    subgraph Pod["Shared Network Namespace (tailscale-gateway-ts)"]
        direction LR
        subgraph GW["gateway (Go binary)"]
            SOCKS["SOCKS5 :1080<br/>(RFC 1928 / 1929)"]
            HTTP["HTTP / CONNECT :8080<br/>(Basic Auth)"]
            FWD["TCP Forwarders<br/>(PORT_FORWARDS)"]
            STAT["/health & /status :9090"]
            DIAL["Auto Dialer<br/>(TUN + MagicDNS / SOCKS5)"]
            SOCKS --> DIAL
            HTTP --> DIAL
            FWD --> DIAL
        end
        subgraph TS["tailscale (tailscaled)"]
            TUN["tailscale0 TUN<br/>+ MagicDNS 100.100.100.100:53"]
            USOCKS["Userspace SOCKS5<br/>127.0.0.1:1055"]
        end
        DIAL -- "direct-tun (default)" --> TUN
        DIAL -. "userspace fallback" .-> USOCKS
    end

    Tailnet["Tailnet Peers / Exit Nodes / Advertised Subnets"]

    Client --> SOCKS
    Client --> HTTP
    Client --> FWD
    Client --> STAT
    Sidecar --> TUN
    TUN --> Tailnet
    USOCKS --> Tailnet
```

## Project Structure

```text
tailscale-gateway/
├── cmd/gateway/main.go          # Go gateway entrypoint: SOCKS5, HTTP CONNECT, TCP forward, /health, /status
├── internal/
│   ├── auth/                    # Proxy auth (SOCKS5 RFC 1929 + HTTP Basic)
│   ├── dialer/                  # Auto routing: TUN (tailscale0) or userspace SOCKS5 + MagicDNS
│   ├── forward/                 # TCP port forwarding (PORT_FORWARDS)
│   ├── proxy/                   # SOCKS5 and HTTP/HTTPS CONNECT servers
│   └── stats/                   # Atomic traffic counters, /status and /health HTTP handlers
├── scripts/
│   ├── start.sh                 # Start stack (auto-selects TUN or userspace mode)
│   ├── stop.sh                  # Stop stack
│   ├── login.sh                 # Interactive `tailscale up` login
│   ├── status.sh                # Tailscale status, IPs, and gateway metrics
│   └── test-proxy.sh            # Verify SOCKS5 and HTTP proxies via curl
├── .github/workflows/ci.yml     # CI: gofmt, go vet, go test -race, shellcheck, compose & Docker build
├── Dockerfile                   # Multi-stage static Go build (alpine:3.22 runtime)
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
- Set `TS_AUTHKEY` (from the [Tailscale Admin Console](https://login.tailscale.com/admin/settings/keys)), or leave it empty and authenticate interactively via `./scripts/login.sh`.
- If exposing proxies beyond localhost (`PROXY_BIND=0.0.0.0`), always set `PROXY_USER` and `PROXY_PASSWORD`.

Start the stack:
```bash
chmod +x scripts/*.sh
./scripts/start.sh
```

If `TS_AUTHKEY` was left empty:
```bash
./scripts/login.sh
```

Check status and verify proxies:
```bash
./scripts/status.sh
./scripts/test-proxy.sh
```

## Usage Scenarios

### 1. Proxy Application Traffic via Tailscale (SOCKS5 / HTTP)

Default listen addresses on the host:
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
Publish the corresponding ports under `ports:` of the `tailscale` service in `docker-compose.yml` (or connect to `tailscale-gateway:15432` from containers on `tailscale-gateway-net`).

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

`./scripts/start.sh` automatically detects if `/dev/net/tun` is missing, or you can run it explicitly:
```bash
docker compose -f docker-compose.yml -f docker-compose.userspace.yml up -d --build
```
In this mode, `tailscaled` runs an internal SOCKS5 server on `127.0.0.1:1055`, and `gateway` automatically routes traffic through it (`ROUTING_MODE=socks5`).

## Environment Variables

### Tailscale Node (`.env` / `tailscale` service)

| Variable | Default | Description |
| :--- | :--- | :--- |
| `TS_AUTHKEY` | `""` | Tailscale auth key; leave empty to log in interactively via `./scripts/login.sh` |
| `TS_HOSTNAME` | `tailscale-gateway` | Node hostname displayed in your Tailscale Admin Console |
| `TS_USERSPACE` | `false` | Set `true` for userspace networking without `/dev/net/tun` (`true` in `docker-compose.userspace.yml`) |
| `TS_ACCEPT_DNS` | `true` | Accept MagicDNS and Tailnet DNS settings from the Tailscale control plane |
| `TS_ROUTES` | `""` | Comma-separated local CIDRs to advertise as a Subnet Router (e.g., `192.168.1.0/24`) |
| `TS_EXTRA_ARGS` | `""` | Extra flags passed to `tailscale up` (e.g., `--exit-node=...`, `--advertise-exit-node`, `--accept-routes`) |
| `TS_INTERNAL_SOCKS5` | `127.0.0.1:1055` | Internal `tailscaled` SOCKS5 listener (`TS_SOCKS5_SERVER` and `UPSTREAM_SOCKS5` in Compose) |
| `TS_INTERNAL_HTTP` | `127.0.0.1:1056` | Internal `tailscaled` outbound HTTP proxy listener (`TS_OUTBOUND_HTTP_PROXY_LISTEN` in Compose) |

### Host Port Bindings (`.env` / `docker-compose.yml`)

| Variable | Default | Description |
| :--- | :--- | :--- |
| `PROXY_BIND` | `127.0.0.1` | Host IP to bind SOCKS5 and HTTP proxy ports (set `PROXY_USER`/`PROXY_PASSWORD` if `0.0.0.0`) |
| `SOCKS5_PORT` | `1080` | Host port mapped to the gateway SOCKS5 server (`:1080`) |
| `HTTP_PORT` | `8080` | Host port mapped to the gateway HTTP/HTTPS proxy (`:8080`) |
| `STATUS_BIND` | `127.0.0.1` | Host IP to bind the status/health endpoint |
| `STATUS_PORT` | `9090` | Host port mapped to the gateway `/health` and `/status` server (`:9090`) |

### Gateway Service (`cmd/gateway/main.go` & `gateway` service)

| Variable | Default (Binary / Compose) | Description |
| :--- | :--- | :--- |
| `SOCKS5_LISTEN` | `0.0.0.0:1080` | SOCKS5 listen address inside the container (`disabled` or empty to disable) |
| `HTTP_LISTEN` | `0.0.0.0:8080` | HTTP/HTTPS CONNECT listen address inside the container (`disabled` or empty to disable) |
| `STATUS_LISTEN` | `127.0.0.1:9090` (`0.0.0.0:9090` in Compose) | Status/Health listen address (`disabled` or empty to disable) |
| `PROXY_USER` | `""` | Username for SOCKS5 (RFC 1929) and HTTP Basic proxy authentication |
| `PROXY_PASSWORD` | `""` | Password for proxy authentication (auth is enabled whenever `PROXY_USER` or `PROXY_PASSWORD` is set) |
| `ROUTING_MODE` | `auto` (`socks5` in userspace override) | `auto` (use `tailscale0` TUN if up, else `UPSTREAM_SOCKS5`), `direct`, or `socks5` |
| `TS_INTERFACE` | `tailscale0` | Kernel TUN interface checked by `auto` mode and `/health` |
| `UPSTREAM_SOCKS5` | `127.0.0.1:1055` | Upstream SOCKS5 address used in `socks5` / userspace mode |
| `TAILSCALE_DNS` | `100.100.100.100:53` | MagicDNS resolver address queried in direct/TUN mode |
| `MAGICDNS_ALL` | `false` | When `true`, also query `TAILSCALE_DNS` for public domains in TUN mode (not only `.ts.net` and short hostnames) |
| `PORT_FORWARDS` | `""` | Comma- or semicolon-separated TCP forwarding rules: `[bind_ip:]local_port->target_host:target_port` |
| `VERBOSE` | `true` | Log each proxied/forwarded connection and dial error |

## HTTP Endpoints (`/health` & `/status`)

The gateway exposes unauthenticated JSON endpoints on `STATUS_BIND:STATUS_PORT` (default `http://127.0.0.1:9090`), also used by the container `HEALTHCHECK` (`gateway --healthcheck`).

### `GET /health`

Lightweight liveness/mode check:
```json
{
  "routing_mode": "direct-tun",
  "status": "ok",
  "tailscale_tun": true
}
```

### `GET /status`

Detailed runtime configuration, active listeners, port forwarding rules, connection counters, and traffic totals:
```json
{
  "auth_enabled": false,
  "connections": {
    "forward_active": 0,
    "forward_total": 0,
    "http_active": 0,
    "http_total": 4,
    "socks5_active": 1,
    "socks5_total": 12
  },
  "listeners": {
    "http": "0.0.0.0:8080",
    "socks5": "0.0.0.0:1080",
    "status": "0.0.0.0:9090"
  },
  "port_forwards": [
    {
      "listen": "0.0.0.0:15432",
      "target": "100.64.0.10:5432"
    }
  ],
  "routing_mode": "direct-tun",
  "status": "ok",
  "tailscale_tun": true,
  "traffic": {
    "auth_failures": 0,
    "bytes_rx": 184320,
    "bytes_tx": 24576,
    "dial_errors": 0
  },
  "upstream_socks5": "127.0.0.1:1055",
  "uptime_seconds": 3600,
  "version": "1.0.0"
}
```

## Development & Testing

Run formatting, static analysis, and race-enabled unit tests:
```bash
gofmt -l .
go vet ./...
go test -race -v ./...
```

Validate scripts, Compose definitions, and the Docker image build:
```bash
bash -n scripts/*.sh
docker compose config --quiet
docker compose -f docker-compose.yml -f docker-compose.userspace.yml config --quiet
docker build -t tailscale-gateway:local .
```

## License

MIT — see [LICENSE](LICENSE).
