# XFlow — Native X (Twitter) Video, GIF & Image Downloader

**English** | [简体中文](README.zh-CN.md)

A pure-Go native desktop downloader for X (Twitter) videos, animated GIFs, and images, built with [MyGo Native UI](https://mygo.run/) (`v1.0.0-beta.12`).

**Zero cgo · Zero-FFmpeg GIF engine on Windows · Virtualized 500+ item account media explorer · Built-in WebView2 login · Android-ready modular architecture**

---

## Key Features

### 1. Integrated One-Click X Login Mode
- **Zero manual cookie extraction**: Click **登录 X** in the top bar to sign in via the built-in native Edge WebView2 window (supports password login, Google/Apple OAuth, 2FA, and automatic proxy inheritance). Once signed in, the window closes automatically and persists the session across restarts.
- **Full media & restricted account support**: Passively intercepts official X GraphQL responses (`UserByScreenName`, `UserMedia`, `TweetDetail`) from the authenticated session without hardcoded `queryId` hashes or signature algorithms. Supports age-restricted / sensitive profiles, protected accounts you follow, deep cursor pagination, HTTP 429 rate-limit detection with cursor preservation, and a 1-click **打开此 X 页面查看** button for direct profile inspection.
- Includes an optional collapsible manual Cookie import fallback (`auth_token` / `ct0`, JSON array, or `cookies.txt`).

### 2. Zero-FFmpeg Native MP4 → GIF Engine (Windows)
- **Works out of the box with no `ffmpeg.exe` required**:
  - Decodes H.264 MP4 streams directly through Windows **Media Foundation** (`ui/video.NewReader`) with zero external binaries.
  - Pure-Go adaptive GIF encoder featuring YUV (`NV12`/`I420`, BT.601/BT.709/BT.2020) → RGBA conversion, **255-color Median-Cut adaptive palette quantization**, **Floyd-Steinberg dithering**, and **delta bounding-box frame compression**.
  - Configurable in Settings: Built-in Zero-FFmpeg (Auto fallback) / Built-in Only / External FFmpeg.

### 3. Virtualized Account Media Explorer & In-App Cinema Preview
- **Low-memory viewport virtualization (`ui.GridView` + `ui/netimage`)**: Smoothly handles 500–2,000+ account media items by mounting only visible viewport rows, scaling card thumbnails to 420px via Twitter CDN `small` variants, enforcing a hard **128 MB LRU RAM cap** with 256 MB disk cache, and canceling offscreen downloads automatically.
- **Multi-dimensional filtering & sorting**: Filter by media type (Video / GIF / Photo), duration (`≤30s` / `30s–2m` / `>2m`), actual downloadable resolution (`≥720p` / `≥1080p`), and caption keywords; sort by newest, most liked, most viewed, or longest duration; batch select and enqueue downloads.
- **Native GPU cinema preview**: Click any card to preview videos/GIFs in-app using MyGo's native GPU `ui.Video` player (Media Foundation on Windows) with seek scrubbing, mute/unmute, live resolution switching, and automatic loopback forwarding under custom HTTP/SOCKS5 proxies.

### 4. Frameless Modern Desktop UI & Proxy-Aware Concurrent Downloader
- **Custom frameless window chrome**: Custom 48px draggable title bar with custom Minimize / Maximize-Restore / Close controls, GPU spring transitions, vector SVG icons, and adaptive Light / Dark / System themes.
- **Resilient multi-source tweet parser**: `FxTwitter → vxTwitter → Twitter Syndication API → Authenticated Session` fallback chain supporting `x.com`, `twitter.com`, `fxtwitter`, `vxtwitter`, `fixupx`, `t.co` short links, raw tweet IDs, batch multi-line input, and quoted-tweet media extraction.
- **Windows-native networking & queue**: Automatic Windows WinHTTP / PAC / WPAD system proxy detection (`mygo/netproxy`), custom `HTTP` / `SOCKS5` proxy routing (including automatic CONNECT bridge for WebView2), 1–5 concurrent workers, atomic `.part` writes, optional clipboard link watcher, and persistent JSON settings under `%APPDATA%\Twitter Downloader\config.json`.

### 5. Android-Ready Architecture
- All core packages (`internal/twitter`, `internal/downloader`, `internal/gifconv`, `internal/netutil`, `internal/config`) are 100% pure Go with zero cgo.
- `internal/app` adapts automatically below `780dp` to a compact mobile tab layout with `SafeArea` insets, and OS integrations are cleanly decoupled across `platform_desktop.go`, `xsession_desktop.go`, and `platform_mobile.go`.

---

## Download (Windows x64)

Prebuilt binaries are published on the [GitHub Releases](https://github.com/bellasuki/twitter-downloader/releases) page:

- **Installer (Recommended)**: `twitter-downloader-setup-<version>-amd64.exe`
- **Portable ZIP**: `twitter-downloader-<version>-windows-amd64-portable.zip`
- **Standalone EXE**: `XFlow-v<version>-windows-amd64.exe`

**Requirements**: Windows 10 / 11 (64-bit). Microsoft Edge WebView2 Runtime is preinstalled on Windows 11 and most Windows 10 systems (only needed for the optional X Login Mode).

---

## Development & Building

Requires **Go 1.27.3+** (`go.mod` toolchain directive supported).

```bash
# Run full test suite (Native UI, 500-item virtualization, pagination, GIF encoder, proxy router)
CGO_ENABLED=0 go test -v ./...

# Run race detector on internal packages
go test -race ./internal/...

# Run MyGo reactive UI static checks
go tool mygo vet .

# Run locally with live reload
go tool mygo dev

# Cross-compile Windows x64 installer (NSIS) and standalone executable (zero cgo)
go tool mygo build -platform windows/amd64
```

### Android Build (Future Mobile Target)

```bash
go tool mygo doctor
go tool mygo dev -platform android
go tool mygo build -platform android
```

---

## Project Structure

```text
twitter-downloader/
├── main.go                       # Cross-platform entry point
├── platform_desktop.go           # Windows frameless chrome, single-instance, clipboard watcher, dialogs
├── xsession_desktop.go           # Native WebView2 X login session, GraphQL capture, pagination & diagnostics
├── platform_mobile.go            # Mobile platform hooks (Android/iOS share & storage)
├── mygo.json                     # MyGo application manifest (v2.1.3)
└── internal/
    ├── netutil/                  # Dynamic proxy router (WinHTTP system / custom HTTP & SOCKS5 / direct + CONNECT bridge)
    ├── config/                   # Atomic JSON settings persistence
    ├── twitter/                  # Multi-source tweet resolver, GraphQL parsers & account media scraper
    ├── gifconv/                  # Zero-FFmpeg native MP4 → GIF transcoder + optional FFmpeg fallback
    ├── downloader/               # Concurrent download queue, progress/speed tracking, atomic writes
    └── app/                      # XFlow MyGo Native UI (virtualized GridView, netimage cache, preview modal, auth UX)
```

---

## Disclaimer

This project is intended for personal archival and educational use only. Users are responsible for complying with X (Twitter)'s Terms of Service and respecting content creators' rights.
