# X / 推特视频 & GIF 下载器（MyGo Native UI）

基于 [MyGo](https://mygo.run/) (`v1.0.0-beta.12`) 构建的纯 Go 原生应用：**专注 Windows 桌面体验，同时采用响应式 UI 与平台解耦架构，便于后续直接扩展 Android App**。

## 核心特性

### Windows 桌面优先体验
- **自动适配 Windows 系统代理 + 自定义代理**：
  - 默认通过 `mygo/netproxy` 自动读取 Windows WinHTTP 系统代理（支持 Clash / v2rayN / PAC / WPAD），也支持在「设置」中一键切换自定义 `HTTP` / `SOCKS5` 代理或直连，无需重启立即生效。
- **静默 `ffmpeg` 真 GIF 转码与自动寻址**：
  - 自动检索程序同级目录（便携版旁置 `ffmpeg.exe`）、`PATH`、WinGet (`Gyan.FFmpeg`)、Scoop、Chocolatey 与 `C:\ffmpeg\bin`，并支持在设置中手动选择 `ffmpeg.exe`。
  - Windows 下通过 `HideWindow` 静默调用 `ffmpeg.exe`，转码 GIF 时不会弹出黑色命令行窗口。
- **设置持久化与原生体验**：
  - 自动保存保存目录、代理配置、清晰度、GIF 规格、并发数、主题与剪贴板嗅探开关到 `%APPDATA%\Twitter Downloader\config.json`。
  - 单实例防多开（再次打开或命令行传入推文链接时自动唤起已有窗口并解析）。
  - 支持可选的**剪贴板自动嗅探**（复制推特链接时自动捕获填入）、系统目录选择、资源管理器定位文件、桌面完成通知、浅色/深色主题无白屏启动。

### 核心下载能力
- **多源免登录解析与自动容灾**：`FxTwitter → vxTwitter → Twitter Syndication API`，支持 `x.com`、`twitter.com`、`fxtwitter`、`vxtwitter`、`fixupx`、`fixvx`、`t.co` 短链及纯推文 ID，支持多行批量提取去重。
- **多清晰度视频 & 多媒体 / 引用推文**：自动过滤 HLS，支持 4K / 1080p / 720p / 480p 独立切换；支持视频、GIF、高清原图与引用推文媒体提取。
- **并发队列**：可调 1 / 2 / 3 / 5 并发，实时进度条/速率、单任务取消/重试、`.part` 原子落盘与重名自动编号。

### Android 扩展就绪架构
- 全部业务逻辑（`internal/twitter`、`internal/downloader`、`internal/gifconv`、`internal/netutil`、`internal/config`）均为零 cgo 纯 Go，桌面与移动端 100% 复用。
- `internal/app` 界面已支持**响应式自适应布局**：宽屏（`>= 780dp`，Windows 桌面）为左右分栏；窄屏（`< 780dp`，Android 手机）自动切换为「已解析媒体 / 下载队列」标签页布局并适配 `SafeArea` 安全区。
- 平台适配已通过构建标签解耦为 [platform_desktop.go](platform_desktop.go)（Windows / macOS / Linux）与 [platform_mobile.go](platform_mobile.go)（Android / iOS，已对接 `mygo.Share` 与应用目录）。

---

## 开发与构建

需要 **Go 1.27.3+**（`go.mod` 自动切换工具链）。

### Windows 构建（可在 Windows 或 Linux/macOS 无 cgo 交叉编译）

```bash
# 运行全部测试（含无窗口 Native UI 桌面 + 移动端布局测试）
CGO_ENABLED=0 go test -v ./...

# MyGo 静态检查（信号绑定与视图规范）
go tool mygo vet .

# Windows 开发运行（热重载）
go tool mygo dev

# 构建 Windows 安装包（NSIS）+ 单文件绿色版
go tool mygo build -platform windows/amd64
```

### Android 后续构建（需安装 Android Studio SDK + NDK）

```bash
go tool mygo doctor                  # 检查 ANDROID_HOME / NDK / JDK
go tool mygo dev -platform android   # 部署到真机或模拟器热重载调试
go tool mygo build -platform android # 打包 .apk 与 .aab
```

### Windows 安装 `ffmpeg`（用于真 `.gif` 转码）

```powershell
winget install Gyan.FFmpeg
```

或将下载好的 `ffmpeg.exe` 直接放在 `Twitter Downloader.exe` 同级目录下即可自动识别。

---

## 目录结构

```text
twitter-downloader/
├── main.go                       # 跨平台统一入口
├── platform_desktop.go           # Windows/桌面端单实例、系统对话框、剪贴板监听、原生菜单
├── platform_mobile.go            # Android/iOS 移动端平台适配（Share / 应用存储目录）
├── mygo.json                     # MyGo 应用与 Android/桌面元数据配置
└── internal/
    ├── netutil/                  # 动态代理路由（Windows WinHTTP 系统代理 / 自定义 HTTP & SOCKS5 / 直连）
    ├── config/                   # 原子写入 JSON 配置持久化
    ├── twitter/                  # URL 批量解析、FxTwitter / vxTwitter / Syndication 多源提取
    ├── gifconv/                  # ffmpeg 自动发现、Windows 静默调用、调色板优化 MP4 → GIF
    ├── downloader/               # 并发下载队列、原子落盘、进度/取消/重试
    └── app/                      # MyGo Native UI 响应式视图（桌面分栏 + 移动标签页 + 设置弹窗）
```
