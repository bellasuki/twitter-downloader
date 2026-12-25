# XFlow — 原生 X (Twitter) 视频、GIF 与图片下载器

[English](README.md) | **简体中文**

基于 [MyGo Native UI](https://mygo.run/)（`v1.0.0-beta.16`）与温润 **Yurui 暖墨 Ink** 自适应设计体系构建的纯 Go 原生跨平台下载器，支持 **Windows x64** 与 **Android**，专注 X (Twitter) 视频、动图 GIF 与高清图片的高效浏览与批量下载。

**双端零 FFmpeg 原生 GIF 引擎 · 遵循谷歌官方标准的 Material Design 3 安卓版 · Android 分区存储相册同步 · 系统分享直达 · 500+ 项视口虚拟化账号媒体墙 · 内置一键登录 X**

---

## 核心特性

### 1. Android 客户端（遵循谷歌官方设计与开发标准）
- **Material Design 3 Edge-to-Edge 界面**：全面适配浅色 / 深色 / 跟随系统主题并实时同步状态栏与导航栏图标颜色（`SystemBars`）；提供 Edge-to-Edge 顶部应用栏、80dp 底部导航栏（含 64×32dp 选中胶囊、实时队列角标及弹出输入法自动隐藏）、48×48dp 触控热区、Material Ink 水波纹反馈、触觉震动（Haptics），以及手机双列 / 平板 3–4 列响应式网格与下拉刷新（Pull-to-Refresh）。
- **Material 3 底部抽屉与预测性返回（Predictive Back）**：应用设置、X 登录管理、账号高级筛选与媒体预览均采用可手势拖拽与系统返回键关闭的 M3 Bottom Sheet。
- **Android 分区存储与 MediaStore 系统相册同步**：Android 10–16 通过 `MediaStore`（`IS_PENDING` 原子写入）自动将视频保存到 `Movies/XFlow`、图片与 GIF 保存到 `Pictures/XFlow`（Android 8–9 自动调用 `MediaScannerConnection` 扫描），无需申请敏感存储权限，下载完成即刻出现在系统相册 / Google 相册。
- **系统分享直达（`ACTION_SEND` Share Target）**：在官方 X 安卓客户端中点击 **分享 → 用 XFlow 下载**，支持冷启动与热启动自动拉起并解析单条推文或整个账号主页。
- **硬件原生预览与安卓免 FFmpeg GIF 引擎**：基于 Android `MediaPlayer` + `TextureView` 内嵌播放视频与 GIF，高清图片支持双指缩放与双击放大（`Zoomable`）；基于 Android 原生 `MediaMetadataRetriever` 硬件抽帧 + 纯 Go 255 色自适应调色板编码实现免 FFmpeg 转 GIF；支持下载期间自动持有短时前台服务（`KeepRunning`）、Adaptive Icon 自适应图标、Android 12+ 启动屏与 **16 KB 页大小对齐**。

### 2. 内置一键登录 X 模式（Windows & Android 双端一致）
- **免 F12、免手动提取 Cookie**：点击顶部 **登录 X** 即可弹出内置原生 WebView 官方登录页（Windows 使用 Edge WebView2，Android 使用内置 WebView），支持账号密码、第三方授权与两步验证，并自动继承代理；登录完成后自动关闭并持久保存会话。
- **登录后强制使用登录态抓取**：被动捕获官方 GraphQL（`UserByScreenName`、`UserMedia`、`TweetDetail`）、Unified Card、`video_config` 与 VMAP 响应，无需硬编码易失效的 `queryId`。支持敏感/年龄限制账号、已关注私密账号、外部转载视频卡片、多页深度翻页、HTTP 429 频控识别与游标保护，并在异常时提供一键 **打开此 X 页面查看** 入口。
- 保留可选折叠的手动导入 Cookie 备用入口（支持 `auth_token` / `ct0`、JSON 数组或 `cookies.txt`）。

### 3. 双端零 FFmpeg 原生 MP4 → GIF 引擎
- **开箱即用，无需安装外部 `ffmpeg`**：
  - **Windows**：直接调用系统原生 **Media Foundation**（`ui/video.NewReader`）解码 H.264 MP4。
  - **Android**：直接调用系统原生 **`MediaMetadataRetriever`** 硬件抽帧解码。
  - 共享纯 Go **255 色中位切分自适应调色板（Median-Cut）**、**Floyd-Steinberg 误差扩散抖动**与**帧间差异最小矩形压缩**编码器。

### 4. 视口虚拟化账号媒体墙与应用内预览
- **低内存高性能虚拟化渲染（`ui.GridView` + `ui/netimage`）**：轻松浏览 500–2,000+ 条账号媒体，仅挂载当前可见行，强制 **128 MB LRU 内存缓存上限**（256 MB 磁盘缓存），滚出视口自动取消下载。
- **多维度筛选、排序与批量下载**：支持按类型（视频 / GIF / 图片）、时长（≤30s / 30s–2m / >2m）、实际可下载分辨率（≥720p / ≥1080p）与文案关键词过滤；支持按最新发布 / 最多点赞 / 最多播放 / 最长时长排序，支持全选与批量加入下载队列。
- **应用内流畅预览**：支持进度拖拽、静音切换、在线切换清晰度，并在自定义 HTTP / SOCKS5 代理下自动通过 `127.0.0.1` 本地回环代理拉流播放。

### 5. 无边框现代桌面 UI 与代理自适应高并发下载器
- **Windows 无边框现代桌面窗口**：48px 自绘可拖拽标题栏、GPU 弹簧动效、矢量 SVG 图标与浅色 / 深色 / 跟随系统自适应主题。
- **多源容灾推文解析**：`FxTwitter → vxTwitter → Twitter Syndication API → 登录态兜底`，支持 `x.com`、`twitter.com`、`fxtwitter`、`vxtwitter`、`fixupx`、`t.co` 短链、纯推文 ID、多行批量解析、外部转载视频与引用推文媒体提取。
- **可靠下载与配置持久化**：自动识别系统 / VPN 代理，支持自定义 `HTTP` / `SOCKS5` 代理与直连；支持 1–5 并发、`.part` 原子落盘、剪贴板链接嗅探与自定义保存路径持久化。

---

## 下载使用（Windows x64 & Android）

预编译发行包已发布在 [GitHub Releases](https://github.com/bellasuki/twitter-downloader/releases) 页面：

- **Android 安装包（arm64-v8a，Android 8.0+ / API 26+）**：`XFlow-v<version>-android-arm64.apk`
- **Windows 安装包（推荐）**：`twitter-downloader-setup-<version>-amd64.exe`
- **Windows 绿色便携包**：`twitter-downloader-<version>-windows-amd64-portable.zip`
- **Windows 单文件直跑版**：`XFlow-v<version>-windows-amd64.exe`

---

## 本地开发与构建

需要 **Go 1.27.3+**（`go.mod` 支持自动管理工具链）。

```bash
# 运行全部测试（含桌面与 Android Material 3 UI、500 项虚拟化、GIF 编码与代理路由测试）
CGO_ENABLED=0 go test -v ./...

# 竞态检测
go test -race ./internal/...

# MyGo 响应式 UI 静态检查
go tool mygo vet .

# 无 cgo 交叉编译 Windows x64 安装包（NSIS）与可执行程序
go tool mygo build -platform windows/amd64

# 编译 Android APK（需要 Java 21、Android SDK API 36 与 NDK 27.3 LTS）
go tool mygo doctor
go tool mygo build -platform android/arm64
```

---

## 目录结构

```text
twitter-downloader/
├── main.go                       # 跨平台统一入口
├── platform_desktop.go           # Windows 无边框窗口、单实例唤起、剪贴板监听与系统对话框
├── platform_mobile.go            # Android/iOS 适配：MediaStore 相册、系统分享、MediaPlayer、震动与 KeepRunning
├── xsession_common.go            # 双端共享的 X GraphQL / 卡片 / VMAP 拦截脚本与提取逻辑
├── xsession_desktop.go           # 桌面端 Edge WebView2 X 登录会话与抓取器
├── xsession_mobile.go            # 安卓端 WebView X 登录会话、CookieManager、ProxyController 与抓取器
├── mygo.json                     # MyGo 应用清单（v2.3.1，含 Android 自适应图标与启动屏配置）
├── resources/
│   ├── icon.png                  # 1024×1024 应用主图标
│   └── android-icon-fg.png       # 1024×1024 Android Adaptive Icon 前景层
└── internal/
    ├── androidbridge/            # MyGo Android 原生 Kotlin 插件（Share Target、MediaStore、抽帧解码、WebView Worker）
    ├── netutil/                  # 动态代理路由（系统代理 / 自定义 HTTP & SOCKS5 / 直连 + CONNECT 桥）
    ├── config/                   # 原子写入 JSON 配置持久化
    ├── twitter/                  # 多源推文解析、GraphQL / VMAP / 卡片解析器与账号媒体抓取
    ├── gifconv/                  # 双端零 FFmpeg 原生 MP4 → GIF 转码引擎（Windows MF / Android MediaMetadataRetriever）
    ├── downloader/               # 并发下载队列、进度/速率统计与原子落盘
    └── app/                      # XFlow MyGo Native UI（桌面无边框界面 + Material Design 3 移动端界面）
```

---

## 免责声明

本项目仅供个人归档与技术学习研究使用。使用者需自行遵守 X (Twitter) 服务条款，并尊重原创作者的知识产权与隐私权益。
