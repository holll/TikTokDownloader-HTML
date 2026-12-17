# TikTokDownloader · API 文档

> 版本：1.0 · 日期：2026-07-03

## 概览

所有 API 端点返回 `Content-Type: application/json`。基础 URL 为 `http://{host}:{port}`，服务默认只监听回环地址，地址为 `http://127.0.0.1:8080`（可用 `--host` / `HOST` 覆盖）。应用无内建身份认证或授权；局域网访问仅限可信网络或认证反向代理之后，媒体卷只允许可信用户写入。

分页类端点统一接受以下查询参数：

| 参数 | 类型 | 默认值 | 范围 | 说明 |
|------|------|--------|------|------|
| `offset` | int | `0` | ≥0 | 偏移量（跳过前 N 条） |
| `limit` | int | `20` | 1-100 | 每页返回条数；`0` 采用默认值 `20`，大于 100 截断为 100 |

`offset` 为负数、溢出或不是整数，以及 `limit` 为负数、溢出或不是整数时，返回 `400`；仅 `limit=0` 采用默认值 `20`。当前媒体文件接口不是 JSON API，见第 6 节。

---

## 1. 用户列表

### `GET /api/users`

返回所有用户的基本信息（昵称、作品数、首图缩略图）。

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
| `first_thumb` | string? | 首张图片缩略图 URL（可缺省） |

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
| `uid` | string? | 用户 UID（Feed 流专属） |
| `nickname` | string? | 用户昵称（Feed 流专属） |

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

## 4. 随机推荐

### `GET /api/random`

返回跨用户的随机作品集。每次请求返回不同的随机组合。

**查询参数**：

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `limit` | 20 | 每页条数（最大 100） |

> 注意：随机推荐**不支持 `offset` 分页**。每次请求都是独立的随机选取。多次请求可能包含重复作品。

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

## 5. 最新动态（时间线）

### `GET /api/timeline`

返回所有用户作品（视频、图集、实况），按发布时间倒序排列。支持分页。

**查询参数**：

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `offset` | 0 | 偏移量 |
| `limit` | 20 | 每页条数（最大 100） |

**响应格式**：同 `FeedResponse`（见随机推荐）。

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
- 仅对白名单媒体扩展名设置对应 `Content-Type`，同时返回 `X-Content-Type-Options: nosniff` 与 `Cache-Control: private, no-cache`。
- 不再使用 `403` 表示路径遍历；此类请求统一按 `404` 处理。

---

## 7. 手动同步

### `POST /api/sync`

触发一次全量文件扫描并更新数据库。扫描在同一事务中替换索引，失败时保留旧索引。

**请求参数**：无（请求体可为空）

**响应示例**：

```json
{
  "status": "ok"
}
```

**并发**：同一时间只允许一个全量扫描（启动扫描、定时扫描和手动触发共用同一把锁）。已有扫描进行中时立即返回 `409`，响应为 `{"error":"sync already in progress"}`；其他失败返回 `500`，响应为 `{"error":"sync failed"}`。`200` / `409` / `500` 均为 JSON 响应。

**重复 UID**：若 `VolumeDir` 下有两个用户目录声称同一数字 UID，UID 到媒体目录的映射存在歧义，扫描会被拒绝并保留旧索引；通过本接口触发时返回 `500`（`{"error":"sync failed"}`），不会清空或覆盖现有数据。

**跨站请求**：来自跨站浏览器的 `POST /api/sync` 会被 Go 标准库的跨源保护拒绝（CSRF 防护），返回 `403`，该响应是标准的非 JSON 保护响应，不是本接口的 JSON 错误格式；同源请求与非浏览器客户端不受此限制。

---

## 8. 页面路由

| 路径 | 返回内容 |
|------|---------|
| `GET /` | 总索引页（`web/index.html`） |
| `GET /user/:uid` | 用户作品页（`web/user.html`） |
| `GET /random` | 随机推荐页（`web/random.html`） |
| `GET /timeline` | 最新动态页（`web/timeline.html`） |

这些路由返回 `text/html`，不是 JSON。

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
| 409 | 已有全量扫描在进行，手动同步被拒绝（JSON） |
| 500 | 数据库/文件系统错误、重复 UID 导致扫描被拒绝，或同步失败（JSON） |
