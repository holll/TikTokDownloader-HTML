# AGENTS.md

## 项目概述

TikTokDownloader-HTML 是一个本地抖音作品归档工具：扫描磁盘上的用户目录，将媒体文件名解析为作品索引，写入 SQLite，并通过 Go HTTP 服务提供原生 HTML/CSS/JS 页面。

## 技术约束

- Go 版本：`go 1.25.0`（见 `go.mod`）。
- 前端是原生 HTML/CSS/JavaScript，禁止无必要地引入框架、npm 构建链或 CDN 运行时依赖。
- `web/` 资源通过 `//go:embed` 嵌入二进制；新增或重命名静态资源必须确认嵌入和 HTML 引用都正确。
- SQLite 使用纯 Go 实现，不要引入 CGO 依赖。
- 默认 HTTP 监听 `127.0.0.1`。只有用户明确要求局域网/公网访问时才改变 host，并提醒项目没有内建认证。

## 媒体目录和扫描规则

用户目录格式：

```text
UID{uid}_{nickname}_发布作品/
```

作品文件名格式：

```text
YYYY-MM-DD HH.MM.SS-类型-昵称-描述[_序号].扩展名
```

### 重复 UID

`internal/scanner.ScanUsers` 遇到多个目录声明同一个 UID 时：

1. 比较目录的 filesystem modification time（目录 mtime，不是作品文件名中的发布时间）。
2. 选择更新时间较新的目录。
3. 打印带 `WARN` 的日志，列出冲突目录、时间和最终选择。
4. 时间相同时保留按目录名字母序先遇到的目录。
5. 最终返回结果仍按选中目录名排序。

不要把重复目录静默合并，也不要随机选择；人工合并前必须检查同名媒体和内容差异。

## 前端架构约定

### 脚本顺序

页面依赖顺序必须保持：

```text
media-utils.js → lightbox.js / app.js → reel.js（仅 random）
```

`web/js/media-utils.js` 提供共享的 `MediaRuntime`：

- `bindStatus(video, status, onError, options)`
- `safePlay(video)`
- `setStatus(status, message, visible)`

Reel、灯箱和普通列表可以共享媒体状态小工具，但不要把三种不同生命周期强行合并成一个大 controller：

- 普通列表：用户主动播放、离屏释放。
- 灯箱：临时创建、关闭即释放。
- Reel：当前 slide 自动播放、邻近预加载、远处释放、单页手势。

### Reel 全屏浏览

全屏 Reel 是仿短视频应用的核心交互，修改时必须保持：

- 当前视频和下一条视频都使用 `preload="auto"`，移动网络与 Wi‑Fi 采用相同预加载策略。
- 上一条保留轻量 metadata，距离超过邻近窗口的媒体移除 `src` 并释放。
- 图集只加载当前图片及邻图，不要进入一个多图作品就加载整组图片。
- 滚动过程中只预热候选 slide；在 `scrollend`/snap 事件或回退定时器确认停稳后才激活和播放视频。
- 一次纵向手势最多切换一个 Reel；图集横向手势最多切换一张图片。
- 页面进入后台时暂停所有 Reel 视频，返回时只恢复当前 active slide。
- 支持可选 `poster`/`poster_url`/`thumbnail`；首帧未显示前保留加载状态。
- 不使用 UA sniffing。优先检测 `IntersectionObserver`、`AbortController`、`scrollend`、`scrollsnapchange`、`requestVideoFrameCallback` 和原生 dialog 能力。
- 原生 dialog 不可用时必须保留固定层、`role=dialog`、`aria-modal`、滚动锁、焦点恢复和焦点循环。

### 组件和样式

- 作品卡片使用 `renderPostCard(post, options)`，不要重新复制用户页/Feed 页的完整 HTML 拼接。
- 分页 observer 使用 `createSentinelObserver`；请求生命周期使用 `beginPagerRequest`、`abortPagerRequest`、`isCurrentPagerRequest`。
- 触摸方向判断使用 Reel 中的 `classifySwipe`，不要让图集和外层 Reel 漂移出两套阈值。
- CSS 中 safe-area 必须使用 `env(..., 0px)` fallback。
- 交互控件触控目标至少 44px；保留 `:focus-visible`。
- `prefers-reduced-motion: reduce` 下不要强制播放或执行不必要的滚动动画。
- 不要随意加入 `will-change`、`translateZ(0)` 或 `backdrop-filter`；先验证低端移动设备性能。

## 修改和验证流程

修改 Go：

```bash
gofmt -w <changed-go-files>
go test ./...
```

修改前端：

```bash
node --check web/js/app.js
node --check web/js/media-utils.js
node --check web/js/lightbox.js
node --check web/js/reel.js
go test ./...
git diff --check
```

移动端交互变更必须至少验证 Chromium 和 WebKit，覆盖 320/375px 视口、无横向溢出、图集横竖手势、灯箱、Reel 播放/释放和错误回退。能力降级至少测试：

- 缺少 `IntersectionObserver`
- 缺少原生 dialog
- `video.play()` 同步抛错或 Promise reject
- `prefers-reduced-motion`

ARM64 构建：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -ldflags '-s -w' -o TikTokDownloader-HTML-linux-arm64 .
```

如果使用 UPX，必须执行 `upx -t` 并重新验证 SHA-256。分享构建产物时优先使用配置好的私有 share Worker，不要把 token 写入命令或回复。

## 提交前检查

- 保留用户已有的未提交改动，不要用脚本无差别覆盖文件。
- 检查 `git diff --check`、`go test ./...` 和前端语法。
- 不要把 `.env`、数据库、媒体文件、token 或分享凭据提交到仓库。
- 最终回复说明是否提交/推送；未获明确要求时不要自动 push。
