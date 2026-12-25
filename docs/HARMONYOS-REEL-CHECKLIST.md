# Reel 跨浏览器验收清单

用于验证 Reel-only 页面在 HarmonyOS 华为浏览器、Android Chromium/WebView、iOS Safari/WebKit 和桌面浏览器上的手势、媒体和资源窗口行为。

## 设备矩阵

- HarmonyOS 华为浏览器：375×666，竖屏；旋转到横屏后重复
- Android Chrome/WebView：375×812
- iOS Safari：390×844
- Chromium/WebKit：320×568、375×812、1440×900

## 手势验收

每个页面从 `/`、`/random`、`/following`、`/timeline` 和 `/user/:uid` 开始：

1. 从视频中央向上滑：只切换一个 Reel。
2. 从视频中央向下滑：回到上一个 Reel。
3. 图集向左/右滑：只切换一张图片。
4. 斜向滑动：不能同时触发纵向和横向切换。
5. 快速反向滑动：下一次手势仍然可用。
6. 手指滑出播放器边界：手势仍能完成或被安全取消。
7. 二指触摸、边缘返回、旋转屏幕后：不能让下一次单指手势失效。

## 媒体验收

- 当前视频和下一条视频都使用 `preload="auto"`。
- 当前视频首次画面出现前显示加载状态，首帧显示后隐藏。
- `waiting` / `stalled` 显示缓冲提示。
- 播放失败只影响当前 slide，并提供重试。
- 作者主页有 `poster`/`poster_url`/`thumbnail` 时优先使用封面。
- 作者主页上下滑动和回滑时，近三屏视频/图片不应反复请求同一资源。
- 远离作者主页三屏以上后，允许释放资源；回到附近区域后应自动恢复。

## 网络与日志

在浏览器 Network 面板筛选 `/media/`：

- 同一 URL 短时间内不应出现无意义的重复 Range 请求。
- Reel 只应出现对应数据源：`/api/random`、`/api/timeline` 或 `/api/users/:uid`。
- 不应出现普通瀑布流的第二套 `/api/random?limit=20` 请求。
- 记录首次请求、首帧时间、重复 Range 次数和失败状态。

## 通过标准

- 无横向页面溢出。
- 一次手势最多切换一个 Reel 或一张图。
- 取消手势后下一次手势仍然正常。
- 回滑不出现明显黑屏、反复加载或失去响应。
- HarmonyOS 真机结果优先于桌面模拟结果；桌面 Chromium/WebKit 只能作为逻辑回归证据。
