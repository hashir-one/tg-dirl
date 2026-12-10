# tg-dirl — High-Speed Telegram File-to-Direct-Link Bot (Go)

![CI](https://github.com/hashir-one/TG-DIRL/actions/workflows/ci-test.yml/badge.svg)

`tg-dirl` converts Telegram files (documents, videos, audio, voice notes, animations, photos — **0 to 4 GB**) into fast direct HTTP links with full **RFC 9110 `Range` (`206 Partial Content`)**, `HEAD`, `ETag`, HTML5 Web Player (`/watch`), Admin Control Panel (`/admin`), and multi-connection pause/resume support for **IDM**, **FDM**, **Aria2**, **VLC**, **MX Player**, `curl`, and browsers.

## Architecture & Key Features

- **Pure Go MTProto (`gotd/td`):** Streams directly via `1 MiB` (`1048576` byte) aligned `upload.getFile` calls — zero disk buffering and **full 0–4 GB bot streaming** without needing personal user sessions.
- **Unified Multi-Bot Pool (`BOT_TOKEN` + `MULTI_TOKENS`):**
  - Every healthy bot token added as an Admin in your Broadcast **Channel** (`LOG_CHANNEL`) participates equally for **all file sizes up to 4 GB**, spreading FDM/IDM range threads across independent Telegram bot buckets to maximize speed and prevent `FLOOD_WAIT`.
- **Range-Bounded Parallel Prefetcher & Flood Pacing:** Each HTTP range request spawns a bounded sliding window (`STREAM_PREFETCH_CHUNKS`) strictly clamped to `[firstChunk, lastChunk]`, with per-worker flood pacing.
- **HTML5 Video / Audio Player (`/watch/{token}/{filename}`):** Built-in responsive Plyr web player + 1-click `.m3u` playlist + deep links for VLC, MX Player, MX Pro, nPlayer, S Player, KM Player, and PotPlayer.
- **Optional Shared PostgreSQL (`DATABASE_URL`):** Lightweight `pgxpool` integration (or local JSON fallback when unset) persists node settings, bot user directory, bans, `/filestats` transfer stats, `/broadcast`, and cluster download counts across ephemeral Koyeb restarts — with **zero DB calls on chunk streaming**.
- **Live Admin Dashboard (`/admin`):** Real-time bandwidth graph (`MiB/s` & `Mbps`), active streams by IP, Go runtime metrics, PostgreSQL status, hot-editable settings, worker pings & cooldown resets, Built-In Keep-Alive monitor, and live log viewer.

---

## Quick Setup

### 1. Prerequisites
1. Create `API_ID` and `API_HASH` at [my.telegram.org](https://my.telegram.org).
2. Create a primary bot via `@BotFather` (`BOT_TOKEN`), plus extra worker bots (`MULTI_TOKENS`, comma-separated) for multi-bot parallel speed.
3. Create a private Telegram **Broadcast Channel** (`LOG_CHANNEL`, e.g. `-1006006405126` — use a Channel, not a Supergroup, so every bot reads forwarded messages directly) and promote `BOT_TOKEN` and all `MULTI_TOKENS` bots as **Administrators**.

### 2. Local / VPS Run
```bash
cp .env.example .env
# Edit .env with API_ID, API_HASH, BOT_TOKEN, LOG_CHANNEL, OWNER_IDS, SECRET_KEY, optional MULTI_TOKENS & DATABASE_URL
go run ./cmd/bot
```

### 3. Deploy Worker Nodes on Koyeb (Docker)
Scale 0–4 GB download throughput across multiple free Koyeb containers + your main VPS:
1. Deploy extra container(s) from the root `Dockerfile` with:
   - **`BOT_MODE=worker`** (HTTP streaming + `/watch` only, disables Telegram polling)
   - Exact **same `SECRET_KEY` and `LOG_CHANNEL`** as your main server
   - **Distinct `BOT_TOKEN`** (and optional distinct `MULTI_TOKENS`) promoted to Admin in `LOG_CHANNEL`
   - Optional **`DATABASE_URL=postgres://tgdirl:<pass>@<vps-host>:5432/tgdirl?sslmode=require`** + distinct `NODE_ID` (e.g. `files.hxdev.in`) so settings & download stats sync to your VPS PostgreSQL over TLS.
   - Recommended Koyeb 512 MB tuning: `TG_FILE_POOL_SIZE=4`, `STREAM_PREFETCH_CHUNKS=2`, `MAX_INFLIGHT_CHUNKS_PER_WORKER=10`, `CHUNK_CACHE_MB=16`.
2. On your main server (`BOT_MODE=full`), set **`WORKER_NODES`** and **`WORKER_ROUTING_MODE=split`** (or `redirect` / `mirror`). Built-In Keep-Alive (`KEEPALIVE_ENABLED=true`, `KEEPALIVE_INTERVAL_SEC=240`) automatically keeps remote Koyeb workers awake.

### 4. Local Docker Compose
```bash
docker compose up -d --build
```

---

## Bot Commands
- `/start` / `/help` — Usage guide, supported formats, and max file size (`4 GB`).
- `/ping` — Telegram MTProto latency and active worker count.
- `/filestats` — Today, Yesterday, Last 7 Days, and All-Time file/transfer statistics.
- `/link` or `/link <1..25>` — Reply to a media message in a chat to generate a single link or batch up to 25 consecutive media files.
- `/admin` *(Owner only via `OWNER_IDS`)* — Generates a 5-minute 1-click Admin Panel SSO login link.
- `/stats` *(Owner only)* — Uptime, active streams, total streamed bytes, user counts, and worker health.
- `/ban <user_id>` / `/unban <user_id>` *(Owner only)* — Ban or unban a user immediately.
- `/maintenance [on|off]` *(Owner only)* — Toggle maintenance mode for non-owners while active downloads keep streaming.
- `/broadcast` *(Owner only, requires `DATABASE_URL`)* — Reply to any message to broadcast it cleanly to active bot users.
