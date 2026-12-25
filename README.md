# TikTokDownloader

本地抖音作品资源归档管理工具 — 将硬盘上的已下载媒体文件变成可浏览、可搜索的 Web 档案馆。

## 功能

- 🏠 **首页** — 按时间倒序的 Reel 浏览，所有设备自动进入放映室
- 🎲 **推荐** — 按随机顺序的 Reel 浏览，所有设备自动进入放映室
- 👥 **关注** — 进入时间线 Reel，不再渲染普通用户卡片网格
- 🎞️ **Reel 浏览** — 首页、推荐、关注、时间线和用户页统一使用短视频式 Reel，不再提供普通瀑布流
- 🖼️ **图片/视频灯箱** — 缩放、拖拽、左右切换
- 📺 **最新动态** — 全部用户作品按时间聚合为 Reel（旧页面 `/timeline`）
- 📅 **用户 Reel** — `/user/{uid}` 直接打开该用户的 Reel 作品
- ▶️ **作者主页** — Reel 内左滑/作者按钮打开作者信息和作品入口
- 🖥️ **桌面大屏 UI** — ≥1024px 使用左侧导航 rail，Reel 采用媒体列 + 信息栏布局；移动端保持底部导航
- ⚡ **媒体懒加载** — Reel 只预热当前与邻近媒体，远处资源释放；作者主页媒体按需加载
- 📱 **移动端适配** — 针对 HarmonyOS/华为浏览器、Android Chromium/WebView、iOS Safari/WebKit 使用能力检测和渐进增强
- 🎬 **短视频式预加载** — Reel 当前视频和下一条视频使用 `auto` 预热，上一条保留 metadata，远处媒体释放；移动网络与 Wi‑Fi 使用同等预加载策略
- ▶️ **自动连播** — 当前视频自然播放结束后自动切换到下一条 Reel，下一条尚未加载时先请求后续分页
- 🖼️ **首帧与缓冲反馈** — 支持 poster、首帧等待、缓冲、失败重试和后台暂停恢复
- 🔄 **自动扫描** — 启动时在后台扫描硬盘文件，支持定时更新与手动同步
- 📦 **单文件部署** — 前端资源编译时嵌入，无需额外文件

## 快速开始

### 1. 准备媒体文件

将下载的抖音作品按用户目录放置，命名规范：

```
{VolumeDir}/
├── UID123456789_张三丰_发布作品/
│   ├── 2024-01-15 20.30.45-视频-张三丰-这是一条测试视频.mp4
│   ├── 2024-01-15 20.30.45-图集-张三丰-春日照片_1.jpg
│   └── 2024-01-15 20.30.45-图集-张三丰-春日照片_2.webp
│
├── UID987654321_李四_发布作品/
│   └── 2024-05-20 14.30.00-图集-李四-夏日穿搭.jpg
│
└── ...
```

文件名格式：`YYYY-MM-DD HH.MM.SS-类型-昵称-描述[_序号].扩展名`

- 类型：`视频` / `图集` / `实况`
- 支持的扩展名：`.mp4`, `.mov`, `.jpg`, `.jpeg`, `.png`, `.webp`, `.gif`

#### 重复 UID 目录

同一个 UID 如果出现多个用户目录，扫描器不会合并文件，也不会随机选择。它会比较目录的**文件系统修改时间**，选择更新时间较新的目录，并打印 `WARN` 日志；如果时间相同，则按目录名字母序保留先出现的目录。最终用户列表仍按目录名排序。

例如：

```text
[scanner] WARN duplicate UID 123: ...; keeping newer directory "UID123_乙_发布作品"
```

这里的“更新时间”是目录的 filesystem mtime，不是文件名中的作品发布时间。若两个目录实际属于同一账号，建议人工检查并合并媒体后只保留一个目录。

### 2. 编译（可选）

如果已下载编译好的 `tikdownloader.exe`，跳过此步。

需要 Go 1.25+（以 `go.mod` 为准）。在仓库根目录执行：

```powershell
# Windows（PowerShell / cmd）
go build -o tikdownloader.exe .
```

```bash
# Linux / macOS
go build -o tikdownloader .
```

Windows 下也可以运行 `build.bat`，将 `windows/amd64` 与 `linux/amd64` 产物交叉编译到 `dist/`（脚本不会自动调用 UPX 压缩）。

### 3. 运行

**Windows（cmd）**

```bat
set VOLUME_DIR=D:\抖音下载
tikdownloader.exe
```

**Windows（PowerShell）**

```powershell
$env:VOLUME_DIR = 'D:\抖音下载'
.\tikdownloader.exe
```

**Linux / macOS**

```bash
export VOLUME_DIR=/path/to/downloads
./tikdownloader
```

**命令行参数**：

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `--volume-dir` | `$VOLUME_DIR` | 媒体文件根目录 |
| `--host` | `127.0.0.1`（或 `$HOST`） | HTTP 监听地址；默认仅本机可访问 |
| `--port` | `8080`（或 `$PORT`） | HTTP 服务端口 |
| `--scan-interval` | `30m` | 定时扫描间隔（`0` 禁用） |

