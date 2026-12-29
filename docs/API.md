# TikTokDownloader · API 文档

> 版本：1.0 · 日期：2026-07-03

## 概览

所有 API 端点返回 `Content-Type: application/json`。基础 URL 为 `http://{host}:{port}`，服务默认只监听回环地址，地址为 `http://127.0.0.1:8080`（可用 `--host` / `HOST` 覆盖）。应用无内建身份认证或授权；局域网访问仅限可信网络或认证反向代理之后，媒体卷只允许可信用户写入。所有响应（含 403/404/405/500 与跨源拒绝）统一带安全响应头，且默认 `Cache-Control: private, no-store`；仅成功页面、静态资源与已登记媒体按第 10 节契约覆盖为公共缓存。

分页类端点统一接受以下查询参数：

| 参数 | 类型 | 默认值 | 范围 | 说明 |
|------|------|--------|------|------|
| `offset` | int | `0` | ≥0 | 偏移量（跳过前 N 条） |
| `limit` | int | `20` | 1-100 | 每页返回条数；`0` 采用默认值 `20`，大于 100 截断为 100 |

`offset` 为负数、溢出或不是整数，以及 `limit` 为负数、溢出或不是整数时，返回 `400`；仅 `limit=0` 采用默认值 `20`。当前媒体文件接口不是 JSON API，见第 6 节。

---

## 版本诊断

### `GET /api/version`

返回当前提供 HTTP 响应的二进制版本，不读取归档或数据库，也不会请求 GitHub。响应带 `Cache-Control: private, no-store`。如果 CDN 有强制缓存规则，应对该路径设置绕过缓存，以免看到旧实例的版本。

```json
{
  "version": "v1.2.1",
  "build_time": "2026-12-27T03:25:00Z",
  "commit": "03df6fd228640287e8a52ff935cc82e116154781",
  "dirty": false
}
```

- `version`：发布构建的 Git 标签，或本地构建描述；未注入时为 `dev`。
- `build_time`：UTC RFC 3339 构建时间。普通 `go build` 未注入时为 `null`，不会以提交时间或服务启动时间代替。
- `commit`、`dirty`：Go 编译器记录的提交 ID 和工作树是否有未提交改动；没有 Git 元数据时省略。

---

## 1. 用户列表

### `GET /api/users`

返回所有用户的基本信息（昵称、作品数、可选 CDN 头像和首图缩略图）。

**请求参数**：无

**响应示例**：

```json
[
  {
    "uid": "123456789",
    "nickname": "张三丰",
    "post_count": 42,
    "first_thumb": "/media/123456789/2024-01-15%2020.30.45-%E5%9B%BE%E9%9B%86-%E5%BC%A0%E4%B8%89%E4%B8%B0-%E6%98%A5%E6%97%A5%E7%85%A7%E7%89%87.jpg"
  },
  {
    "uid": "987654321",
    "nickname": "李四",
    "post_count": 15
  }
]
```

**响应字段**：

| 字段 | 类型 | 说明 |
|------|------|------|
| `uid` | string | 用户 UID |
| `nickname` | string | 昵称 |
| `post_count` | int | 作品总数 |
| `avatar_url` | string? | 来自归档 `profile.json` 的 HTTPS 头像 CDN URL，由浏览器直连 |
| `first_thumb` | string? | 首张图片缩略图 URL（可缺省，关注页头像缺失或加载失败时用作回退） |

---

## 2. 用户作品

### `GET /api/users/:uid`

返回指定用户的已发布作品列表，默认最新在前。支持分页和排序方向切换。**未知 UID 不返回 404**，仍返回 `200`，`nickname` 回退为请求的 `uid`，`posts` 为空数组，`total` 为 `0`，`has_more` 为 `false`。

**路径参数**：

| 参数 | 说明 |
|------|------|
| `uid` | 用户 UID |

**查询参数**：

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `offset` | 0 | 偏移量 |
| `limit` | 20 | 每页条数（最大 100） |
| `order` | `desc` | 排序方向：`desc`（最新在前）或 `asc`（最早在前） |

**响应示例**：

```json
{
  "uid": "123456789",
  "nickname": "张三丰",
  "posts": [
    {
      "aweme_id": "张三丰_00001",
      "create_time": "2024-01-15T20:30:45",
      "create_time_display": "2024-01-15 20:30:45",
      "desc": "这是一条测试视频 #日常",
      "media_type": "video",
      "media_type_cn": "视频",
      "media": [
        {
          "type": "video",
          "filename": "2024-01-15 20.30.45-视频-张三丰-这是一条测试视频.mp4",
          "part": 1,
          "url": "/media/123456789/2024-01-15%2020.30.45-%E8%A7%86%E9%A2%91-%E5%BC%A0%E4%B8%89%E4%B8%B0-%E8%BF%99%E6%98%AF%E4%B8%80%E6%9D%A1%E6%B5%8B%E8%AF%95%E8%A7%86%E9%A2%91.mp4"
        }
      ],
      "media_count": 1
    }
  ],
  "has_more": true,
  "total": 42
}
```

