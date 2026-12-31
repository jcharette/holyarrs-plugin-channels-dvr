# Channels DVR Plugin for HolyArrs

Connects [HolyArrs](https://github.com/HolyArrs/holyarrs) to a Channels DVR server as a single zero-dependency Go plugin (`CGO_ENABLED=0`), treating Live TV and DVR broadcasts as a first-class input source alongside Torrents and Usenet.

## Features

- **Live TV Dashboard & Quick Actions:**
  - Adds a **Live TV → Channels DVR** sidebar page with **Schedule**, **Passes**, **Recordings**, **Opportunities**, **Requests**, and **Search Guide** tabs.
  - Excludes configurable virtual/loopback lineups (such as `M3U-Tunarr` / `VIRTUAL`) by default, separates FAST-only airings from direct broadcasts, and displays clear source badges.
  - Publishes a **Home widget** showing upcoming scheduled recordings, active passes, and requests airing soon.
  - Adds a **Title page card** (`REC` / `AIRING` / `UPGRADE` badges) and a **More → Record via Channels DVR** action on movie, show, and episode pages with explicit disambiguation for multi-match titles.
- **Whole-Library Scanner & Opportunities:**
  - Streams each non-excluded Channels DVR lineup guide within `scan_window_hours` (default `48h`) and matches upcoming broadcasts against your HolyArrs movie and TV library every 4 hours (or on demand via **Scan Now**).
  - Groups matches into 3 tiers (missing titles/episodes, non-FAST quality upgrades, and FAST-only options) with filters and 1-click **Record** / **Dismiss** actions.
  - Supports guarded auto-recording (`auto_record_mode`: `off`, `missing`, `missing_and_upgrades`) capped by `auto_record_max_per_scan` and `auto_record_max_pending`. Cancelled auto jobs are suppressed from re-scheduling.
  - Tracked upgrade recordings re-verify quality, protection, and non-FAST source status before replacing an existing copy on auto-import.
- **HolyArrs Requests Fulfillment:**
  - Matches open movie and show requests (`asked` and `approved`) against upcoming Channels DVR airings, respecting requested seasons, episodes, future-only flags, and already-owned episodes.
  - Reacts to `request.*` events over stdin for near-instant refreshes.
  - Provides 1-click **Approve & Record** for pending requests via HolyArrs' iframe bridge, running with the signed-in approver's identity in History.
  - Supports guarded automation (`auto_record_requests`: `off`, `on_approve`, `fallback_after_delay` with `request_fallback_delay_min`). Standard requests whose Quality Rules target 4K later remain auto-eligible; dedicated separate-copy 4K requests (`four_k: true`) stay manual-only.
- **Post-Comskip Auto-Import & Native Quality Rules:**
  - Watches finished Channels DVR recordings, skips Sports, waits for Comskip (with `comskip_timeout_min` fallback), and non-destructively hardlinks/copies matching missing movie/TV slots via `POST /api/v1/manual-import` (`mode: "copy"`).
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

1. Download the prebuilt `1.0.0` archive for your platform (`linux-amd64`, `linux-arm64`, or `linux-arm-v7`) from [GitHub Releases](https://github.com/jcharette/holyarrs-plugin-channels-dvr/releases), or build from source:
   ```bash
   GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o plugin .
   ```
2. Copy `holyarrs-plugin.json`, `icon.svg`, and `plugin` (real files, not symlinks) into `<holyarrs-config>/plugins/_dev/channels-dvr/`.
3. In HolyArrs, enable **Developer mode** under **Add-ons → Add → Build with code**, then install and approve **Channels DVR**.
4. Add your Channels DVR `host:port` (hostname, not IP) under **Also allow your own server** and set **Channels DVR URL** in plugin settings.
5. *(Optional — Auto-Import)* Grant the read-only `dvr` folder (your Channels DVR recordings mount inside the container), add that same path under HolyArrs **Settings → Import Folders** (`extra_folders`), and enable **Auto-import finished recordings**.
6. *(Optional — Quality Rules)* Add an Indexer (`plugin://channels-dvr`, protocol `channels-dvr`) and a Downloader (kind `plugin`, address `plugin://channels-dvr`, type `channels-dvr`; leave **Remove after import** off).
7. *(Optional — Post-Import Webhook)* Set **Post-import commercial webhook URL** and add its `host:port` under **Also allow your own server**.

## Permissions & Security

- Runs inside HolyArrs' locked-down sandbox with zero external runtime dependencies.
- All mutating DVR and import actions require `viewer.owner == true` plus a per-page random CSRF nonce.
- **Approve & Record** executes through HolyArrs' signed-in iframe bridge so approvals preserve the acting user's real identity and permissions.
- **Requested scopes:** `library.read`, `pages.add`, `pages.title-section`, `pages.home-widget`, `requests.read`, `requests.users.read`, `requests.approve.change`, `files.import.change`, `sources.releases`, `sources.downloader`.
- **Subscribed events:** `request.made`, `request.approved`, `request.declined`, `request.available`.

## Settings Reference

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `channels_url` | text | `http://channels-dvr:8089` | Base URL of your Channels DVR server. |
| `exclude_sources` | text | `M3U-Tunarr,VIRTUAL,tunarr,virtual` | Comma-separated lineup or source names hidden from matching and guide search. |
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
| `auto_cleanup_mode` | select | `off` | `off`, `imported`, or `imported_and_watched` (moves to DVR Trash only). |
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
