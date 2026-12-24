# TikTokDownloader · 项目架构文档

> 生成日期：2026-07-03 · 版本：基于当前 HEAD

## 一、项目概述

TikTokDownloader（抖音下载器）是一个**本地抖音作品资源归档管理工具**。它扫描硬盘上按用户分组的已下载媒体文件目录，解析文件名中的元数据（时间、类型、描述等），将其索引到 SQLite 数据库，然后通过内嵌的 Web 服务器提供浏览、搜索、瀑布流展示等功能。

### 核心价值

- 将散落在磁盘上的抖音下载文件变成**可浏览、可搜索、可滑动**的 Web 档案馆
- 纯本地运行，无需任何外部 API 或云服务
- 静态网页 + JS 前端，零前端依赖（无 npm/webpack/CDN）
- 单文件可执行程序，分发简单

## 二、技术栈

| 层 | 技术 |
|----|------|
| 后端语言 | Go 1.25 |
| HTTP 框架 | Gin (github.com/gin-gonic/gin v1.12.0) |
| 数据库 | SQLite（modernc.org/sqlite — 纯 Go 实现，无需 CGO；WAL 模式） |
| 前端 | 纯 HTML + CSS + 原生 JS（ES6），零框架 |
| 资源嵌入 | `//go:embed`（编译时嵌入 web/ 目录） |
| 懒加载 | IntersectionObserver + data-src 延迟属性 |

## 三、目录结构

