# XFlow — Native X (Twitter) Video, GIF & Image Downloader

**English** | [简体中文](README.zh-CN.md)

A pure-Go native cross-platform downloader for X (Twitter) videos, animated GIFs, and images, built with [MyGo Native UI](https://mygo.run/) (`v1.0.0-beta.16`) and a warm **Yurui Monochrome Ink** adaptive design system for **Windows x64** and **Android**.

**Zero-FFmpeg native GIF engine (Windows & Android) · Google Material Design 3 Android app · Scoped Storage MediaStore gallery sync · Android Share Target · Virtualized 500+ item account media explorer · Built-in One-Click X Login**

---

## Key Features

### 1. Android App (Google Material Design 3 & Official Android Standards)
- **Material Design 3 Edge-to-Edge UI**: Adaptive Light / Dark / System themes synchronized with `SystemBars`, 60dp edge-to-edge Top App Bar, 80dp Bottom Navigation Bar with 64×32dp active pill indicator, live queue badge & automatic IME keyboard hiding, 48×48dp touch targets, Material Ink ripples, haptics, and responsive 2-column phone / 3–4-column tablet grids with Pull-to-Refresh.
- **M3 Bottom Sheets & Predictive Back**: Settings, X Login, Account Filters, and Media Preview open as swipeable Material 3 Bottom Sheets that dismiss cleanly via gesture or Android's Back navigation.
- **Scoped Storage & MediaStore Gallery Integration**: Saves videos to `Movies/XFlow` and photos/GIFs to `Pictures/XFlow` using atomic `IS_PENDING` MediaStore writes on Android 10–16 (and `MediaScannerConnection` on Android 8–9) — zero legacy storage permissions required, immediately visible in System Gallery / Google Photos.
- **Android Share Target (`ACTION_SEND`)**: Share any tweet link or `@account` profile directly from the official X Android app (`Share → 用 XFlow 下载`) to launch XFlow and auto-parse media (cold and warm start).
- **Native Hardware Preview & Zero-FFmpeg Android GIF Engine**: Hardware `MediaPlayer` + `TextureView` in-app video playback, pinch-to-zoom & double-tap zoom (`Zoomable`) for photos, native `MediaMetadataRetriever` + pure-Go 255-color adaptive palette GIF encoding (no external ffmpeg), short foreground service (`KeepRunning`) for reliable background downloads, Adaptive Icon, Android 12+ Splash Screen, and **16 KB page-size compliant** `arm64-v8a` builds.

### 2. Integrated One-Click X Login Mode (Windows & Android)
- **Zero manual cookie extraction**: Tap **登录 X** to sign in via the built-in native WebView (Edge WebView2 on Windows, Android WebView on Android) with password login, OAuth, 2FA, and proxy inheritance. Sessions persist across restarts automatically.
- **Forced authenticated scraping & full media support**: Passively intercepts official X GraphQL (`UserByScreenName`, `UserMedia`, `TweetDetail`), unified card, `video_config`, and VMAP responses without hardcoded `queryId` hashes. Supports age-restricted / sensitive profiles, protected accounts you follow, reposted / external card videos, deep cursor pagination, HTTP 429 rate-limit detection with cursor preservation, and a 1-click **打开此 X 页面查看** button.
- Includes an optional collapsible manual Cookie import fallback (`auth_token` / `ct0`, JSON array, or `cookies.txt`).

### 3. Zero-FFmpeg Native MP4 → GIF Engine (Windows & Android)
- **Works out of the box with no external `ffmpeg` required**:
  - **Windows**: Decodes H.264 MP4 directly through Windows **Media Foundation** (`ui/video.NewReader`).
  - **Android**: Decodes frames directly through Android **`MediaMetadataRetriever`** (`getScaledFrameAtTime`).
  - Shared pure-Go adaptive GIF encoder with **255-color Median-Cut palette quantization**, **Floyd-Steinberg dithering**, and **delta bounding-box frame compression**.

### 4. Virtualized Account Media Explorer & In-App Cinema Preview
- **Low-memory viewport virtualization (`ui.GridView` + `ui/netimage`)**: Smoothly handles 500–2,000+ account media items by mounting only visible viewport rows, enforcing a hard **128 MB LRU RAM cap** with 256 MB disk cache, and canceling offscreen downloads automatically.
- **Multi-dimensional filtering & sorting**: Filter by media type (Video / GIF / Photo), duration (`≤30s` / `30s–2m` / `>2m`), actual downloadable resolution (`≥720p` / `≥1080p`), and caption keywords; sort by newest, most liked, most viewed, or longest duration; batch select and enqueue downloads.
- **Native GPU / Hardware preview**: Stream videos and GIFs in-app with seek scrubbing, mute/unmute, live resolution switching, and automatic `127.0.0.1` loopback proxy forwarding under custom HTTP/SOCKS5 proxies.

### 5. Frameless Modern Desktop UI & Proxy-Aware Concurrent Downloader
- **Custom frameless Windows chrome**: Custom 48px draggable title bar, GPU spring transitions, vector SVG icons, and adaptive Light / Dark / System themes.
- **Resilient multi-source tweet parser**: `FxTwitter → vxTwitter → Twitter Syndication API → Authenticated Session` fallback chain supporting `x.com`, `twitter.com`, `fxtwitter`, `vxtwitter`, `fixupx`, `t.co`, raw tweet IDs, batch multi-line input, external reposted video cards, and quoted-tweet media extraction.
- **Proxy-aware concurrent queue**: Automatic system/VPN proxy detection, custom `HTTP` / `SOCKS5` proxy routing, 1–5 concurrent workers, atomic `.part` writes, optional clipboard link watcher, and persistent JSON settings.

---

## Download (Windows x64 & Android)

Prebuilt binaries are published on the [GitHub Releases](https://github.com/bellasuki/twitter-downloader/releases) page:

- **Android APK (arm64-v8a, Android 8.0+ / API 26+)**: `XFlow-v<version>-android-arm64.apk`
- **Windows Installer (Recommended)**: `twitter-downloader-setup-<version>-amd64.exe`
- **Windows Portable ZIP**: `twitter-downloader-<version>-windows-amd64-portable.zip`
- **Windows Standalone EXE**: `XFlow-v<version>-windows-amd64.exe`

---

## Development & Building

Requires **Go 1.27.3+** (`go.mod` toolchain directive supported).

```bash
# Run full test suite (Desktop + Android Material 3 UI, 500-item virtualization, GIF encoder, proxy router)
CGO_ENABLED=0 go test -v ./...

# Run race detector on internal packages
go test -race ./internal/...

# Run MyGo reactive UI static checks
go tool mygo vet .

# Cross-compile Windows x64 installer (NSIS) and standalone executable (zero cgo)
go tool mygo build -platform windows/amd64

# Build Android APK (requires Java 21, Android SDK API 36, and NDK 27.3 LTS)
go tool mygo doctor
go tool mygo build -platform android/arm64
```

---

## Project Structure

```text
twitter-downloader/
├── main.go                       # Cross-platform entry point
├── platform_desktop.go           # Windows frameless chrome, single-instance, clipboard watcher, dialogs
├── platform_mobile.go            # Android/iOS runtime: MediaStore, Share Target, MediaPlayer, haptics, KeepRunning
├── xsession_common.go            # Shared X GraphQL/card/VMAP preload hook & extraction helpers
├── xsession_desktop.go           # Desktop Edge WebView2 X login session & worker
├── xsession_mobile.go            # Android WebView X login session, CookieManager, ProxyController & worker
├── mygo.json                     # MyGo application manifest (v2.3.1, Android Adaptive Icon & Splash)
├── resources/
│   ├── icon.png                  # 1024×1024 app icon
│   └── android-icon-fg.png       # 1024×1024 Android Adaptive Icon foreground layer
└── internal/
    ├── androidbridge/            # MyGo Android Kotlin plugin (Share Target, MediaStore, MediaMetadataRetriever, WebView worker)
    ├── netutil/                  # Dynamic proxy router (system / custom HTTP & SOCKS5 / direct + CONNECT bridge)
    ├── config/                   # Atomic JSON settings persistence
    ├── twitter/                  # Multi-source tweet resolver, GraphQL/VMAP/card parsers & account media scraper
    ├── gifconv/                  # Zero-FFmpeg native MP4 → GIF transcoder (Windows MF & Android MediaMetadataRetriever)
    ├── downloader/               # Concurrent download queue, progress/speed tracking, atomic writes
    └── app/                      # XFlow MyGo Native UI (Desktop frameless UI + Material Design 3 mobile UI)
```

---

## Disclaimer

This project is intended for personal archival and educational use only. Users are responsible for complying with X (Twitter)'s Terms of Service and respecting content creators' rights.