命令行参数优先于同名环境变量。需要局域网访问时显式传入 `--host 0.0.0.0`（或设置 `HOST=0.0.0.0`）。

> **安全提示**：应用**没有内建身份认证或授权**。请勿直接暴露到不可信网络；局域网访问只应位于可信网络内，或部署在认证反向代理之后。媒体卷（`VOLUME_DIR`）只允许可信用户写入，不可信写入者可以篡改展示内容或诱导浏览器加载未预期媒体。

### 4. 打开浏览器

访问 `http://localhost:8080`。服务默认只监听回环地址 `127.0.0.1`。

### 外接机械硬盘与增量同步

启动、定时与手动同步默认按用户目录做增量：未变化目录只检查元数据，不枚举媒体文件，也不重写已有索引。同步日志分别记录重建、跳过、移除的用户数和各阶段耗时。如果批量还原过目录时间戳，或文件系统没有及时报告目录变化，可以在确认媒体卷已挂载后手动执行全量重建：

```bash
curl -fsS -X POST 'http://127.0.0.1:8080/api/sync?full=1'
```

用 USB 硬盘盒时，建议由系统服务明确依赖媒体卷挂载（例如 systemd 的 `RequiresMountsFor=`）。请勿在盘未挂载、路径只剩空目录时触发同步，否则程序会将该目录视为空归档。

## 页面导航

```
http://localhost:8080/
    │
    ├─ /               首页 · 时间排序 Reel
    ├─ /random         推荐 · 随机 Reel
    ├─ /following      关注 · 时间线 Reel
    ├─ /user/{uid}     用户作品 · 用户 Reel
    └─ /timeline       最新动态 · 时间线 Reel
```

移动端和桌面端都直接进入 Reel；移动端使用全屏纵向滑动，桌面端由 `desktop.css` 将每屏调整为媒体列 + 信息栏，并保留键盘、鼠标滚轮和作者主页操作。所有入口只保留一套 Reel 媒体生命周期，不再渲染普通用户网格或瀑布流。两端共用路由与数据，仅通过 CSS 媒体查询与 JS `matchMedia` 切换布局，不嗅探 UA。

## 技术架构

| 层 | 技术 |
|----|------|
| 后端 | Go 1.25 + Gin v1.12.0 + SQLite（纯 Go，无需 CGO） |
| 前端 | 原生 HTML/CSS/JS，零框架零依赖 |
| 懒加载 | IntersectionObserver + data-src |
| 嵌入 | `//go:embed` 编译时嵌入静态资源 |

详细架构见 [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)，跨浏览器 Reel 验收见 [`docs/HARMONYOS-REEL-CHECKLIST.md`](docs/HARMONYOS-REEL-CHECKLIST.md)。

### Reel 实现约定

所有页面（`/`、`/following`、`/random`、`/timeline`、`/user/{uid}`）当前只保留 Reel 浏览，不再同时渲染普通推荐瀑布流或用户网格。旧 WebView 不支持 `showModal()` 时会降级为固定层，并保留滚动锁、焦点恢复和键盘焦点循环。代码不使用 UA 判断，而是检测 `IntersectionObserver`、`AbortController`、`scrollend`、`scrollsnapchange`、`requestVideoFrameCallback` 等能力。

首页/关注/时间线 Reel 通过 `/api/timeline` 以 offset 分页加载时间倒序作品，推荐 Reel 使用 `/api/random` 的随机批次，用户 Reel 使用 `/api/users/:uid`。四类入口共享滑屏、预加载、作者主页与降级逻辑。媒体窗口遵循“当前 + 下一条 + 上一条轻量保留”的策略。当前和下一条视频都使用 `preload=auto`，移动网络不自动降级；图集只加载当前图片及邻图，距离较远的媒体移除 `src`。页面进入后台时暂停所有 Reel 视频，返回时只恢复当前 slide。

桌面端复用同一套 `#reel-overlay` 与 slide 结构：`web/css/desktop.css` 将每屏改为媒体左、信息右的放映室布局，作者主页改为居中 modal 与遮罩；桌面端也会自动打开 Reel，只通过布局调整媒体列和信息栏，不再展示普通信息流。

## API

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/users` | 用户列表 |
| GET | `/api/users/:uid` | 用户作品（分页） |
| GET | `/api/users/:uid/date-index` | 用户日期索引 |
| GET | `/api/random` | 推荐随机流 |
| GET | `/api/timeline` | 首页时间线（分页） |
| POST | `/api/sync` | 手动触发扫描 |
| GET / HEAD | `/media/:uid/:file` | 原始媒体文件（支持 Range） |

完整 API 文档见 [`docs/API.md`](docs/API.md)。

## 开发与验证

项目没有 npm、Webpack 或前端框架，`web/` 下的 HTML/CSS/JS 由 Go `//go:embed` 直接嵌入二进制。修改前端后不需要安装前端依赖，但必须完成脚本语法和 Go 回归：

```bash
node --check web/js/app.js
node --check web/js/media-utils.js
node --check web/js/lightbox.js
node --check web/js/reel.js
go test ./...
git diff --check
```

移动端交互改动还应使用 Chromium 和 WebKit 的窄屏视口验证，至少覆盖：