```
TikTokDownloader/
├── main.go                       # 入口：配置（默认监听 127.0.0.1，--host/HOST 覆盖）、路由、启动
├── go.mod / go.sum               # Go 模块依赖
├── build.bat                     # Windows 编译脚本
├── scripts/
│   └── preheat-cache.sh          # 本地 curl 缓存预热脚本（不调用 EdgeOne API）
├── data.db                       # SQLite 数据库（运行时生成）
├── tikdownloader.exe             # 编译产物
│
├── internal/
│   ├── models/
│   │   └── models.go             # 数据结构定义
│   │       MediaFile             — 解析后的单个媒体文件
│   │       Media                 — 作品内的一条媒体（图/视频）
│   │       Post                  — 一条作品（含多条 Media）
│   │       UserSummary           — 用户摘要（索引页）
│   │       UserDetail            — 用户详情（作品页 API 响应）
│   │       FeedResponse          — Feed 流（随机/时间线）响应
│   │       DateIndexItem         — 日期索引条目
│   │
│   ├── parser/
│   │   └── parser.go             # 文件名解析引擎
│   │       ParseFilename()       — 从文件名提取日期/类型/昵称/描述
│   │       CollectMediaFiles()   — 扫描目录下所有合法媒体文件
│   │       CollectMediaFilesChecked() — 带错误返回的媒体文件收集（同步流程实际使用）
│   │       GroupPosts()          — 按日期+描述+类型分组为 Post
│   │
│   ├── scanner/
│   │   └── scanner.go            # 用户目录扫描
│   │       ScanUsers()           — 遍历 VolumeDir 找到所有用户文件夹
│   │       userDirRe             — 正则: UID{id}_{nickname}_发布作品
│   │
│   ├── db/
│   │   └── db.go                 # 数据库操作层
│   │       Init()                — 初始化 + 建表迁移
│   │       ListUsers()           — 查询所有用户摘要
│   │       GetUserPosts()        — 按 UID 分页查询作品
│   │       GetTimelinePosts()    — 所有用户作品按时间聚合
│   │       GetRandomPosts()      — 随机抽取作品
│   │       GetDateIndex()         — 按日期统计（日期导航）
│   │       fetchPostsCore()      — 通用 post 行扫描
│   │       metasToPosts()        — postMeta → Post 转换
│   │       ReplaceUser/InsertPost/InsertMedia — 写入辅助
│   │       ClearAll()            — 清空数据
│   │       LogSync()             — 记录扫描日志
│   │
│   ├── sync/
│   │   └── sync.go               # 扫描同步流程
│   │       FullScan()            — 全量扫描 + 写入数据库
│   │       RunInitialSync()      — 读取 DB 空状态并记录日志，随后始终执行 FullScan
│   │
│   └── handler/
│       ├── api.go                # API Handler
│       │   ListUsers()           — GET /api/users
│       │   GetUserPosts()        — GET /api/users/:uid
│       │   GetRandomPosts()      — GET /api/random
│       │   GetDateIndex()         — GET /api/users/:uid/date-index
│       │   GetTimelinePosts()    — GET /api/timeline
│       │
│       ├── headers.go            # 全局安全响应头、缓存策略常量与默认 no-store
│       └── static.go             # 静态文件 & 媒体文件服务
│           ServeMedia()          — GET / HEAD /media/:uid/:file
│
├── web/
│   ├── index.html                # 总索引页（用户卡片网格）
│   ├── user.html                 # 用户作品页（瀑布流）
│   ├── random.html               # 随机推荐页（瀑布流 + 用户徽标）
│   ├── timeline.html             # 最新动态页（全部用户作品聚合）
│   │
│   ├── css/
│   │   ├── style.css             # 主样式（500+ 行）
│   │   ├── nav.css               # 导航栏样式
│   │   └── reel-fixes.css        # Reel 原生 dialog 样式
│   │
│   └── js/
│       ├── app.js                # 前端核心逻辑
│       │   fetchJSON             — API 请求封装
│       │   renderPostCard        — 用户页卡片
│       │   renderFeedPostCard    — Feed 页卡片（含用户徽标）
│       │   renderMediaGrid       — 媒体网格（图片/视频）
│       │   loadUsers/filterUsers — 索引页逻辑
│       │   loadUserPosts         — 用户作品瀑布流
│       │   loadRandomPosts       — 随机推荐加载
│       │   loadTimelinePosts     — 时间线加载
│       │   setupWaterfall        — 用户页瀑布流观察者
│       │   setupFeedWaterfall    — Feed 瀑布流观察者
│       │
│       │       toggleOrder            — 切换正序/倒序
│       │       loadDateIndex          — 加载日期索引
│       │       toggleDatePanel        — 展开/收起日期面板
│       │       resetAndLoad           — 跳转 + 重建瀑布流
│       │
│       ├── lazy-loader.js        # 懒加载引擎
│       │   initLazyLoad(root)    — IntersectionObserver 监控 data-src
│       │   observeLazy(container)— 手动追加元素
│       │
│       ├── lightbox.js           # 图片/视频灯箱
│       │   lbOpen()              — 打开灯箱
│       │   closeLightbox()       — 关闭
│       │   lbNavigate()          — 左右切换
│       │   支持：滚轮缩放、拖拽平移、双指捏合、左滑切换
│       │
│       └── reel.js               # 随机推荐页 Reel 全屏浏览
```

## 四、数据流

### 4.1 全链路：磁盘 → Web 浏览器

```
┌──────────┐    ┌───────────┐    ┌──────────┐    ┌───────────┐
│ 磁盘上的  │───→│  parser   │───→│  SQLite  │───→│  Gin API  │
│ 媒体文件  │    │ 文件名解析 │    │ 数据库   │    │  JSON     │
└──────────┘    └───────────┘    └──────────┘    └───────────┘
                                                       │
                  ┌────────────────────────────────────┘
                  ▼
            ┌───────────┐
            │ Web 前端   │
            │ 瀑布流展示 │
            └───────────┘
```

### 4.2 文件名格式

下载文件遵循固定命名规范（由 Python 下载脚本生成）：

```
YYYY-MM-DD HH.MM.SS-类型-昵称-描述[_序号].扩展名
```

示例：
```
2024-01-15 20.30.45-视频-张三丰-这是一条测试视频_1.mp4
2024-01-15 20.30.45-图集-李四-春日照片.jpg
2024-01-15 20.30.45-实况-王五-实况图_2.webp
```

