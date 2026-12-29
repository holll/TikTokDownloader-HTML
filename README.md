# TikTokDownloader

本地抖音作品资源归档管理工具 — 将硬盘上的已下载媒体文件变成可浏览、可搜索的 Web 档案馆。

## 功能

- 🏠 **首页** — 按时间倒序的 Reel 浏览，所有设备自动进入放映室
- 🎲 **推荐** — 按随机顺序的 Reel 浏览，所有设备自动进入放映室
- 👥 **关注** — 搜索本地存档作者，点选后打开该作者的主页
- 🎞️ **Reel 浏览** — 首页、推荐、时间线和用户作品统一使用短视频式 Reel，不再提供普通瀑布流
- 🖼️ **图片/视频灯箱** — 缩放、拖拽、左右切换
- 📺 **最新动态** — 全部用户作品按时间聚合为 Reel（旧页面 `/timeline`）
- 📅 **用户 Reel** — `/user/{uid}` 直接打开该用户的 Reel 作品
- ▶️ **作者主页** — Reel 内左滑/作者按钮打开作者信息和作品入口
- 🖥️ **桌面大屏 UI** — ≥1024px 时采用左侧媒体、右侧信息栏布局，和移动端共用底部导航
- ⚡ **媒体懒加载** — Reel 只预热当前与邻近媒体，远处资源释放；作者主页媒体按需加载
- 📱 **移动端适配** — 针对 HarmonyOS/华为浏览器、Android Chromium/WebView、iOS Safari/WebKit 使用能力检测和渐进增强
- 🎬 **短视频式预加载** — Reel 当前视频和下一条视频使用 `auto` 预热，上一条保留 metadata，远处媒体释放；移动网络与 Wi‑Fi 使用同等预加载策略
- ▶️ **自动连播** — 默认在当前视频播完后切换到下一条 Reel，必要时先加载下一页；关闭后当前视频原地循环，不显示重播提示
- 🖼️ **首帧与缓冲反馈** — 支持 poster、首帧等待、缓冲、失败重试和后台暂停恢复
- 🔄 **自动扫描** — 启动时在后台扫描硬盘文件，支持定时更新与手动同步
- 📦 **单文件部署** — 前端资源编译时嵌入，无需额外文件

## 浏览操作

- 上下滑动切换作品，左右滑动翻图。单击画面暂停或继续，拖动底部进度条定位。桌面端也可用方向键和空格。
- 双击画面加入喜欢，或点右侧心形、星形切换喜欢和收藏。底栏可打开这两个列表。标记和作品信息只保存在当前站点的浏览器存储中，不复制媒体、不写入账号；清除站点数据会清除标记。
- 分享的是当前视频或图集当前图片的原始链接，接收方需要能访问同一服务。分享不会上传文件或开启外部访问。
- 点头像或昵称查看作者主页。点作品打开灯箱，点「播放全部」进入该作者的作品流。左上角菜单可调整自动连播和静音。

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

#### 与 Python 下载器联用

把 `--volume-dir` 指向下载器的媒体根目录（默认 `Volume/Download/`），不要指向单个 `UID…_发布作品/` 目录。下载器应使用默认文件命名、扁平目录（`folder_mode: false`）。两端使用各自的 SQLite 文件。

扫描会导入同目录的可选 `profile.json`（`schema_version: 1`，`platform: douyin`，`uid` 必须匹配目录）；旧归档没有资料文件也可照常浏览。作者面板显示昵称、抖音号、签名及已归档的获赞、关注和粉丝数；头像优先由浏览器直接加载有效的 HTTPS `avatar_url`，失败时使用本地回退，不由 Go 服务代理。`<视频文件名去掉扩展名>.cover.<图片扩展名>` 和 `<视频文件名去掉扩展名>.motion.webp` 分别是静态和动态封面，按完整文件名配对，不计入作品媒体数量。覆盖资料应使用原子替换，以便增量同步发现；服务账号需能读取资料文件。若同一目录的资料暂时读不到，同步会保留上次成功读取的资料，并在下一轮重试。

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
# Linux / macOS（写入版本及 UTC 构建时间）
sh scripts/build.sh tikdownloader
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

> **安全提示**：普通浏览和媒体接口**没有访问认证**，只有启用后的管理后台和手动扫描接口要求管理员认证。请勿直接暴露源站到不可信网络。`VOLUME_DIR` 只允许可信用户写入。

