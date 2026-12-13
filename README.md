# XFlow — X / 推特视频 & GIF 下载器 v2.1（MyGo Native UI）

基于 [MyGo](https://mygo.run/) (`v1.0.0-beta.12`) 构建的纯 Go 原生应用（**零 cgo、Windows 免 ffmpeg、一键登录 X 账号**）：专注 Windows 桌面体验，同时保留响应式 UI 与平台解耦架构，便于后续直接打包 Android App。

## 核心特性

### 1. 傻瓜式一键登录 X 模式（v2.1 新增）
- **免 F12、免手动找 Cookie**：点击顶部「登录 X」直接弹出内置原生 Edge WebView2 官方登录窗（支持账号密码、Google/Apple 登录与 2FA，且自动继承系统代理或自定义 HTTP/SOCKS5 代理）；登录成功后**自动同步并关闭窗口**，下次启动自动保持登录态。
- **解锁敏感/受限账号与完整历史抓取**：登录后自动通过内置 X 会话捕获官方 GraphQL 媒体流（无需硬编码易失效的 `queryId` 或签名算法），支持年龄限制/敏感账号、私密关注账号、连续多页翻页以及受限推文链接兜底解析。
- 同步在账号管理弹窗底部保留折叠的「手动粘贴 Cookie（备用）」入口。

### 2. 零 `ffmpeg` 原生 MP4 → 真 `.gif` 引擎
- **开箱即用，无需下载或配置 `ffmpeg.exe`**：
  - Windows 端默认调用 MyGo 内置的 `ui/video.NewReader`（底层直连 Windows 系统自带的 **Media Foundation `mfreadwrite.dll`**，硬件/系统级解码 H.264 MP4，零外部依赖）。
  - 纯 Go 实现 YUV (`NV12`/`I420`, BT.601/BT.709/BT.2020) → RGBA 转换、**255 色中位切分自适应调色板（Median-Cut）**、**Floyd-Steinberg 误差扩散抖动**与**帧间差异最小矩形裁剪压缩**，生成高画质、小体积的标准 `.gif`。
  - 设置中保留「内置免 ffmpeg（推荐，自动兜底）/ 仅内置原生引擎 / 外部 ffmpeg」三档模式切换。

### 3. 按账号批量抓取媒体（预览 · 多维筛选 · 排序 · 批量下载）
- **免登录 / 登录双模式**：输入 `@handle`、用户名或主页链接，展示头像、认证徽章、粉丝数与总媒体数；单页抓取数提升至 80，顶部与底部均支持「加载下一页」与「连续多抓 3 页」。
- **响应式等宽 CSS Grid 网格**：宽屏 4 列 / 桌面 3 列 / 中屏 2 列 / 移动 1 列，末行孤立卡片始终保持单列等宽不拉伸。
- **多维筛选与排序**：按类型（全部 / 视频 / GIF / 图片）、时长（≤30s / 30s-2m / >2m）、实际可下载分辨率（≥720p / ≥1080p）、文案关键词即时过滤，并支持按最新发布 / 最多点赞 / 最多播放 / 最长时长排序。
- **应用内高清预览弹窗**：点击缩略图或「预览」弹出深色影院级模态窗口，Windows 下调用原生 GPU 视频播放器（`ui.Video` / Media Foundation）流畅播放，支持进度条拖拽、播放/暂停、静音、在线切换清晰度、GIF 循环播放，且在自定义 HTTP/SOCKS5 代理下自动通过本地回环代理无缝拉流预览。

### 4. 去原生标题栏的现代桌面 UI 与 GPU 弹簧动效
- **自定义无边框窗口**：隐藏 Windows 原生标题栏与系统按钮（`TitleBarHidden` + `HideWindowButtons`），保留 Windows 11 原生圆角、阴影、贴边分屏（Aero Snap）与缩放；顶部 48px 自绘一体化导航栏支持拖拽移动、双击最大化，以及自定义最小化 / 最大化还原 / 关闭按钮。
- **精细动效与交互反馈**：基于 `ui.Animate` 的 GPU 弹簧过渡（悬停上浮、按压缩放、卡片入场/退场位移、播放图标弹性放大、选中态发光高亮），配套内联矢量 SVG 图标与深邃黑 / 明亮白自适应双主题。

### 5. Windows 网络代理 & 核心下载能力
- **自动适配系统代理 + 自定义代理**：默认通过 `mygo/netproxy` 自动读取 Windows WinHTTP 系统代理（Clash / v2rayN / PAC / WPAD），也可在「设置」中一键切换自定义 `HTTP` / `SOCKS5` 代理或直连（自定义 SOCKS5 同时自动桥接至内置登录窗口）。
- **链接多源容灾解析**：`FxTwitter → vxTwitter → Twitter Syndication API → 登录态兜底`，支持 `x.com`、`twitter.com`、`fxtwitter`、`vxtwitter`、`fixupx`、`t.co` 短链及纯推文 ID，支持多行批量解析与引用推文提取。
- **并发队列与持久化**：支持 1 / 2 / 3 / 5 并发、进度/速率监控、取消/重试、`.part` 原子落盘、重名自动编号、可选剪贴板链接自动嗅探、单实例唤起，配置自动保存至 `%APPDATA%\Twitter Downloader\config.json`。

### 6. Android 扩展就绪架构
- 全部核心包（`internal/twitter`、`internal/downloader`、`internal/gifconv`、`internal/netutil`、`internal/config`）均为零 cgo 纯 Go，桌面与移动端 100% 复用。
- `internal/app` 具备响应式断点布局（`< 780dp` 自动切换移动端三标签布局并适配 `SafeArea`），平台能力解耦于 [platform_desktop.go](platform_desktop.go)、[xsession_desktop.go](xsession_desktop.go) 与 [platform_mobile.go](platform_mobile.go)。

---

## 开发与构建

需要 **Go 1.27.3+**（`go.mod` 自动管理工具链）。

```bash
# 运行全部测试（含 Native UI 桌面 + 账号抓取 + 预览 + 移动端测试）
CGO_ENABLED=0 go test -v ./...

# 竞态检测（核心逻辑包）
go test -race ./internal/netutil ./internal/config ./internal/twitter ./internal/gifconv ./internal/downloader

# MyGo 静态检查（信号绑定与视图规范）
go tool mygo vet .

# Windows 开发运行（热重载）
go tool mygo dev

# 构建 Windows 安装包（NSIS）+ 单文件绿色版（支持 Linux/macOS 无 cgo 交叉编译）
go tool mygo build -platform windows/amd64
```

### Android 后续构建（需安装 Android SDK + NDK）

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
├── platform_desktop.go           # Windows 无边框窗口、自定义标题栏控制、单实例、剪贴板监听、系统对话框
├── platform_mobile.go            # Android/iOS 移动端适配（Share / 应用存储目录）
├── mygo.json                     # MyGo 应用与 Android/桌面元数据（v2.0.0）
└── internal/
    ├── netutil/                  # 动态代理路由（Windows WinHTTP 系统代理 / 自定义 HTTP & SOCKS5 / 直连）
    ├── config/                   # 原子写入 JSON 配置持久化
    ├── twitter/                  # 推文多源解析 + 账号资料与分页媒体抓取（FxTwitter v2）
    ├── gifconv/                  # 零 ffmpeg 原生 MP4 → GIF 引擎（Media Foundation + 纯 Go 自适应调色板）及可选 ffmpeg 兜底
    ├── downloader/               # 并发下载队列、原子落盘、进度/取消/重试
    └── app/                      # XFlow v2.0 MyGo Native UI（无边框标题栏、账号抓取墙、影院预览弹窗、GPU 弹簧动效）
```