**响应字段**：

| 字段 | 类型 | 说明 |
|------|------|------|
| `uid` | string | 用户 UID |
| `nickname` | string | 用户昵称 |
| `total` | int | 该用户作品总数 |
| `has_more` | bool | 是否还有更多（`offset + len(posts) < total`） |
| `posts` | Post[] | 作品列表 |

**Post 对象**：

| 字段 | 类型 | 说明 |
|------|------|------|
| `aweme_id` | string | 作品唯一标识（`{昵称}_{序号}`） |
| `create_time` | string | ISO 时间（`2024-01-15T20:30:45`） |
| `create_time_display` | string | 可读时间（`2024-01-15 20:30:45`） |
| `desc` | string | 作品描述 |
| `media_type` | string | `video` / `image` / `mixed` |
| `media_type_cn` | string | `视频` / `图集` / `实况` |
| `media` | Media[] | 媒体列表 |
| `media_count` | int | 媒体数量 |
| `uid` | string? | 作者 UID |
| `nickname` | string? | 作者昵称 |
| `avatar_url` | string? | 作者资料中的 HTTPS 头像 CDN URL；缺失或加载失败时，Reel 使用昵称首字作为占位 |

**Media 对象**：

| 字段 | 类型 | 说明 |
|------|------|------|
| `type` | string | `video` / `image` |
| `filename` | string | 原始文件名 |
| `part` | int | 序号（多图场景） |
| `url` | string | 前端可直接使用的 `src` 路径 |

---

## 3. 用户日期索引

### `GET /api/users/:uid/date-index`

返回指定用户按日期分组的作品统计，含累计偏移量，用于日期导航。未知 UID 返回 `200` 和空数组 `[]`。

**路径参数**：

| 参数 | 说明 |
|------|------|
| `uid` | 用户 UID |

**查询参数**：

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `order` | `desc` | 排序方向：`desc`（最新在前）或 `asc`（最早在前）。offset 累加方向随之翻转 |

**响应示例**：

```json
[
  {
    "date": "2024-01-15",
    "label": "2024-01-15",
    "count": 3,
    "offset": 0
  },
  {
    "date": "2024-01-10",
    "label": "2024-01-10",
    "count": 5,
    "offset": 3
  }
]
```

**响应字段**：

| 字段 | 类型 | 说明 |
|------|------|------|
| `date` | string | 日期（`YYYY-MM-DD`） |
| `label` | string | 同 `date` |
| `count` | int | 该日期作品数 |
| `offset` | int | 该日期第一条作品在总列表中的累计偏移量 |

> 前端使用 `offset` 调用 `GET /api/users/:uid?offset=N` 即可跳转到对应日期位置。

---

## 4. 推荐（随机流）

### `GET /api/random`

返回跨用户的随机作品集。每次请求返回不同的随机组合，前端“推荐”全屏 Reel 使用本接口。

**查询参数**：

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `limit` | 20 | 每页条数（最大 100） |

> 注意：随机流**不支持 `offset` 分页**。每次请求都是独立的随机选取。多次请求可能包含重复作品。

**响应示例**：

```json
{
  "posts": [
    {
      "aweme_id": "李四_00015",
      "create_time": "2024-05-20T14:30:00",
      "create_time_display": "2024-05-20 14:30:00",
      "desc": "夏日穿搭 #时尚",
      "media_type": "image",
      "media_type_cn": "图集",
      "media": [
        {
          "type": "image",
          "filename": "2024-05-20 14.30.00-图集-李四-夏日穿搭_1.jpg",
          "part": 1,
          "url": "/media/987654321/2024-05-20%2014.30.00-%E5%9B%BE%E9%9B%86-%E6%9D%8E%E5%9B%9B-%E5%A4%8F%E6%97%A5%E7%A9%BF%E6%90%AD_1.jpg"
        }
      ],
      "media_count": 1,
      "uid": "987654321",
      "nickname": "李四"
    }
  ],
  "has_more": true,
  "total": 999
}
```

**响应字段**：

