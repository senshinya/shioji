# macOS 远程 HTML 预览

会话中的远程 `.html` 和 `.htm` 文件链接由默认浏览器打开。保留原链接的查询参数和片段。带源码行号的链接仍走文件预览，“另存为…”只保存原文件。本机 HTML 仍打开原始路径。浏览器需要和 Shioji 运行在同一台控制 Mac 上，预览地址不能分享给其他设备。

## 生成产物

建议把 HTML 和依赖文件放进专用产物目录，使用相对路径。下面的页面可以直接放在 `report/index.html`。

```html
<meta charset="utf-8">
<link rel="stylesheet" href="./assets/report.css">
<video controls preload="metadata" src="./clip.mp4"></video>
<script type="module" src="./assets/chart.js"></script>
```

- 图片、音视频、字幕、字体、CSS、JS 和数据按浏览器请求读取。需要动态加载的 JSON 建议放在 `assets/` 或 `data/` 下，或使用 `data.json`、`data-*.json`、`*.data.json`。工作目录或临时目录根部的散装 HTML 对动态资源有更严格的限制，优先用 `assets/` 或 `data.json`。
- HTML 属性和 CSS 中的常见静态 `file://`、绝对路径和跨目录媒体引用只在预览副本里转换。目录外的媒体必须由页面或样式表明确引用，且位于会话已接纳的目录内。不会把设备临时目录当作通用媒体库。
- 不改写脚本源码。动态拼接的 `file://`、第三方 CDN、外部接口和 Service Worker 不在支持范围。页面使用同源资源，不能通过预览执行远端服务端代码。HTML 和单份 CSS 各限 16 MiB，音视频不受这个限制。
- 修改产物后刷新浏览器。播放期间若视频版本改变，重新加载页面再播放。网络恢复后可以刷新，预览已回收时在会话中重新点击链接。

## 实现与验证

控制端按设备、工作区、会话和入口路径复用临时预览。每份预览有独立的回环端口和随机路径，仅支持 GET 和 HEAD。访问地址含临时凭证，不应记录或转发。设备控制器结束时关闭预览，活动请求结束后闲置 30 分钟自动回收。预览与 Agent 运行环境的生命周期独立。

要求所属 Worker 支持协议 minor 76 和二进制文件流。旧服务会提示更新。每次请求使用独立认证连接，Worker 在解析和读取时分别核对会话与资源范围。视频支持单段 HTTP Range，`file.read.stream` 的 `offset` 和 `length` 以字节计，省略或置零长度保留读至文件末尾的行为。流尾保留版本检查回执。

```sh
go test ./internal/app ./internal/worker ./internal/ui -run 'HTML|FileResource|LinkedFile|FileLink'
go test -race ./internal/app ./internal/worker -run 'HTMLPreview'
```

真实设备验收时分别使用直连 SSH 和内嵌 Tailnet 连接。在浏览器检查首次播放、向后跳转的 206 响应、刷新后的新版本、断线与重新连接，以及退出 Shioji 后预览地址失效。
