# XFlow — 原生 X (Twitter) 视频、GIF 与图片下载器

[English](README.md) | **简体中文**

基于 [MyGo Native UI](https://mygo.run/)（`v1.0.0-beta.12`）构建的纯 Go 原生桌面下载器，专注 X (Twitter) 视频、动图 GIF 与高清图片的高效浏览与批量下载。

**零 cgo · Windows 内置免 FFmpeg GIF 引擎 · 支持 500+ 项视口虚拟化的账号媒体墙 · 内置 WebView2 一键登录 · Android 就绪架构**

---

## 核心特性

### 1. 内置一键登录 X 模式
- **免 F12、免手动提取 Cookie**：点击顶部 **登录 X** 即可弹出内置原生 Edge WebView2 官方登录窗口（支持账号密码、Google / Apple 授权登录与两步验证，并自动继承系统代理或自定义代理）。登录完成后自动关闭窗口并持久保存会话，下次启动免重复登录。
- **支持受限账号与完整历史抓取**：通过已登录会话被动捕获官方 GraphQL 响应（`UserByScreenName`、`UserMedia`、`TweetDetail`），无需硬编码易失效的 `queryId` 或签名算法。支持年龄限制/敏感账号、已关注的私密账号、多页深度翻页、HTTP 429 频控自动识别与游标保护，并在报错旁提供一键 **打开此 X 页面查看** 快捷入口。
- 账号管理弹窗底部同时保留可选折叠的手动导入 Cookie 备用入口（支持 `auth_token` / `ct0`、JSON 数组或 `cookies.txt`）。

### 2. Windows 零 FFmpeg 原生 MP4 → GIF 引擎
- **开箱即用，无需下载或配置 `ffmpeg.exe`**：
  - Windows 端直接调用系统原生 **Media Foundation**（`ui/video.NewReader`）解码 H.264 MP4 视频流，零外部二进制依赖。
  - 纯 Go 实现 YUV（`NV12`/`I420`，BT.601/BT.709/BT.2020）→ RGBA 转换、**255 色中位切分自适应调色板（Median-Cut）**、**Floyd-Steinberg 误差扩散抖动**与**帧间差异最小矩形裁剪压缩**，生成高画质、小体积标准 `.gif`。
  - 可在「设置」中切换：内置免 FFmpeg（推荐，自动兜底）/ 仅使用内置引擎 / 外部 FFmpeg。

### 3. 视口虚拟化账号媒体墙与应用内影院预览
- **低内存高性能虚拟化渲染（`ui.GridView` + `ui/netimage`）**：轻松浏览 500–2,000+ 条账号媒体；仅挂载当前可见行，封面自动请求 Twitter CDN `small` 缩略图并按 420px 缩放解码，内存缓存严格限定在 **128 MB LRU 上限**（256 MB 磁盘缓存），滚出视口自动取消下载并释放 GPU 纹理。
- **多维度筛选、排序与批量下载**：支持按类型（视频 / GIF / 图片）、时长（≤30s / 30s–2m / >2m）、实际可下载分辨率（≥720p / ≥1080p）与文案关键词实时过滤；支持按最新发布 / 最多点赞 / 最多播放 / 最长时长排序，并支持一键全选与批量加入队列。
- **应用内 GPU 原生预览**：点击任意媒体即可弹出深色影院级模态窗口，Windows 下调用原生 GPU 播放器（`ui.Video` / Media Foundation）流畅播放，支持进度条拖拽、静音切换、在线切换画质与 GIF 循环播放，在自定义 HTTP / SOCKS5 代理下自动通过本地回环代理无缝拉流预览。

### 4. 无边框现代桌面 UI 与高并发下载管理
- **自定义无边框桌面窗口**：48px 自绘一体化可拖拽标题栏与自定义最小化 / 最大化还原 / 关闭按钮，搭配 GPU 弹簧动效、矢量 SVG 图标以及浅色 / 深色 / 跟随系统自适应主题。
- **多源容灾推文解析**：`FxTwitter → vxTwitter → Twitter Syndication API → 登录态兜底`，支持 `x.com`、`twitter.com`、`fxtwitter`、`vxtwitter`、`fixupx`、`t.co` 短链及纯推文 ID，支持多行批量解析与引用推文媒体提取。
- **代理自适应与可靠下载队列**：通过 `mygo/netproxy` 自动识别 Windows WinHTTP / PAC / WPAD 系统代理，同时支持自定义 `HTTP` / `SOCKS5` 代理（含 WebView2 自动 CONNECT 代理桥接）与直连；支持 1–5 并发下载、`.part` 原子落盘、可选剪贴板链接嗅探与 `%APPDATA%\Twitter Downloader\config.json` 配置持久化。

### 5. Android 扩展就绪架构
- 核心业务包（`internal/twitter`、`internal/downloader`、`internal/gifconv`、`internal/netutil`、`internal/config`）均为 100% 零 cgo 纯 Go，桌面与移动端可直接复用。
- `internal/app` 在窗口宽度 `< 780dp` 时自动切换移动端三标签布局并适配 `SafeArea`，平台能力解耦于 `platform_desktop.go`、`xsession_desktop.go` 与 `platform_mobile.go`。

---

## 下载使用（Windows x64）

预编译发行包已发布在 [GitHub Releases](https://github.com/bellasuki/twitter-downloader/releases) 页面：

- **安装包（推荐）**：`twitter-downloader-setup-<version>-amd64.exe`
- **绿色便携包**：`twitter-downloader-<version>-windows-amd64-portable.zip`
- **单文件直跑版**：`XFlow-v<version>-windows-amd64.exe`

**运行环境**：Windows 10 / 11（64 位）。Windows 11 及绝大多数 Windows 10 系统已预装 Microsoft Edge WebView2 运行时（仅使用可选的「登录 X 模式」时需要）。

---

## 本地开发与构建

需要 **Go 1.27.3+**（`go.mod` 支持自动管理工具链）。

```bash
# 运行全部测试（含 Native UI、500 项虚拟化压测、分页、GIF 编码与代理路由测试）
CGO_ENABLED=0 go test -v ./...

# 竞态检测
go test -race ./internal/...

# MyGo 响应式 UI 静态检查
go tool mygo vet .

# 本地热重载运行
go tool mygo dev

# 无 cgo 交叉编译 Windows x64 安装包（NSIS）与可执行程序
go tool mygo build -platform windows/amd64
```

### Android 构建（后续移动端扩展）

```bash
go tool mygo doctor
go tool mygo dev -platform android
go tool mygo build -platform android
```

---

## 目录结构

```text
twitter-downloader/
├── main.go                       # 跨平台统一入口
├── platform_desktop.go           # Windows 无边框窗口控制、单实例唤起、剪贴板监听与系统对话框
├── xsession_desktop.go           # 原生 WebView2 X 登录会话、GraphQL 捕获、分页与诊断
├── platform_mobile.go            # 移动端平台适配（Android / iOS 分享与存储目录）
├── mygo.json                     # MyGo 应用清单（v2.1.3）
└── internal/
    ├── netutil/                  # 动态代理路由（WinHTTP 系统代理 / 自定义 HTTP & SOCKS5 / 直连 + CONNECT 桥）
    ├── config/                   # 原子写入 JSON 配置持久化
    ├── twitter/                  # 多源推文解析、GraphQL 解析器与账号媒体抓取
    ├── gifconv/                  # 零 FFmpeg 原生 MP4 → GIF 转码引擎及可选 FFmpeg 兜底
    ├── downloader/               # 并发下载队列、进度/速率统计与原子落盘
    └── app/                      # XFlow MyGo Native UI（虚拟化网格、netimage 缓存、预览弹窗、登录交互）
```

---

## 免责声明

本项目仅供个人归档与技术学习研究使用。使用者需自行遵守 X (Twitter) 服务条款，并尊重原创作者的知识产权与隐私权益。