- 320/375px 视口无横向溢出
- Reel 图集横向单步切换、纵向单步切换
- 当前/下一条视频预加载和远处媒体释放
- 灯箱切换动画、关闭后焦点恢复
- 无 `IntersectionObserver`、无原生 dialog、`prefers-reduced-motion` 等降级路径


### Linux ARM64 构建

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -ldflags '-s -w' -o TikTokDownloader-HTML-linux-arm64 .
```

可选使用 UPX 压缩（压缩后必须执行 `upx -t`，并重新计算 SHA-256）：

```bash
upx --best --lzma TikTokDownloader-HTML-linux-arm64
upx -t TikTokDownloader-HTML-linux-arm64
sha256sum TikTokDownloader-HTML-linux-arm64
```

## 响应头、缓存与 CDN 预热

服务端对所有响应（含 404/405、跨源拒绝、500）统一设置 `X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`X-Frame-Options: DENY`、`Content-Security-Policy: frame-ancestors 'none'` 与 `Permissions-Policy: camera=(), microphone=(), geolocation=(), payment=(), usb=()`，不返回 `Server` 版本信息。CSP 只限制页面被嵌入，不限制内联脚本/样式。

CDN（如 EdgeOne）**完全遵循源站响应头**；本项目不调用 EdgeOne 管理 API，也无需在 CDN 侧另行配置缓存规则。缓存契约：

| 路径 | 成功响应 `Cache-Control` | 失败/错误响应 |
|------|--------------------------|---------------|
| `GET/HEAD /media/:uid/:file` | `public, max-age=31536000, immutable` | `private, no-store`（未登记、非法路径、文件缺失、非法 Range 416 等） |
| `/`、`/following`、`/user/:uid`、`/random`、`/timeline` | `public, max-age=60, stale-while-revalidate=300` | `private, no-store` |
| `/css/*`、`/js/*`、`/favicon.png` | `public, max-age=300, stale-while-revalidate=86400` | `private, no-store` |
| `/api/*`、`POST /api/sync` | `private, no-store` | `private, no-store` |

- 媒体 URL 含原始时间戳文件名，已登记媒体因此允许公共长期缓存；保留 `HEAD`、`Range`（`206`）、条件请求，不添加无意义的 `Vary`。**运维约束**：不要用同名文件覆盖已上线媒体；若必须覆盖，需先使 CDN 缓存失效（purge），否则一年 `immutable` 内可能继续返回旧内容。
- HTML/CSS/JS 的 URL 当前未做内容哈希，所以使用保守的公共 TTL（没有一年 `immutable`）。更新这些资源后，在旧 TTL / `stale-while-revalidate` 窗口内可能看到旧版本；需要立即生效时请 purge，或后续为资源 URL 增加版本/hash。
- API 响应包含用户/作品数据且无内建鉴权，保持 `private, no-store`，不应被 CDN 公共缓存。错误响应同样不缓存。
- 媒体来自网上下载的公开影像；服务本身无内建鉴权，暴露到公网前仍应只允许可信用户写入 `VOLUME_DIR`，并按需在反向代理/边界层限制访问。

### 本地预热脚本

[`scripts/preheat-cache.sh`](scripts/preheat-cache.sh) 使用本地 `sh` + `curl`（媒体模式另需 `python3`，不需要 `jq`）对真实 URL 发起 HTTP 请求，**不调用 EdgeOne API**。默认预热 HTML 与内嵌 CSS/JS/favicon：

```sh
scripts/preheat-cache.sh --base-url https://example.com
```

显式启用媒体预热（会对每个媒体 URL 真实发起 GET；大型媒体会消耗源站与 EdgeOne 流量，请确认后低峰执行）：

```sh
scripts/preheat-cache.sh --base-url https://example.com --media
# 或
BASE_URL=https://example.com PREHEAT_MEDIA=1 scripts/preheat-cache.sh
```

媒体预热先 GET `/api/users` 获取用户，对实际存在的 UID 预热 `/user/:uid` 页面，再按 `limit=100` 分页 GET `/api/users/:uid` 提取 `media[].url`，去重后逐个真实 GET。API 只用于发现 URL，**不是**缓存目标；其 `private, no-store` 响应不会也不应被公共缓存。脚本处理 BASE_URL 末尾斜杠、中文/百分号 URL、空用户/空页、分页 `has_more` 与重复 URL；任一请求失败会记录 `FAIL` 并以非零退出码结束。更多参数见 `scripts/preheat-cache.sh --help`。

## 文档

| 文档 | 说明 |
|------|------|
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | 项目架构、数据流、目录结构 |
| [`docs/API.md`](docs/API.md) | 全部 API 端点、参数、响应格式 |

## 环境变量

| 变量 | 说明 |
|------|------|
| `VOLUME_DIR` | 媒体文件根目录（必填，除非用 `--volume-dir`） |
| `DB_PATH` | SQLite 数据库文件路径（默认 `data.db`） |
| `HOST` | HTTP 监听地址（默认 `127.0.0.1`） |
| `PORT` | HTTP 服务端口（默认 `8080`） |

## 许可

MIT
