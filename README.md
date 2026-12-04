# tg-dirl — High-Speed Telegram File-to-Direct-Link Bot (Go)

`tg-dirl` converts Telegram files (documents, videos, audio, voice notes, animations, photos — including **> 2 GB up to 4 GB** files sent by Telegram Premium users) into fast direct HTTP links with full **RFC 9110 `Range` (`206 Partial Content`)**, `HEAD`, `ETag`, HTML5 Web Player (`/watch`), Admin Control Panel (`/admin`), and multi-connection pause/resume support for **IDM**, **FDM**, **Aria2**, **VLC**, **MX Player**, `curl`, and browsers.

## Architecture & Key Features

- **Pure Go MTProto (`gotd/td`):** Streams directly via `1 MiB` (`1048576` byte) aligned `upload.getFile` calls — zero disk buffering and no 20 MB Bot API ceiling.
- **Dual-Tier Worker Pool (`<= 2 GB` vs `> 2 GB`):**
  - **`BOT_TOKEN` + optional `MULTI_TOKENS`:** Handles bot chat interactions, archives media in `LOG_CHANNEL`, and streams files `<= 2 GB`.
  - **`USER_SESSION_STRING(S)`:** MTProto user session worker(s) streaming files **`> 2 GB` up to `4 GB`** (set `USER_SESSION_ROUTING=all` to also let user sessions boost `< 2 GB` traffic).
- **Range-Bounded Parallel Prefetcher:** Each HTTP range request spawns a bounded sliding window (`STREAM_PREFETCH_CHUNKS`) strictly clamped to `[firstChunk, lastChunk]`.
- **HTML5 Video / Audio Player (`/watch/{token}/{filename}`):** Built-in responsive Plyr web player + 1-click `.m3u` playlist + deep links for VLC (Android/Desktop/iOS), MX Player, MX Pro, nPlayer, S Player, KM Player, and PotPlayer.
- **Live Admin Dashboard (`/admin`):**
  - Real-time bandwidth graph (`MiB/s` & `Mbps`), active streams by client IP, Go runtime memory stats, and chunk cache hit/miss telemetry.
  - Hot-editable settings form (takes effect immediately without restart, persists to `DATA_DIR/settings.json`, plus `.env` export for stateless Koyeb sync).
  - Worker pool monitor with live MTProto Ping RTT & cooldown reset, recent linked files table with download counters, and live structured log viewer.
- **Zero Database Required / Zero Force-Sub:** Stateless HMAC-SHA256 links stay valid across restarts when `SECRET_KEY` is configured or persisted in `DATA_DIR`.

---

## Quick Setup

