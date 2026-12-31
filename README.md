# Channels DVR Plugin for HolyArrs

Connects [HolyArrs](https://github.com/HolyArrs/holyarrs) to a Channels DVR server as a single zero-dependency Go plugin (`CGO_ENABLED=0`).

## Features (MVP `0.2.0`)
- **Slice 1 — Schedule, Airing Soon & Record UI:**
  - **Live TV → Channels DVR** sidebar page with **Schedule**, **Passes**, **Recordings**, and **Search Guide** tabs (excludes `M3U-Tunarr` / `VIRTUAL` sources by default, filters FAST placeholders, shows source badges).
  - **Home widget** showing upcoming scheduled recordings and active passes.
  - **Title page card** (`AIRING` / `REC` / `UPGRADE` badges) and **More → Record via Channels DVR** action with explicit disambiguation on multi-match shows.
  - All mutating DVR/import actions require `viewer.owner == true` plus a per-page random CSRF nonce.
- **Slice 2a — Post-Comskip Auto-Import:**
  - Watches finished Channels DVR recordings, skips Sports, waits for Comskip (with configurable fallback timeout), and non-destructively hardlinks/copies missing Movie/TV slots via `POST /api/v1/manual-import` (`mode: "copy"`). Never moves or deletes DVR originals, and never auto-overwrites existing files.
  - Unmatched or ambiguous recordings land in the **Recordings** inbox with an inline Library title picker.
- **Slice 2b — Native HolyArrs Quality Rules Integration:**
  - Declares custom download type `channels-dvr` with `sources.releases` (Torznab XML feed of upcoming airings within `dvr_window_hours`) and `sources.downloader` (`queued` while waiting to air → `downloading` during recording/Comskip → `finished` with verified `ContentPath`).

## Build & Developer Mode Install
```bash
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o plugin ./cmd/channels-dvr
```
Copy `holyarrs-plugin.json` and `plugin` (real files, not symlinks) into `<holyarrs-config>/plugins/_dev/channels-dvr/`, enable **Developer mode** under **Add-ons → Add → Build with code**, install **Channels DVR**, and:
1. Add your Channels DVR `host:port` (hostname, not IP) under **Also allow your own server** and set **Channels DVR URL** in plugin settings.
2. *(Optional, Slice 2a)* Grant the read-only `dvr` folder (e.g. your DVR mount inside the container), add the same path under HolyArrs **Settings → Import Folders** (`extra_folders`) so `POST /api/v1/manual-import` can read from it, and enable **Auto-import finished recordings**.
3. *(Optional, Slice 2b)* Add an Indexer (`plugin://channels-dvr`, protocol `channels-dvr`) and a Downloader (kind `plugin`, address `plugin://channels-dvr`, type `channels-dvr`, keep **Remove after import** off).

## Verification
```bash
gofmt -l .
go vet ./...
staticcheck ./...
gosec -quiet ./...
go test -race -count=1 ./...
./plugin -probe -query "Star Wars"
```