| 字段 | 类型 | 说明 |
|------|------|------|
| `posts` | Post[] | 作品列表（每篇含 `uid` 和 `nickname`） |
| `has_more` | bool | 本次返回数量是否达到 `limit`（`len(posts) == limit`） |
| `total` | int | 所有用户作品总数 |

---

## 5. 首页时间线

### `GET /api/timeline`

返回所有用户作品（视频、图集、实况），按发布时间倒序排列。支持分页；前端“首页”全屏 Reel 使用本接口，旧 `/timeline` 列表页也复用它。

**查询参数**：

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `offset` | 0 | 偏移量 |
| `limit` | 20 | 每页条数（最大 100） |

**响应格式**：同 `FeedResponse`（见推荐随机流）。

---

## 6. 媒体文件服务

### `GET / HEAD /media/:uid/:file`

直接返回原始媒体文件（图片/视频）。不是 JSON API，返回二进制流；支持 `HEAD`、HTTP `Range` 及条件请求。

**路径参数**：

| 参数 | 说明 |
|------|------|
| `uid` | 用户 UID（必须为纯数字） |
| `file` | 文件名（URL 编码，单个文件名） |

**行为与安全**：

- 只提供数据库 `media` 表中已登记、且属于该用户目录的文件；未登记文件、未知 UID、非法路径或符号链接均返回 `404`（不区分存在性，也不回退到目录扫描）。
- 文件通过 `os.Root` 限制在 `VolumeDir` 下的用户目录内打开，并拒绝符号链接与非普通文件。
- 仅对白名单媒体扩展名设置对应 `Content-Type`，同时返回 `X-Content-Type-Options: nosniff`；成功的 `200`/`206`/`304` 响应返回 `Cache-Control: public, max-age=31536000, immutable`。
- 未登记、非法 UID/文件名、文件缺失/符号链接、非法 `Range`（`416`）及其他错误响应保持 `Cache-Control: private, no-store`，不得被公共缓存。
- 保留 `HEAD`、`Range` 与条件请求支持；正常媒体响应不添加 `Vary`。由于媒体 URL 已被长期 `immutable` 缓存，**不要同名覆盖已上线媒体**；如必须覆盖，需先 purge CDN 缓存。
- 不再使用 `403` 表示路径遍历；此类请求统一按 `404` 处理。

---

## 7. 手动同步

### `POST /api/sync`

触发一次增量扫描并更新数据库；`?full=1` 强制重建索引。索引写入使用单一事务，失败时保留旧索引。

**认证**：后台未启用时返回 `404`。启用后，浏览器管理页使用自定义密码登录表单（只有一个管理员账号，不填写用户名，密码至少 8 位），不使用 HTTP Basic；未登录返回 `401`。CLI 需发送 `Authorization: Bearer $ADMIN_PASSWORD` 和 `X-Archive-CLI: 1`，缺少该头返回 `403`。浏览器管理表单不调用本接口。

**请求参数**：可选查询参数 `full=1`；请求体可为空。

**响应示例**：

```json
{
  "status": "ok"
}
```

**并发**：启动扫描、定时扫描和手动触发共用同一把锁。已有扫描进行中时立即返回 `409`，响应为 `{"error":"sync already in progress"}`。

