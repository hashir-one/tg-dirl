# AuroraPlay Dedicated Tier-1 App Stream Worker (`node-aurora-play`)

This branch builds solely the `./cmd/bot` streaming worker binary for **2 GB RAM / 2 vCPU** VPS nodes (`node3.hxdev.in`, and later `node4.hxdev.in`) serving **Tier-1 AuroraPlay Android app playback only**.

## Isolation & Telemetry
- `STREAM_APP_ONLY=true` rejects `/dl/`, `/meta/`, and non-`AuroraPlay/` `/stream/` requests with `403 Forbidden`.
- `GET /healthz` exposes `max_concurrent_streams` and `node_role: "stream_app"` so Main (`oracle.hxdev.in`) overflows seamlessly to Tier-2 (`Node 1` + `Node 2`) at `85%` capacity.

## Host Setup (`Ubuntu 24.04`, `2 GB RAM`)
1. Add `2 GB` swapfile (`/swapfile`, `chmod 600`) and set `vm.swappiness=10`.
2. Configure TLS proxy (`deploy/node3/Caddyfile.node3` with `flush_interval -1`).
3. Populate `/etc/tg-dirl/node3.env` from `deploy/node3/.env.node3.example` (`API_ID`, `API_HASH`, `LOG_CHANNEL`, `SECRET_KEY` + 10 node-dedicated bots).
4. Install `deploy/node3/tg-dirl-node3.service` (`GOMEMLIMIT=1450MiB`) and enable with `systemctl enable --now tg-dirl-node3`.

## Build Linux Binary
```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o tg-dirl ./cmd/bot
```