解析字段：

| 字段 | 值 | 说明 |
|------|-----|------|
| datetime | `2024-01-15 20:30:45` | 作品发布时间 |
| type_cn | `视频` / `图集` / `实况` | 中文类型标签 |
| nickname | `张三丰` | 发布者昵称 |
| desc | `这是一条测试视频` | 作品描述 |
| part | `1` / `2` | 多图/混合媒体的序号 |
| ext | `.mp4` → `video`, `.jpg/.webp/.png` → `image` | 媒体类型 |

### 4.3 自动同步流程

```
程序启动
  │
  ├─→ 启动后台 goroutine：go sync.RunInitialSync(volumeDir)
  │     │
  │     ├─ 检查 DB 是否为空
  │     │    ├─ 是 → 日志“数据库为空，开始初始扫描...”
  │     │    └─ 否 → 日志“数据库已有数据，执行后台同步...”
  │     │
  │     └─ 两种情况都调用 FullScan，且在后台执行，不阻塞 HTTP 服务启动
  │           1. 扫描 VolumeDir → 找所有用户目录
  │           2. 遍历每个用户 → CollectMediaFilesChecked → ParseFilename
  │           3. GroupPosts：按 datetime+desc+type 聚合为 Post
  │           4. 单事务清空旧索引并写入新索引
  │           5. LogSync；任一步失败则回滚并保留旧索引
  │
  ├─→ 可选的定时扫描 goroutine（--scan-interval 30m，0 禁用）→ 到期调用 FullScan
  │
  └─→ POST /api/sync 手动触发 FullScan
```

启动扫描、定时扫描和手动同步共用同一把非阻塞锁（`sync.TryLock`）：同一时刻只运行一个 `FullScan`，并发调用者立即得到 `sync.ErrBusy`，手动接口将其映射为 `409 Conflict`。同一 UID 对应两个用户目录时，`ScanUsers` 因映射歧义返回错误，扫描拒绝执行并保留旧索引。数据库以 WAL 模式打开（`busy_timeout=5000`）。响应头与缓存契约见第六节；媒体仅在数据库中已登记时才提供，支持 `HEAD`/`Range`，非法或未登记请求统一返回 `404` 且为 `private, no-store`。

### 4.4 请求到响应链路（以用户页为例）

```
浏览器 GET /user/12345
  │
  ▼
main.go: r.GET("/user/:uid")
  → 返回 embed.FS 中的 web/user.html
  │
  ▼
前端 DOMContentLoaded → loadUserPosts()
  │
  ▼
GET /api/users/12345?offset=0&limit=20
  │
  ▼
handler.GetUserPosts → db.GetUserPosts
  │
  ├─ SELECT COUNT(*) FROM posts WHERE uid = '12345'
  ├─ SELECT nickname FROM users WHERE uid = '12345'
  ├─ SELECT * FROM posts WHERE uid = '12345' ORDER BY create_time DESC, id DESC LIMIT 20
  └─ SELECT * FROM media WHERE post_id IN (...) (批量回填)
  │
  ▼
响应 JSON → 前端 renderPostCard → innerHTML
  │
  ▼
IntersectionObserver 监控 sentinel → 滚动触发下一页
```

### 4.5 懒加载流程

```
页面渲染 HTML
  │
  ├─ <img data-src="/media/uid/file.jpg" loading="lazy">
  └─ <video data-src="/media/uid/file.mp4" preload="metadata">
  │
  ▼
initLazyLoad() / initLazyLoad(container)
  │
  ├─ querySelectorAll('[data-src]')
  └─ IntersectionObserver (rootMargin: 200px)
       │
       ▼
元素进入视口（提前 200px）
  │
  ▼
loadElement()
  ├─ img: data-src → src
  └─ video: data-src → src, 调用 el.load()
```

## 五、前端页面结构

### 5.1 页面概览

