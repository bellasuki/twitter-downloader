# X / 推特视频 & GIF 下载器（MyGo Native UI）

基于 [MyGo](https://mygo.run/) (`v1.0.0-beta.12`) 构建的跨平台纯 Go 原生桌面应用：零 WebView、零 cgo、GPU 渲染原生界面，支持免登录解析下载 X / Twitter 视频、动图 GIF 与高清图片。

## 核心特性

- **纯 Go 原生 UI（Native UI）**：使用 MyGo `package ui` 编写，自带浅色/深色主题自适应、可拖拽分栏、系统目录选择对话框、文件定位与桌面完成通知。
- **多源免登录解析与自动容灾**：
  - 自动按 `FxTwitter → vxTwitter → Twitter Syndication API` 顺序容灾解析。
  - 支持 `x.com`、`twitter.com`、`mobile.twitter.com`、`fxtwitter.com`、`fixupx.com`、`vxtwitter.com`、`fixvx.com`、`t.co` 短链以及纯推文 ID。
  - 自动从多行/混杂文本中批量提取并去重链接。
- **多清晰度视频 & 多媒体 / 引用推文**：
  - 自动过滤 HLS 并解析各清晰度 MP4（4K / 1080p / 720p / 480p 等）与码率信息，支持默认清晰度与单条独立切换。
  - 自动提取多图、多视频、动图 GIF 以及**引用推文（Quote Tweet）**中的媒体（可一键开关筛选）。
- **真 GIF 调色板转码**：
  - Twitter/X 底层将 GIF 存储为无声 H.264 MP4；本应用既支持直接保存原画 `.mp4`，也支持调用本机 `ffmpeg` 使用 `palettegen` + `paletteuse` + Lanczos 缩放生成高质量无限循环的真 `.gif`（提供均衡 / 高画质 / 轻量三档预设）。
- **批量并发下载队列**：
  - 可调节 1 / 2 / 3 / 5 并发下载，支持实时字节进度条与速率显示、单任务取消 / 全部取消、失败重试、原子落盘（`.part`）与重名自动编号保护。

## 运行与构建

需要 **Go 1.27.3+**（项目 `go.mod` 会通过 Go toolchain 自动切换），无需 Node.js / Bun / cgo。

```bash
# 运行全部单元测试与无窗口 Native UI 测试
CGO_ENABLED=0 go test -v ./...

# 运行 MyGo 静态检查（含信号绑定与视图规范检查）
go tool mygo vet .

# 开发模式（热重载）
go tool mygo dev

# 构建本机发行包（输出至 build/）
go tool mygo build

# 跨平台构建（无需 cgo，任意系统均可交叉编译三端桌面应用）
go tool mygo build -platform darwin/universal,windows/amd64,linux/amd64
```

### 关于真 GIF 转码（可选依赖 `ffmpeg`）

若需将推特 GIF 转为标准 `.gif` 文件，请确保系统已安装 `ffmpeg`（程序会自动检测 `PATH` 及常见安装路径；未安装时仍可直接保存原始无声 `.mp4`）：

- **macOS**：`brew install ffmpeg`
- **Windows**：`winget install Gyan.FFmpeg`
- **Ubuntu / Debian**：`sudo apt install ffmpeg`

## 目录结构

```text
twitter-downloader/
├── main.go                       # MyGo 桌面窗口、原生菜单、系统对话框与通知绑定
├── main_test.go                  # 应用入口与无窗口视图测试
├── mygo.json                     # MyGo 应用元数据配置
└── internal/
    ├── twitter/                  # URL/批量提取、FxTwitter/vxTwitter/Syndication 多源解析
    ├── gifconv/                  # ffmpeg 自动发现与调色板优化 MP4 → GIF 转码
    ├── downloader/               # 并发下载队列、原子写入、进度/速率/取消/重试
    └── app/                      # MyGo Native UI 响应式状态模型、主题样式与视图
```
