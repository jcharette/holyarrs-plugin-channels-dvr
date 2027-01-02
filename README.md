# Channels DVR Plugin for HolyArrs

Connects [HolyArrs](https://github.com/HolyArrs/holyarrs) to a Channels DVR server as a single zero-dependency Go plugin (`CGO_ENABLED=0`), treating Live TV and DVR broadcasts as a first-class input source alongside Torrents and Usenet.

## Features

- **Live TV Dashboard & Quick Actions:**
  - Adds a **Live TV → Channels DVR** sidebar page with **Schedule**, **Passes**, **Recordings**, **Opportunities**, **Requests**, and **Search Guide** tabs.
  - Excludes configurable virtual/loopback lineups (such as `M3U-Tunarr` / `VIRTUAL`) by default, resolving channel numbers through Channels DVR's `/devices` API (matching `DeviceID`, `FriendlyName`, guide source, and XMLTV headers) so Gracenote/TMS airings from FAST or TVE lineups can be filtered cleanly, separates FAST-only airings from direct broadcasts, and displays clear source badges.
  - Publishes a **Home widget** showing upcoming scheduled recordings, active passes, and requests airing soon.
  - Adds a **Title page card** (`REC` / `AIRING` / `UPGRADE` badges) and a **More → Record via Channels DVR** action on movie, show, and episode pages with explicit disambiguation for multi-match titles.
- **Whole-Library Scanner & Opportunities:**
  - Streams each non-excluded Channels DVR lineup guide within `scan_window_hours` (default `48h`) and matches upcoming broadcasts against your HolyArrs movie and TV library every 4 hours (or on demand via **Scan Now**).
  - Follows HolyArrs's **Keep up to date** settings and skips unmonitored movies, look-only versions, shows, seasons, and episodes (including per-slot overrides).
  - Groups matches into 3 tiers (missing titles/episodes, non-FAST quality upgrades, and FAST-only options) with filters and 1-click **Record** / **Dismiss** actions.
  - Supports guarded auto-recording (`auto_record_mode`: `off`, `missing`, `missing_and_upgrades`) capped by `auto_record_max_per_scan` and `auto_record_max_pending`. Opportunities and guarded auto-record skip already-started/mid-airing broadcasts so partial episodes/movies are never auto-scheduled (Title pages and **Search Guide** still show live airings for manual recording). Cancelled auto jobs are suppressed from re-scheduling.
  - Tracked upgrade recordings re-verify quality, protection, and non-FAST source status before replacing an existing copy on auto-import.
- **HolyArrs Requests Fulfillment:**
  - Matches open movie and show requests (`asked` and `approved`) against upcoming Channels DVR airings, respecting requested seasons, episodes, future-only flags, and already-owned episodes.
  - Reacts to `request.*` events over stdin for near-instant refreshes.
  - Provides 1-click **Approve & Record** for pending requests via HolyArrs' iframe bridge, running with the signed-in approver's identity in History.
  - Supports guarded automation (`auto_record_requests`: `off`, `on_approve`, `fallback_after_delay` with `request_fallback_delay_min`). Standard requests whose Quality Rules target 4K later remain auto-eligible; dedicated separate-copy 4K requests (`four_k: true`) stay manual-only.
- **Post-Comskip Auto-Import & Native Quality Rules:**
  - Watches finished Channels DVR recordings, skips Sports, waits for Comskip (with `comskip_timeout_min` fallback), and non-destructively hardlinks/copies matching missing movie/TV slots via `POST /api/v1/manual-import` (`mode: "copy"`). Recording checks are cached per recording with per-pass title deduplication and skipped in the background when `auto_import_enabled` is off to stay well under HolyArrs API rate limits.
  - Unmatched or ambiguous recordings appear in the **Recordings** inbox with an inline Library title picker.
  - Declares custom download type `channels-dvr` with `sources.releases` (Torznab XML feed of upcoming airings within `dvr_window_hours`) and `sources.downloader` (`queued` while waiting to air → `downloading` during recording/Comskip → `finished` with verified `ContentPath`).
- **Comskip Controls, Chapter Export & Post-Import Webhook:**
  - Inline Comskip drawer on recordings to **Re-run Comskip**, preview/copy **`.edl`** cut lists, and preview/copy FFmpeg **`;FFMETADATA1`** chapter files (pure Go — no `ffmpeg` or shell required inside HolyArrs' sandbox).
  - Optional best-effort `post_import_webhook_url` sends a JSON payload containing paths, commercial timestamps, `.edl`, and `;FFMETADATA1` metadata after import (never fails an import).
- **Watch-Status Sync & Guarded DVR Cleanup:**
  - Optionally syncs movie watch status from HolyArrs (`GET /api/v1/library/watched-by-anyone`) to Channels DVR (`sync_watched_to_dvr`). Watch history is title-level, so auto watch sync applies to movies only.
  - Optionally moves verified-imported recordings to Channels DVR Trash after `auto_cleanup_after_days` (`auto_cleanup_mode`: `off`, `imported`, `imported_and_watched`). Always re-verifies the Library copy exists, skips **Favorited** recordings, and never empties Trash.
  - Manual **Mark Watched / Unwatched** and 2-click confirm **Remove from DVR** controls on the **Recordings** tab.

## Installation & Setup

> **Note:** Once accepted into the signed `HolyArrs-Plugins` catalog, install directly from **Add-ons → Plugins**. In the meantime, install it using HolyArrs **Developer mode** — it still runs inside HolyArrs' full sandbox (approved permissions, folders, and allowed hosts).

### Prerequisites

- **HolyArrs `1.4.26` or newer** running on Linux (Docker/Podman or native Linux on `amd64`, `arm64`, or `armv7`). Windows and macOS installs cannot run HolyArrs plugins.
- **Owner access** in HolyArrs (only the server owner can manage plugins).
- **A Channels DVR server** reachable over HTTP(S) by **hostname** (for example `channels-dvr:8089` or `channels.home.arpa:8089`). HolyArrs' network sandbox blocks raw IP addresses and `localhost`.

### Step 1: Get the plugin files

#### Option A (Recommended): Download a prebuilt release

Download the archive for your server's architecture (`linux-amd64`, `linux-arm64`, or `linux-arm-v7`) from [GitHub Releases](https://github.com/jcharette/holyarrs-plugin-channels-dvr/releases/tag/1.0.7) and verify its checksum:

```bash
# Pick your platform: linux-amd64, linux-arm64, or linux-arm-v7
PLATFORM="linux-amd64"
VERSION="1.0.7"
CONFIG_DIR="/path/to/holyarrs/config"   # inside Docker this is /config

curl -fsSLO "https://github.com/jcharette/holyarrs-plugin-channels-dvr/releases/download/${VERSION}/channels-dvr-${VERSION}-${PLATFORM}.tar.gz"
curl -fsSLO "https://github.com/jcharette/holyarrs-plugin-channels-dvr/releases/download/${VERSION}/SHA256SUMS.txt"
sha256sum --ignore-missing -c SHA256SUMS.txt

mkdir -p "${CONFIG_DIR}/plugins/_dev/channels-dvr"
tar -xzf "channels-dvr-${VERSION}-${PLATFORM}.tar.gz" -C "${CONFIG_DIR}/plugins/_dev/channels-dvr"
chmod +x "${CONFIG_DIR}/plugins/_dev/channels-dvr/plugin"
```

> Copy real files (not symlinks). If HolyArrs runs with a specific `PUID`/`PGID`, make sure that user can read and execute the files in `plugins/_dev/channels-dvr/`.

#### Option B: Build from source

Requires Go `1.27+` (zero external dependencies, pure Go):

```bash
git clone https://github.com/jcharette/holyarrs-plugin-channels-dvr.git
cd holyarrs-plugin-channels-dvr
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o plugin .

CONFIG_DIR="/path/to/holyarrs/config"
mkdir -p "${CONFIG_DIR}/plugins/_dev/channels-dvr"
cp plugin holyarrs-plugin.json icon.svg "${CONFIG_DIR}/plugins/_dev/channels-dvr/"
chmod +x "${CONFIG_DIR}/plugins/_dev/channels-dvr/plugin"
```

*(For ARM servers, use `GOARCH=arm64` or `GOARCH=arm GOARM=7`.)*

### Step 2: Enable Developer Mode and install in HolyArrs

1. Open **Add-ons → Plugins** in HolyArrs (owner account).
2. Click **Add (`+`) → Build with code → Turn on developer mode**.
3. Find the **Channels DVR** (`Unsigned`) card and click **Install from folder**.
4. Review the requested permissions and events under **Can access**, then approve.

### Step 3: Connect to Channels DVR and start

1. Open **Add-ons → Plugins → Channels DVR** in HolyArrs.
2. Open the **Choices** tab (next to **Overview** and **Can access**):
   - Under **Also allow your own server**, add `<your-channels-host>:8089` (hostname only, e.g. `channels-dvr:8089` or `channels.home.arpa:8089` — not an IP address or `localhost`).
   - Click **Save** at the bottom of the **Choices** tab.
3. Click **Settings** (sliders icon in the dialog header — separate from **Choices**, with its own **Save** button):
   - Set **Channels DVR URL** (e.g. `http://channels-dvr:8089`). If HolyArrs runs in Docker or shares a VPN network namespace, use a hostname resolvable from inside HolyArrs' container (not `localhost` or an unreachable Compose service name).
   - *(Optional, recommended if running HolyArrs in a UTC container)* Set **Display timezone** (e.g. `America/New_York`) so Home and Title card times match your local time.
   - Click **Save**.
4. Click **Start**.
5. Open **Live TV → Channels DVR** in the sidebar and confirm your Channels DVR version and upcoming schedule load.

### Optional Setup

#### Auto-import finished recordings (post-Comskip)

1. Mount your Channels DVR recordings folder read-only into HolyArrs (e.g. `/data/dvr`).
2. Add that same path under HolyArrs **Settings › Libraries → Extra import folders** (not **Watched folders**, so HolyArrs waits for Comskip and skips sports).
3. On **Add-ons → Plugins → Channels DVR**, open the **Choices** tab. Optional folders stay folded behind **`+ Add folder`** — click **`+ Add folder`**, pick **`Other path`** for **`dvr (read only)`**, enter `/data/dvr`, and click **Save**.
4. Click **Settings**, enable **Auto-import finished recordings**, and click **Save**.

Imports always use HolyArrs' non-destructive copy/hardlink flow (`mode: "copy"`), so your original DVR recordings are never moved or modified.

#### Use Channels DVR with HolyArrs Quality Rules (Indexer & Downloader)

1. Add an Indexer of kind **Plugin** with address `plugin://channels-dvr` and protocol `channels-dvr`. Start with **Manual search** enabled (or enable **Auto search** together with **Only if empty** to avoid competing with torrent/usenet grabs).
2. Add a Downloader of kind **Plugin** with address `plugin://channels-dvr` and type `channels-dvr`. Leave **Remove after import** turned off.

#### Post-import commercial webhook

1. Under **Choices → Also allow your own server**, add the webhook target's `host:port` and click **Save**.
2. Set **Post-import commercial webhook URL** in plugin settings.
3. Click **Save**. The webhook receives a best-effort JSON payload with paths, commercial timestamps, `.edl`, and `;FFMETADATA1` chapters after each import (webhook errors never fail an import).

### Upgrading

1. Download or build the new version and replace `plugin`, `holyarrs-plugin.json`, and `icon.svg` inside `<holyarrs-config>/plugins/_dev/channels-dvr/`.
2. On **Add-ons → Plugins**, click **Reload** on the **Channels DVR** card. No HolyArrs restart is needed.

### Troubleshooting

- **Page stuck on `Connecting...` behind forward-auth (Authentik, Authelia, oauth2-proxy):** HolyArrs renders plugin pages inside a sandboxed iframe (`Origin: null`), so browsers strip `SameSite=Lax` forward-auth cookies on subresources (`app.css`, `app.js`, `rpc/*.js`). Configure your reverse proxy to allow `GET /api/v1/plugin-page-files/` through without forward-auth **while still stripping forwarded identity headers** (such as `X-authentik-*`, `Remote-User`, `Remote-Name`) and keeping any LAN IP allowlist. HolyArrs still enforces the random short-lived page token and opener session on every request.
- **Excluding flaky FAST or TVE channels:** `exclude_sources` resolves channel numbers through Channels DVR's `/devices` endpoint and matches `DeviceID` and `FriendlyName` even when airings report `Source: "tms"`. For example, add `M3U-FastChannels,TVE-Philo` (or `Pluto,Samsung`) to **Settings → Excluded lineups or sources** to skip those lineups in matching, Opportunities, and auto-record.
- **`403` / `Cannot reach Channels DVR`:** Verify you added the exact `<hostname>:<port>` under **Choices → Also allow your own server** (and clicked **Save**) and used a hostname resolvable from inside HolyArrs' container (not an IP address, `localhost`, or an unreachable Compose service name).
- **Plugin won't start or doesn't appear:** Confirm the files sit directly in `<holyarrs-config>/plugins/_dev/channels-dvr/`, are real files (not symlinks), match your CPU architecture (`uname -m`), have `chmod +x plugin`, and are readable by HolyArrs' `PUID`/`PGID`.
- **Home or Title card times look shifted (e.g. 5 hours off):** Set **Display timezone** in plugin settings to your IANA timezone (e.g. `America/New_York`) when the container runs in `TZ=Etc/UTC`.

## Permissions & Security

- Runs inside HolyArrs' locked-down sandbox with zero external runtime dependencies.
- All plugin page reads and mutating DVR/import actions require `viewer.owner == true` (plus a per-page random CSRF nonce for mutations), so non-owners cannot see requester names, recording file paths, or guide searches even if the page is opened to everyone.
- **Approve & Record** executes through HolyArrs' signed-in iframe bridge so approvals preserve the acting user's real identity and permissions.
- **Requested scopes:** `library.read`, `pages.add`, `pages.title-section`, `pages.home-widget`, `requests.read`, `requests.approve.change`, `files.import.change`, `sources.releases`, `sources.downloader`.
- **Subscribed events:** `request.made`, `request.approved`, `request.declined`, `request.available`.

## Settings Reference

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `channels_url` | text | `http://channels-dvr:8089` | Base URL of your Channels DVR server. |
| `exclude_sources` | text | `M3U-Tunarr,VIRTUAL,tunarr,virtual` | Comma-separated values matched against Channels DVR device IDs, friendly names, guide sources, and XMLTV headers (e.g. `M3U-FastChannels,TVE-Philo`). |
| `padding_start_sec` | number | `60` | Extra seconds recorded before a scheduled airing starts. |
| `padding_end_sec` | number | `180` | Extra seconds recorded after a scheduled airing ends. |
| `auto_import_enabled` | toggle | `false` | Auto-import finished movie/TV recordings into matching missing Library slots after Comskip. |
| `wait_for_comskip` | toggle | `true` | Wait until Channels DVR finishes commercial detection before importing. |
| `comskip_timeout_min` | number | `30` | Import anyway after this many minutes if Comskip has not run. |
| `dvr_window_hours` | number | `168` | How far ahead upcoming airings are offered to HolyArrs Quality Rules. |
| `scan_window_hours` | number | `48` | How far ahead the whole-library scanner checks Channels DVR guide data. |
| `auto_record_mode` | select | `off` | `off`, `missing`, or `missing_and_upgrades` for whole-library scans. |
| `auto_record_max_per_scan` | number | `5` | Maximum new auto-scheduled recordings per scan. |
| `auto_record_max_pending` | number | `10` | Maximum active auto-scheduled recordings waiting in Channels DVR. |
| `auto_record_requests` | select | `off` | `off`, `on_approve`, or `fallback_after_delay` for approved requests. |
| `request_fallback_delay_min` | number | `30` | Wait time (minutes, `5–1440`) before `fallback_after_delay` schedules a request. |
| `sync_watched_to_dvr` | toggle | `false` | Sync watched movie status from HolyArrs to Channels DVR. |
| `auto_cleanup_mode` | select | `off` | `off`, `imported`, or `imported_and_watched` (moves verified-imported and plugin-scheduled non-favorited non-sports corrupted recordings to DVR Trash only). |
| `auto_cleanup_after_days` | number | `7` | Retention days (`1–365`) before automatic cleanup moves a recording to Trash. |
| `post_import_webhook_url` | text | `""` | Optional HTTP(S) webhook notified with paths, commercial timestamps, `.edl`, and `;FFMETADATA1` after import. |
| `timezone` | text | `""` | Optional IANA timezone (e.g. `America/New_York`) for Home and Title card times when running in UTC. |

## Development & Verification

```bash
gofmt -l .
go vet ./...
staticcheck ./...
gosec -quiet ./...
go test -race -count=1 ./...
gitleaks detect --no-banner
./plugin -probe -query "Arrival"
```

## License

[MIT](LICENSE)