| 页面 | URL | 数据 API | 渲染函数 | 瀑布流 |
|------|-----|---------|---------|--------|
| 总索引 | `/` | `/api/users` | `renderUserCards` | 无 |
| 用户作品 | `/user/:uid` | `/api/users/:uid` | `renderPostCard` | offset 分页 |
| 随机推荐 | `/random` | `/api/random` | `renderFeedPostCard` | 随机批次 |
| 最新动态 | `/timeline` | `/api/timeline` | `renderFeedPostCard` | offset 分页 |

### 5.2 组件复用

```
┌─────────────────────────────────────────────┐
│               nav-bar (所有页面)             │
├─────────────────────────────────────────────┤
│                页面特有 header               │
├─────────────────────────────────────────────┤
│         posts-container (瀑布流)             │
│  ┌─ post-card ──────────────────────────┐  │
│  │  post-header  [时间 + 类型标签]       │  │
│  │  post-user    [@昵称] (feed 页专属)   │  │
│  │  post-desc    [高亮 #hashtag]         │  │
│  │  media-grid   [懒加载 img/video]      │  │
│  └──────────────────────────────────────┘  │
├─────────────────────────────────────────────┤
│            sentinel (瀑布流触发)             │
├─────────────────────────────────────────────┤
│              lightbox (图片/视频灯箱)         │
└─────────────────────────────────────────────┘
```

### 5.3 CSS 文件分工

| 文件 | 职责 |
|------|------|
| `style.css` | 全局重置、Post 卡片、Media 网格、Lightbox、用户卡片、搜索栏、响应式 |
| `nav.css` | 导航栏样式（独立文件便于所有页面共享） |

## 六、HTTP 响应头、缓存与 CDN 预热

`handler.SecurityHeaders` 作为最外层 `http.Handler` 包在 `http.CrossOriginProtection` 之外（见 `main.go` 的 `newHTTPHandler`），再进入 Gin。因此 Gin 路由响应、404/405、panic 恢复的 500，以及跨源 `POST /api/sync` 被跨源保护拒绝的 403，都经过同一层安全响应头与默认 `Cache-Control: private, no-store`。只有处理器确认响应成功后，才覆盖为公共缓存。

**安全响应头（所有响应）**：

| 头 | 值 |
|----|-----|
| `X-Content-Type-Options` | `nosniff` |
| `Referrer-Policy` | `no-referrer` |
| `X-Frame-Options` | `DENY` |
| `Content-Security-Policy` | `frame-ancestors 'none'`（只限制嵌入，不限制内联脚本/样式） |
| `Permissions-Policy` | `camera=(), microphone=(), geolocation=(), payment=(), usb=()` |
| `Server` | 不返回（不暴露软件/版本） |

**缓存契约**：

| 路径 | 成功响应 `Cache-Control` | 错误响应 |
|------|--------------------------|----------|
| `/media/:uid/:file` | `public, max-age=31536000, immutable` | `private, no-store`（未登记、非法路径、缺失、非法 Range 416 等） |
| `/`、`/user/:uid`、`/random`、`/timeline` | `public, max-age=60, stale-while-revalidate=300` | `private, no-store` |
| `/css/*`、`/js/*`、`/favicon.png` | `public, max-age=300, stale-while-revalidate=86400` | `private, no-store` |
| `/api/*`、`POST /api/sync` | `private, no-store` | `private, no-store` |