### 4. 打开浏览器

访问 `http://localhost:8080`。服务默认只监听回环地址 `127.0.0.1`。

### 外接机械硬盘与增量同步

启动、定时与手动同步默认按用户目录做增量：未变化目录只检查元数据，不枚举媒体文件，也不重写已有索引。同步日志分别记录重建、跳过、移除的用户数和各阶段耗时。如果批量还原过目录时间戳，或文件系统没有及时报告目录变化，确认媒体卷已挂载后可在[管理员后台](#管理员后台)选择「全量重建选项」。

用 USB 硬盘盒时，建议由系统服务明确依赖媒体卷挂载（例如 systemd 的 `RequiresMountsFor=`）。请勿在盘未挂载、路径只剩空目录时触发同步，否则程序会将该目录视为空归档。

收到 `SIGTERM` 或 `Ctrl+C` 后，服务停止接收新请求，取消后台扫描和预热，并在最多 10 秒内等待既有 HTTP 请求与后台任务收尾。正常收尾后关闭 SQLite；超出期限则记录错误并退出。

## 管理员后台

默认关闭。公开页面不会显示入口；启用后只在指定地址访问。下面是服务启动时的环境变量示例：

```bash
export ADMIN_PATH='/_archive-ops'            # 示例；可换成自己的单段 /_ 路径
export ADMIN_PASSWORD='请设置至少 8 位的管理员密码'
export ADMIN_CDN_ORIGIN='https://cdn.example.com' # 可选；只填 CDN 源地址，不带路径或查询参数
```

重启服务，直接打开 `http://127.0.0.1:8080/_archive-ops/`，页面会显示自定义密码登录表单，不使用浏览器原生 Basic 认证。系统只有一个管理员账号，不需要填写用户名；密码至少 8 位。建议通过 SSH 隧道访问本机管理页，或用保留原始 Host 的可信 HTTPS 反向代理；在公网 CDN 上阻断管理路径和 `/api/sync`，不要只靠隐藏路径。口令用权限受限的环境变量文件管理，不要放进 URL、前端或 Git。管理页面和接口均不缓存。后台登录状态只在专用路径下有效，点击「退出登录」会同时撤销服务端会话；重启服务后需重新登录。

- **任务配置**：可修改定时扫描间隔、自动预热间隔和每批 URL 上限；保存后立即生效并写入 SQLite。未保存过时，扫描间隔来自 `--scan-interval`（后台启用时按分钟向上取整、最大 7 天）；后台关闭后仍按原命令行配置。监听地址、媒体盘、数据库位置、管理口令和 CDN 源地址不可在网页上修改。
- **手动扫描**：提供增量扫描和全量重建，任务在后台运行，可刷新查看状态。原 `/api/sync` 仍可供脚本调用，但后台未开启时返回 `404`，启用时须认证并带专用请求头。下面命令会交互提示输入口令：

  ```bash
  curl -fsS -H "Authorization: Bearer $ADMIN_PASSWORD" -H 'X-Archive-CLI: 1' -X POST 'http://127.0.0.1:8080/api/sync?full=1'
  ```

- **CDN 预热**：只处理 SQLite 已登记的 `/media/*`，不请求 API、页面、静态资源或头像。普通 GET 完整读取媒体，不跟随重定向，不发送管理员凭据；仅完整收到允许公开缓存的 `200` 图片/视频才记为成功，并从成功时起 **7×24 小时内不重复预热**。失败的 URL 至少 1 小时后再试，`429`/`503` 会提前结束当前批次。完成记录按 CDN 源与 URL 存入 SQLite，服务重启、索引重建后仍保留。
- 自动预热默认关闭，配置 CDN 后可先用「预热下一批」小规模验证，再填自动预热间隔。每次只处理一批到期 URL；若期望覆盖全库，须按媒体数量和带宽设置足够的批次数。例：12 万个 URL 每 7 天至少需完成约 715 个/小时；每批 100 个、每 5 分钟一批只是理论上限 1200 个/小时，耗时较长的批次不会重叠。预热会真实消耗流量，不代表所有边缘节点都已命中，请在实际 CDN 上验证命中响应头。请用单个服务进程运行预热；下面的独立脚本不共享后台的 7 天记录。

## 页面导航

```
http://localhost:8080/
    │
    ├─ /               首页 · 时间排序 Reel
    ├─ /random         推荐 · 随机 Reel
    ├─ /following      关注 · 本地存档作者入口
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

详细架构见 [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)，Reel 前端踩坑与跨浏览器验收经验见 [`docs/TECHNICAL-ROUTE.md`](docs/TECHNICAL-ROUTE.md)。

### Reel 实现约定

关注页只加载可搜索的本地作者目录，点选后直接打开作者主页（`/user/{uid}?view=profile`），不在背后启动 Reel。作品浏览页（`/`、`/random`、`/timeline`、`/user/{uid}`）只保留 Reel，不再同时渲染普通推荐瀑布流。旧 WebView 不支持 `showModal()` 时会降级为固定层，并保留滚动锁、焦点恢复和键盘焦点循环。代码不使用 UA 判断，而是检测 `IntersectionObserver`、`AbortController`、`scrollend`、`scrollsnapchange`、`requestVideoFrameCallback` 等能力。

首页和时间线 Reel 通过 `/api/timeline` 以 offset 分页加载时间倒序作品，推荐 Reel 使用 `/api/random` 的随机批次，用户 Reel 使用 `/api/users/:uid`。这些入口共享滑屏、预加载、作者主页与降级逻辑。媒体窗口遵循“当前 + 下一条 + 上一条轻量保留”的策略。当前和下一条视频都使用 `preload=auto`，移动网络不自动降级；图集只加载当前图片及邻图，距离较远的媒体移除 `src`。页面进入后台时暂停所有 Reel 视频，返回时只恢复当前 slide。

Reel 默认使用普通内嵌 `<video>` 播放，视频保持 `playsinline`，不调用原生全屏；自定义进度条、静音和操作栏由网页提供。当前和下一条视频使用 `preload=auto`，上一条保留轻量 metadata，远处媒体释放。

## API

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/version` | 当前运行二进制的版本、UTC 构建时间和可用的 Git 信息 |
| GET | `/api/users` | 用户列表 |
| GET | `/api/users/:uid` | 用户作品（分页）与可选 `profile`；视频媒体可能含 `poster` 和 `animated_cover_url` |
| GET | `/api/users/:uid/date-index` | 用户日期索引 |
| GET | `/api/random` | 推荐随机流 |
| GET | `/api/timeline` | 首页时间线（分页） |
| POST | `/api/sync` | 手动扫描（管理员认证 + `X-Archive-CLI: 1`） |
| GET / HEAD | `/media/:uid/:file` | 原始媒体文件（支持 Range） |

完整 API 文档见 [`docs/API.md`](docs/API.md)。

## 开发与验证

项目没有 npm、Webpack 或前端框架，`web/` 下的 HTML/CSS/JS 由 Go `//go:embed` 直接嵌入二进制。修改前端后不需要安装前端依赖，但必须完成脚本语法和 Go 回归：

```bash
node --check web/js/app.js
node --check web/js/media-utils.js
node --check web/js/lightbox.js
node --check web/js/following.js
node --check web/js/reel-controls.js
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
  sh scripts/build.sh TikTokDownloader-HTML-linux-arm64
```

替换二进制并重启服务后，访问 `http://127.0.0.1:8080/api/version`（或站点的同路径）核对运行版本。GitHub 标签构建使用标签作为版本号，本地脚本使用 Git 描述，也可通过 `BUILD_VERSION` 指定。普通 `go build` 未注入构建时间时，接口会返回 `build_time: null`。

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
| [`docs/TECHNICAL-ROUTE.md`](docs/TECHNICAL-ROUTE.md) | 前端踩坑经验：华为 Reel、移动端几何、图集、连播、进度条与 CSS 排障 |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | 项目架构、数据流、目录结构 |
| [`docs/API.md`](docs/API.md) | 全部 API 端点、参数、响应格式 |

## 环境变量

| 变量 | 说明 |
|------|------|
| `VOLUME_DIR` | 媒体文件根目录（必填，除非用 `--volume-dir`） |
| `VOLUME_MARKER` | 可选媒体卷 ID；启用后必须与媒体根目录下 `.tikdownloader-volume` 的单行内容一致 |
| `DB_PATH` | SQLite 数据库文件路径（默认 `data.db`） |
| `HOST` | HTTP 监听地址（默认 `127.0.0.1`） |
| `PORT` | HTTP 服务端口（默认 `8080`） |
| `SCAN_INTERVAL` | 定时扫描间隔（Go duration，如 `30m`、`0`；命令行 `--scan-interval` 优先） |
| `REEL_DEBUG` | 默认关闭；设为 `1` 后，Reel 页面可通过 URL 参数 `reel_debug=1` 显示只读诊断浮窗 |
| `ADMIN_PATH` | 管理后台专用路径；与 `ADMIN_PASSWORD` 同时设置才启用 |
| `ADMIN_PASSWORD` | 管理后台登录密码，至少 8 字符；浏览器使用 HTML 密码登录表单，不使用 Basic 认证 |
| `ADMIN_TOKEN` | `ADMIN_PASSWORD` 的临时兼容别名，建议迁移后删除 |
| `ADMIN_CDN_ORIGIN` | 管理后台预热使用的 HTTPS CDN 源地址（可选） |

管理员后台的 systemd 示例和配置模板见 [`deploy/tikdownloader.service`](deploy/tikdownloader.service) 与 [`deploy/tikdownloader.env.example`](deploy/tikdownloader.env.example)。推荐将真实配置保存到 `/etc/tikdownloader/tikdownloader.env`，并设置 `root:root`、权限 `0600`：

```bash
sudo install -d -m 0750 /etc/tikdownloader
sudo install -o root -g root -m 0600 deploy/tikdownloader.env.example /etc/tikdownloader/tikdownloader.env
sudoedit /etc/tikdownloader/tikdownloader.env
sudo install -m 0644 deploy/tikdownloader.service /etc/systemd/system/tikdownloader.service
sudo systemctl daemon-reload
sudo systemctl enable --now tikdownloader.service
```

该 unit 不再把媒体目录、监听地址、端口、扫描周期或管理员口令写在 `ExecStart` 中，全部从 `EnvironmentFile` 读取。修改配置后执行 `sudo systemctl restart tikdownloader`。`ADMIN_PASSWORD` 不要提交仓库；如果不需要后台，删除 `ADMIN_PATH` 和 `ADMIN_PASSWORD` 两行即可关闭。

### 外接媒体盘掉线保护

在 N1 等使用外接媒体盘的设备上，建议设置 `VOLUME_MARKER`。先用 `findmnt` 确认媒体根目录确实位于预期的硬盘，再在**实际挂载的盘内**创建标记文件。不要在未挂载时创建，也不要把同一标记复制到裸挂载点或其他盘。

```sh
findmnt --target /mnt/wd_red/TikTokDownloader
# 确认输出的 SOURCE 是媒体盘后，才执行下一条：
printf '%s\n' 'n1-archive' | sudo tee /mnt/wd_red/TikTokDownloader/.tikdownloader-volume >/dev/null
```

在 systemd 环境配置中加入 `VOLUME_MARKER=n1-archive` 并重启服务。标记必须是小型普通文件，不可用符号链接；ID 为单行，去掉首尾空白后最多 128 字节。不设置或留空时沿用原行为。

启用后，启动、定时、手动扫描以及全量重建都会校验标记。扫描中若发现媒体根目录被替换或标记失效，会放弃本次更新并保留原索引；后台显示「已阻止」，CLI 收到 HTTP 503，服务日志会给出原因。已入库的目录和作品仍可查询，但离线期间媒体本身可能无法播放。重新挂载正确的盘后，手动扫描或等待下一个周期即可恢复，不必重新启动服务。标记正确的空归档仍然可以正常同步。

### Reel 真机诊断

在现有的 `/etc/tikdownloader/tikdownloader.env` 中设置 `REEL_DEBUG=1`，执行 `sudo systemctl restart tikdownloader`，然后在手机浏览器打开 `/?reel_debug=1`。已有查询参数时用 `&reel_debug=1` 追加，例如 `/user/123?view=reel&reel_debug=1`。浮窗显示当前作品、视口、安全区、媒体画面估算范围和底栏重叠量，只在页面本地测量，不上传数据。未附参数的访问不加载浮窗；要关闭该能力，删除该配置或改回 `REEL_DEBUG=0` 并重启。

MIT
