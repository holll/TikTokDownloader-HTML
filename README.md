# TikTokDownloader

本地抖音作品资源归档管理工具 — 将硬盘上的已下载媒体文件变成可浏览、可搜索的 Web 档案馆。

## 功能

- 📁 **总索引** — 用户卡片网格，支持搜索
- 🎞️ **瀑布流浏览** — 无限滚动加载作品
- 🖼️ **图片/视频灯箱** — 缩放、拖拽、左右切换
- 🎲 **随机推荐** — 发现任意作品
- 📺 **最新动态** — 全部用户作品按时间聚合
- 📅 **日期导航** — 用户作品页按日期跳转
- ▶️ **Reel 全屏浏览** — 随机推荐页全屏刷视频
- ⚡ **懒加载** — 列表项临近视口（约 200px）时才加载图片/视频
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

## 页面导航

```
http://localhost:8080/
    │
    ├─ /               总索引 · 用户卡片网格
    ├─ /user/{uid}     用户作品 · 瀑布流
    ├─ /random         随机推荐 · 瀑布流
    └─ /timeline        最新动态 · 全用户作品聚合
```

每页顶部均有导航栏，当前页高亮。

## 技术架构

| 层 | 技术 |
|----|------|
| 后端 | Go 1.25 + Gin v1.12.0 + SQLite（纯 Go，无需 CGO） |
| 前端 | 原生 HTML/CSS/JS，零框架零依赖 |
| 懒加载 | IntersectionObserver + data-src |
| 嵌入 | `//go:embed` 编译时嵌入静态资源 |

详细架构见 [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)。

## API

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/users` | 用户列表 |
| GET | `/api/users/:uid` | 用户作品（分页） |
| GET | `/api/users/:uid/date-index` | 用户日期索引 |
| GET | `/api/random` | 随机推荐 |
| GET | `/api/timeline` | 最新动态（分页） |
| POST | `/api/sync` | 手动触发扫描 |
| GET / HEAD | `/media/:uid/:file` | 原始媒体文件（支持 Range） |

完整 API 文档见 [`docs/API.md`](docs/API.md)。

## 响应头、缓存与 CDN 预热

服务端对所有响应（含 404/405、跨源拒绝、500）统一设置 `X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`X-Frame-Options: DENY`、`Content-Security-Policy: frame-ancestors 'none'` 与 `Permissions-Policy: camera=(), microphone=(), geolocation=(), payment=(), usb=()`，不返回 `Server` 版本信息。CSP 只限制页面被嵌入，不限制内联脚本/样式。

CDN（如 EdgeOne）**完全遵循源站响应头**；本项目不调用 EdgeOne 管理 API，也无需在 CDN 侧另行配置缓存规则。缓存契约：

| 路径 | 成功响应 `Cache-Control` | 失败/错误响应 |
|------|--------------------------|---------------|
| `GET/HEAD /media/:uid/:file` | `public, max-age=31536000, immutable` | `private, no-store`（未登记、非法路径、文件缺失、非法 Range 416 等） |
| `/`、`/user/:uid`、`/random`、`/timeline` | `public, max-age=60, stale-while-revalidate=300` | `private, no-store` |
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