- 媒体来自网上下载的公开影像，用户已确认允许公共长期缓存；媒体 URL 含原始时间戳文件名。`mediaCacheWriter` 在 `http.ServeContent` 写出最终状态前按状态设置缓存头：`200`/`206`/`304` 为公共 `immutable`，`4xx/5xx` 为 `private, no-store`。`HEAD`、`Range`、条件请求与正确 MIME 保持不变，正常媒体响应不需要 `Vary`。
- HTML 与 CSS/JS 的 URL 当前未版本化，因此不能用一年 `immutable`，只使用短 TTL + `stale-while-revalidate`。更新内嵌资源后如需立即生效，应 purge CDN 或等待 TTL 窗口；后续可提出给资源 URL 增加版本/hash，但不在当前范围。
- API 响应含用户/作品数据和作者信息且无内建鉴权，保持 `private, no-store`，不应被 CDN 公共缓存；所有错误响应同样不缓存。
- EdgeOne 等 CDN **完全遵循源站响应头**；本项目不调用任何 EdgeOne 管理 API，文档不假设存在自动 purge 集成。
- 运维约束：不要用同名文件覆盖已上线媒体；如必须覆盖，需先手动 purge CDN 缓存，否则一年 `immutable` 内可能继续返回旧内容。同理，静态资源/HTML 更新后需要立即生效时也应 purge 或等待缓存窗口。
- 本地预热脚本 [`scripts/preheat-cache.sh`](../scripts/preheat-cache.sh) 使用 POSIX sh + `curl`（媒体模式另需 `python3`，无 jq 依赖）对真实 URL 发起 HTTP 请求，不调用 EdgeOne API。默认 GET `/`、`/random`、`/timeline` 与当前内嵌 CSS/JS/favicon，不假设固定 UID；只有 `--media` 或 `PREHEAT_MEDIA=1` 时才 GET `/api/users`，对实际发现的有效 UID 预热 `/user/:uid`，按 `limit=100` 分页 GET `/api/users/:uid` 提取 `media[].url`，去重后逐个真实 GET。API 调用仅用于发现 URL，不是缓存目标；大媒体预热会消耗源站与 EdgeOne 流量。脚本支持 `--base-url URL`、`BASE_URL`、`--media`、`--no-media`、`--help`，处理末尾斜杠、HTTP 错误、空用户/空页、分页 `has_more`、重复 URL 与中文/百分号 URL，失败时以非零退出码结束。

## 七、安全考量

| 点 | 措施 |
|----|------|
| 身份认证 | **无内建身份认证或授权**；局域网访问只允许位于可信网络或认证反向代理之后；媒体卷 `VOLUME_DIR` 只允许可信用户写入 |
| 监听地址 | 默认仅绑定回环地址 `127.0.0.1`；可用 `--host` / `HOST` 显式开放，非回环监听会记录警告 |
| 路径遍历 | 媒体 UID 必须为纯数字、文件名必须为单个文件名；在 `VolumeDir` 下用 `os.Root` 打开，拒绝符号链接与非普通文件；违规请求统一返回 `404` |
| 媒体访问范围 | 仅提供 `media` 表中已登记且属于该用户目录的文件，不回退到目录扫描；响应带 `X-Content-Type-Options: nosniff`，`Content-Type` 仅限媒体白名单 |
| 响应头与缓存 | 全局中间件设置 nosniff、Referrer-Policy、X-Frame-Options/CSP frame-ancestors、Permissions-Policy，默认 `private, no-store`，不返回 Server；成功媒体 `public, immutable`，API/错误不缓存 |
| CDN 与预热 | EdgeOne 遵循源站响应头；本地 `scripts/preheat-cache.sh` 用 curl 真实预热，不调用 EdgeOne API；同名覆盖媒体需 purge 或改名 |
| SQL 注入 | 全部使用参数化查询 `?` |
| 并发同步 | 启动/定时/手动的全量扫描通过锁串行化，手动接口遇忙返回 `409`，失败保留旧索引 |
| 前端渲染 | 所有用户内容（描述、昵称）均通过 `&gt;/&lt;` 转义 |

## 八、命名约定

- 用户目录：`UID{id}_{nickname}_发布作品`
- Post AwemeID：`{nickname}_{5位序号}`（如 `张三丰_00001`）
- 数据库 `create_time`：ISO 格式 `2024-01-15T00:00:00`
- 数据库 `create_time_display`：可读格式 `2024-01-15 00:00:00`