### 1. Prerequisites
1. Create `API_ID` and `API_HASH` at [my.telegram.org](https://my.telegram.org).
2. Create a primary bot via `@BotFather` (`BOT_TOKEN`), plus optional extra worker bots (`MULTI_TOKENS`) for higher multi-connection throughput.
3. Create a private Telegram channel/supergroup (`LOG_CHANNEL`, e.g., `-1001234567890`) and promote `BOT_TOKEN` (and all `MULTI_TOKENS`) as **Administrators**.
4. *(For > 2 GB / 4 GB files)* Generate a portable user session string from a Telegram user account that is a member/admin of `LOG_CHANNEL`:
   ```bash
   API_ID=123456 API_HASH=your_hash go run ./cmd/bot login
   ```
   Copy the printed `USER_SESSION_STRING=...` into your `.env` or Koyeb environment variables.

> **Important (`AUTH_KEY_DUPLICATED`):** Never run the exact same `USER_SESSION_STRING` simultaneously on two live servers (e.g. Koyeb and Oracle VPS at the exact same time). Generate a separate session string if running another concurrent server.

### 2. Local / VPS Run
```bash
cp .env.example .env
# Edit .env with API_ID, API_HASH, BOT_TOKEN, LOG_CHANNEL, OWNER_IDS, SECRET_KEY, ADMIN_PASSWORD
go run ./cmd/bot
```

### 3. Deploy on Koyeb (Docker)
1. Connect your repository (or build the root `Dockerfile` on `amd64`/`arm64`).
2. Set the builder to **Dockerfile**.
3. Set Environment Variables in Koyeb:
   - Required: `API_ID`, `API_HASH`, `BOT_TOKEN`, `LOG_CHANNEL`
   - Recommended: `SECRET_KEY`, `ADMIN_USER`, `ADMIN_PASSWORD`, `OWNER_IDS`
   - Optional (> 2 GB): `USER_SESSION_STRING`
   - Optional tuning for Koyeb 512 MB Free/Starter instances: `TG_FILE_POOL_SIZE=4`, `STREAM_PREFETCH_CHUNKS=4`, `CHUNK_CACHE_MB=32`
   - Note: `PORT` and `KOYEB_PUBLIC_DOMAIN` are detected automatically if `BASE_URL` is omitted (`https://<your-app>.koyeb.app`).
4. Health check path: `GET /healthz` on port `8080` (or Koyeb's injected `PORT`).
5. Access `/admin` in your browser or send `/admin` to your bot as an owner for 1-click SSO!

> **Tip for Koyeb ephemeral containers:** Runtime edits in `/admin` apply immediately while running. Use **Export .env (Koyeb/VPS)** inside the Admin Settings tab to copy any updated values back into Koyeb's dashboard if you don't attach a persistent volume.

### 4. Distributed Worker Nodes (Multi-Koyeb / Offloading)
Scale `<= 2 GB` bandwidth across extra free Koyeb containers or VPS nodes without database sync:
1. Deploy extra container(s) from the same repo with:
   - **`BOT_MODE=worker`** (HTTP streaming + `/watch` only, disables Telegram update polling)
   - Exact **same `SECRET_KEY` and `LOG_CHANNEL`** as your main server
   - A **separate `BOT_TOKEN`** promoted to Admin in `LOG_CHANNEL`
2. On your main server (via Env Vars or live inside **`/admin` → Settings → Remote Worker Nodes**):
   - **`WORKER_NODES=https://worker1.koyeb.app,https://worker2.koyeb.app`**
   - **`WORKER_ROUTING_MODE=mirror`** (adds mirror links + FDM `.metalink`), **`split`** (keeps `HEAD`/probe local and distributes `Range` requests across workers + `.metalink`), or **`redirect`** (health-checked `307` least-loaded balancing across online workers; `> 2 GB` files automatically stay pinned on servers with `USER_SESSION_STRING`)
   - **`WORKER_INCLUDE_SELF=false`** (set `true` to include main server in redirect/split pool)
   - **Built-In Keep-Alive (`KEEPALIVE_ENABLED=true`):** Automatically enabled on `BOT_MODE=full` to ping your `WORKER_NODES` (`GET /` every `KEEPALIVE_INTERVAL_SEC=240`s) so Koyeb/Render free instances stay awake without UptimeRobot. View status or add extra `KEEPALIVE_URLS` live in `/admin` → **Workers / Settings**.
   - **Web OTP User Session Sign-In:** Use `/admin` → **Workers** (or click **`Open Admin`** next to any worker node) to sign a new `USER_SESSION_STRING` via Telegram OTP without SSH and attach it live for `> 2 GB` multi-node splitting.

### 5. Local Docker Compose
```bash
docker compose up -d --build
```

---

## Bot Commands
- `/start` / `/help` — Usage guide, supported formats, and max file size (`2 GB` or `4 GB`).
- `/ping` — Telegram MTProto latency and active worker count.
- `/link` or `/link <1..25>` — Reply to a media message in a chat to generate a single link or batch up to 25 consecutive media files.
- `/admin` *(Owner only via `OWNER_IDS`)* — Generates a 5-minute 1-click Admin Panel SSO login link.
- `/stats` *(Owner only)* — Uptime, active streams, total bytes streamed, and worker health.
- `/ban <user_id>` / `/unban <user_id>` *(Owner only)* — Ban or unban a user immediately.
- `/maintenance [on|off]` *(Owner only)* — Toggle maintenance mode for non-owners while active downloads keep streaming.