**媒体卷保护**：启用 [VOLUME_MARKER](../README.md#外接媒体盘掉线保护) 后，媒体卷不可用、扫描期间被替换或标记失效时，返回 `503` 和 `{"error":"media volume unavailable; existing index preserved"}`。保护同样适用于 `full=1`；其他扫描失败返回 `500` 和 `{"error":"sync failed"}`。

**重复 UID**：同一数字 UID 对应多个目录时，选择目录修改时间最新者；时间相同则保留按目录名字母序最先遇到的目录，并记录警告。

**跨站请求**：来自跨站浏览器的 `POST /api/sync` 会被 Go 标准库的跨源保护拒绝（CSRF 防护），返回 `403`，该响应是标准的非 JSON 保护响应，不是本接口的 JSON 错误格式；同源请求与非浏览器客户端不受此限制。该 `403` 同样带有统一安全响应头与 `Cache-Control: private, no-store`。

**缓存**：`POST /api/sync` 以及独立的管理页和管理表单在所有状态下均使用 `Cache-Control: private, no-store`。管理入口和部署示例见[管理员后台](../README.md#管理员后台)。

---

## 8. 页面路由

| 路径 | 返回内容 |
|------|---------|
| `GET /` | 首页（`web/home.html`，按时间排序的全屏 Reel） |
| `GET /following` | 关注页（`web/index.html`，可搜索的存档作者目录，点选后打开作者主页） |
| `GET /user/:uid?view=profile` | 直接打开用户主页，显示作者资料和作品网格 |
| `GET /user/:uid` | 用户作品 Reel（`web/user.html`） |
| `GET /random` | 推荐页（`web/random.html`，随机排序的全屏 Reel） |
| `GET /timeline` | 最新动态页（`web/timeline.html`，旧列表页） |

这些路由返回 `text/html`，不是 JSON。成功响应带 `Cache-Control: public, max-age=60, stale-while-revalidate=300`（页面 URL 未做内容哈希，因此不使用一年 `immutable`）；页面内嵌的 `/css/*`、`/js/*` 与 `/favicon.png` 成功响应带 `Cache-Control: public, max-age=300, stale-while-revalidate=86400`。缺失资源返回 `404` 且为 `private, no-store`。

---

## 9. 错误响应

API 在出错时返回 JSON 格式的 HTTP 错误：

```json
{
  "error": "错误描述信息"
}
```

页面路由与媒体文件路由的 404 为不带响应体的空响应。常见状态码：

| 状态码 | 场景 |
|--------|------|
| 200 | 正常；未知 UID 的用户作品/日期索引也返回 `200` 和空结果 |
| 400 | `offset` / `limit` 分页参数非法 |
| 404 | 媒体未登记、UID/文件名非法、文件不存在，或页面不存在 |
| 403 | 跨站浏览器 `POST /api/sync` 被标准跨源保护拒绝（非 JSON 标准保护响应） |
| 405 | 路由存在但方法不允许（例如 `POST /api/users`），响应不缓存 |
| 409 | 已有扫描在进行，手动同步被拒绝（JSON） |
| 500 | 数据库/文件系统错误，或其他同步失败（JSON） |
| 503 | 启用了媒体卷保护，当前卷或标记无法通过校验（JSON） |

所有上述响应（含错误响应）均带安全响应头：`X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`X-Frame-Options: DENY`、`Content-Security-Policy: frame-ancestors 'none'`、`Permissions-Policy: camera=(), microphone=(), geolocation=(), payment=(), usb=()`；不返回 `Server` 版本信息。默认缓存策略为 `private, no-store`，错误响应绝不会被设置为公共缓存。

---

## 10. 响应头、缓存与本地预热

CDN（如 EdgeOne）应**完全遵循源站响应头**，本项目不调用 EdgeOne 管理 API。源站缓存契约：

| 路径 | 成功响应 | 失败/错误响应 |
|------|----------|---------------|
| `/media/:uid/:file` | `public, max-age=31536000, immutable` | `private, no-store` |
| `/`、`/following`、`/user/:uid`、`/random`、`/timeline` | `public, max-age=60, stale-while-revalidate=300` | `private, no-store` |
| `/css/*`、`/js/*`、`/favicon.png` | `public, max-age=300, stale-while-revalidate=86400` | `private, no-store` |
| `/api/*`、`POST /api/sync` | `private, no-store` | `private, no-store` |

- API 返回用户/作品数据且无内建鉴权，必须保持 `private, no-store`，不应被公共缓存；媒体错误/未登记路径也不得缓存。
- 媒体 URL 包含原始时间戳文件名，用户已确认媒体为公开影像，因此允许长期公共缓存；保留 `HEAD`、`Range` 与条件请求。
- 页面与静态资源 URL 当前未版本化，只给保守 TTL；如需更新后立即生效，可 purge CDN，后续可考虑给资源 URL 增加版本/hash（不在当前范围）。
- 同名覆盖已上线媒体可能被 `immutable` 缓存继续返回一年；运维上应避免同名覆盖，或必须先 purge。

本地预热使用仓库内 [`scripts/preheat-cache.sh`](../scripts/preheat-cache.sh)（POSIX sh + curl；媒体模式另需 python3，无 jq 依赖），对真实 URL 发请求，不调用 EdgeOne API：

```sh
scripts/preheat-cache.sh --base-url https://example.com
scripts/preheat-cache.sh --base-url https://example.com --media
BASE_URL=https://example.com PREHEAT_MEDIA=1 scripts/preheat-cache.sh
```

默认预热 HTML/静态资源；只有 `--media` 或 `PREHEAT_MEDIA=1` 才 GET `/api/users`，对实际发现的有效 UID 预热 `/user/:uid`，并以 `limit=100` 分页 GET `/api/users/:uid`，提取去重后的 `media[].url` 逐个真实 GET。API 调用仅用于发现 URL，不是公共缓存目标。脚本处理末尾斜杠、HTTP 错误、空用户/空列表、分页 `has_more`、重复 URL 和中文/百分号 URL；大媒体预热会消耗源站与 EdgeOne 流量，请按需执行。
