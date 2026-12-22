# Shioji 会话中的 Intelligent UI 调研

2026-12-22 · 对照 Shioji `091f3af8`。以下是实现调研和工程建议，未变更产品要求。本文关注 Agent 如何在一条回复中给出可操作的界面，区分模型生成的内容、工具提供的界面和用户授权。

## 结论

Shioji 优先借鉴 **Lody 的 Markdown 局部嵌入**。从 Open Intelligent UI 借鉴组件目录、局部状态和动作分离，从 T3 Code 借鉴成品预览、跨宽度测量和附件归属。常用的图表和控件可以用 MyGo 原生呈现。自由 HTML 涉及另一套脚本、网络、文件和消息桥权限，建议单独评估。

| 维度 | [Lody](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/specs/generative-ui.zh.md) | [T3 Code](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/packages/provider-core/src/server/orchestrationInstructions.ts#L55-L58) | [Open Intelligent UI](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/README.md#whats-in-the-demo) |
| --- | --- | --- | --- |
| 谁决定用什么 | 模型依 Skill 选择普通 Markdown、行内标记或 `genui` 块 | 编排提示引导模型对趋势、比较等使用 HTML 工具 | 主聊天要求整条回答是 OpenUI Lang，正文也用组件承载 |
| 谁负责布局 | 模型组合语义组件，宿主计算图表与流程布局 | 模型编写 HTML、CSS、JS，浏览器负责布局 | 模型组合组件、绑定变量，库负责布局和计算 |
| 首批可见内容 | 开标签完整后可出现，截断尾部暂留 | 工具完成后出现整页附件 | 根节点先出现，被引用的控件随定义到达而补齐 |
| 调整参数 | 客户端受限解释器与宿主状态 | 页内脚本，自行管理 | 本地变量、表达式和函数 |
| 回到对话 | 明确区分填入输入框和发送 | 普通 HTML 桥处理尺寸、主题、链接等。MCP Apps 另有会话桥 | `@ToAssistant` 提交新请求，`@Set` 等只改变局部状态 |
| 历史 | 消息保存源码，控件值在宿主内存有界缓存 | 线程保存文档引用，页面交互状态没有通用恢复保证 | 消息与页面状态保存在当前浏览器，存储按版本隔离 |

三者都能让模型决定呈现方式。没有看到必须在正常回答后，再调用一个模型把文字改写成 UI 的要求。自动触发的质量取决于模型能看到的指令、工具或 Skill，以及模型是否遵守这些约定。

## 用同一个问题看差异

假设每个任务占用 3 GB，想拖动滑杆看并发数对内存的影响。下面是调研用的最小样例，数字是演示假设，不是设备观测。调整预估值无需再次调用模型，实际改变并发配置需要独立的用户操作。

**Lody** 允许先写普通解释，再插入以下围栏。滑杆事件写入宿主状态，文字表达式重新求值。

````markdown
```genui
{@state const [n, setN] = useState(2)}
<Card>
  <Slider min={1} max={8} step={1} value={n} onChange={(v) => setN(v)} />
  <Text>预计内存 {n * 3} GB</Text>
</Card>
```
````

**Open Intelligent UI** 把控件和文字作为命名语句挂在根节点上。先读到第一行时，解析器知道还缺哪两个定义。

```text
root = Col([control, estimate])
$n = 2
control = Slider($n, 1, 8, 1, "并发任务数")
estimate = Text("预计内存 " + ($n * 3) + " GB")
```

**T3 Code** 由模型写包含范围输入框、输出和输入事件的完整页面。按提示先用 `html_preview` 看截图、控制台和高度，再把文档、标题和高度交给 `html_render`。这种自由度适合定制画布，但相同的滑杆也需要处理页面样式、尺寸和脚本生命周期。

## Lody · Markdown 中的受限 JSX

核对版本 [81bac1a1](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/genui/package.json)。规格页仍标为 draft，以下路径已在源码中接通。

1. **模型发现**。CLI 在 [MCP server](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/apps/cli/src/mcp/lody-mcp-server.ts#L6467-L6472) 注册 [Skill 清单与资源](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/apps/cli/src/mcp/skills/server.ts#L16-L61)。[编写指南](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/apps/cli/src/mcp/skills/genui/SKILL.md#L7-L25) 区分叙述、表格、指标、时间线、流程、Mermaid 和交互计算，按需读取组件族细节。能发现 Skill 与每个 harness 都会主动读取它，是两件事。
2. **解析与流式显示**。[Markdown 分派](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/components/src/components/ai-gui/markdown-renderer.tsx#L1371-L1383) 按语言选择组件，未闭合时调用 [compileSurfacePartial](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/genui/src/surface.ts#L49-L85)。它对当前源码重新编译，暂存半截属性、指令和表达式。普通 Markdown 的[行内标记](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/components/src/components/ai-gui/genui/remark-genui-inline.ts)只接受静态子集。
3. **执行与绘制**。Acorn 解析表达式，[解释器](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/genui/src/evaluate.ts#L164-L184)限制可访问的值和调用，默认每次求值预算 20,000 步、深度 64。[组件表](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/components/src/components/ai-gui/genui/genui-catalog.tsx#L797)决定能创建什么，Stat、BarChart、Timeline、Flow 等将坐标计算留给宿主。JSX 外观不代表会执行任意 React 代码。
4. **状态与动作**。[状态缓存](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/components/src/components/ai-gui/genui/genui-surface.tsx#L45-L132)默认上限 256，挂载中保留，卸载后可按最近使用顺序淘汰。标识包含会话、消息块或实例、围栏偏移。[事件守卫](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/components/src/components/ai-gui/genui/genui-surface.tsx#L191-L229)限制宿主副作用的调用时机。[会话绑定](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/components/src/components/sessions/session-chat-interface.tsx#L6352-L6389)将 `fillPrompt` 接到输入框，将 `sendPrompt` 接到发送流程，另有复制、文件与会话导航等能力。
5. **错误反馈**。[渲染器](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/components/src/components/ai-gui/genui/genui-surface.tsx#L407-L429)保留仍能显示的节点，结束后完全无法挂载才回退为代码块。[诊断队列](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/components/src/components/ai-gui/genui/genui-diagnostics.ts#L113-L154)去重限量，供[下一次用户提交](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/components/src/components/sessions/session-chat-interface.tsx#L5725-L5761)附在执行提示中。没有自动追加修复轮次。

## T3 Code · 两条独立的交互路径

核对版本 [8abd7af6](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/apps/server/src/mcp/toolkits/html/tools.ts)。[自动交互回复讨论](https://github.com/pingdotgg/t3code/discussions/16943)记录了用户需求。当前主线的编排提示已经引导模型主动生成部分图表，本次没有在主线聊天路径找到使用 OpenUI Lang 或 Lody 式围栏的证据。

- **模型生成 HTML**。[工具定义](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/apps/server/src/mcp/toolkits/html/tools.ts#L28-L108)允许传 HTML 或文件路径。[处理器](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/apps/server/src/mcp/toolkits/html/handlers.ts#L31-L100)要求二选一，只有 full-access 线程能交给服务端读取路径或本地图片。预览用[无头 Chrome](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/apps/server/src/htmlRender/headlessChrome.ts#L185-L210)返回 PNG、页面高度和控制台信息。预览是提示建议的流程，发布接口没有要求提交预览凭据。
- **发布与回放**。[发布函数](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/apps/server/src/htmlRender/HtmlRender.ts#L707-L765)写入线程附件，记录 ID、标题、高度及可选的多宽度测量值。测量失败可以保留指定高度。[时间线](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/apps/web/src/session-logic.ts#L704-L719)等动态工具完成后才加入页面。[Web 容器](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/apps/web/src/components/files/BrowserDocumentFrame.tsx#L463-L524)允许脚本与表单，不开放同源权限，检查消息来源和用户活动。[移动端](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/apps/mobile/src/features/threads/HtmlRenderWebView.tsx#L144-L190)使用 WebView。预览浏览器的网络代理与最终页面的运行环境需分开评估。
- **MCP 服务提供界面**。来自工具的 `ui://` 资源经[快照处理](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/apps/server/src/mcpApps/McpAppSnapshot.ts#L49-L94)成为附件，保留服务、工具和策略信息。[MCP Apps 宿主](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/packages/client-runtime/src/mcpApps/host.ts#L198-L334)有初始化握手、工具输入和结果、调用工具、消息和上下文更新。这些能力不能据此推给普通 `html_render` 页面。

## Open Intelligent UI · 用一份目录驱动生成和渲染

核对版本 [068982d3](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/package.json)。这是基于 OpenUI 的独立演示，不能据此推断 ChatGPT 的内部协议。

- **组件来源**。[library.ts](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/lib/library.ts)扩展 npm 的 `@openuidev/intelligent-ui-library`，增加搜图、地图、标记和复制动作。实读[主 spec](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/generated/spec.json)有 55 个组件、59 个函数、1 个自定义动作，另有内建动作。复制这个仓库的页面代码仍需要对应的语言运行时和组件库。
- **生成约束**。[生成提示](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/generated/system-prompt.txt#L1-L26)规定位置参数、变量、引用和动作。项目里这份文件为 38,576 字节，不能直接当成 token 数。[服务端](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/lib/chat-handler.ts#L90-L118)运行时从 spec 和规则生成指令。默认 Gateway 路线由项目说明提供校验纠错，直连兼容 API 或 Ollama 则原样转发输出。两者统一成 [Responses 流事件](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/lib/chat-handler.ts#L75-L88)。本次未实测云端纠错率。
- **状态和交互**。[示例与规则](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/lib/prompt-options.ts#L5-L28)将局部计算留给变量和函数。表单需要继续推理时才发送请求。[聊天入口](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/app/page.tsx#L44-L71)把组件库交给 AgentInterface，复制由[宿主动作](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/lib/actions.ts)处理。[存储实现](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/lib/chat-storage.tsx#L6-L18)按版本保存最近 50 个线程，旧版本数据可能被清理，不能照搬到设备持有的权威历史。
- **执行边界**。目录也包含 [HtmlView](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/generated/system-prompt.txt#L96)。锁定依赖 0.0.1 的 [实现](https://unpkg.com/@openuidev/intelligent-ui-library@0.0.1/dist/components/HtmlView/HtmlView.mjs)允许沙箱中的脚本，并按内容安全策略放行部分外部资源。选用声明式语言时仍需逐项决定开放哪些组件。上游 [OpenUI SDK](https://github.com/thesysdev/openui#readme)列有 TypeScript 核心和 SwiftUI 渲染器，本次未找到可直接用于 Go/MyGo 四端的官方渲染器。

## 指引注入路径复核

2026-12-22 再次检出两个项目的主线，重点核对一次正常发送时模型能得到哪些信息。

- T3 Code [共用编排指令](https://github.com/pingdotgg/t3code/blob/afd267fbb567ecd8fc06bd70dcd31decf1f759dc/packages/provider-core/src/server/orchestrationInstructions.ts#L55-L64) 明确让模型为趋势和对比选择图表。其 [Codex 上下文](https://github.com/pingdotgg/t3code/blob/afd267fbb567ecd8fc06bd70dcd31decf1f759dc/apps/server/src/provider/CodexDeveloperInstructions.ts#L42-L65) 将编排信息分成应用条目，[提交适配器](https://github.com/pingdotgg/t3code/blob/afd267fbb567ecd8fc06bd70dcd31decf1f759dc/apps/server/src/orchestration-v2/Adapters/CodexAdapter.ts#L1027-L1064) 分开处理用户提供的额外内容。Shioji 借鉴触发规则与独立上下文，继续使用原生流式声明。
- Lody [通过 MCP 发布 Skill](https://github.com/LodyAI/Lody/blob/5b1c488529e30f9f456ece7aea82d5c732dce63c/apps/cli/src/mcp/skills/server.ts#L16-L61)，[主文档](https://github.com/LodyAI/Lody/blob/5b1c488529e30f9f456ece7aea82d5c732dce63c/apps/cli/src/mcp/skills/genui/SKILL.md) 先讲选择，再列完整例子和按需读取的组件参考。[其兼容性记录](https://github.com/LodyAI/Lody/blob/5b1c488529e30f9f456ece7aea82d5c732dce63c/apps/cli/src/mcp/README.md#L186-L210) 区分资源可读和宿主主动发现。依照 [MCP Skills 扩展](https://skills.extensions.modelcontextprotocol.io/)，Shioji 同时提供清单与只读资源，并为缺少扩展的宿主保留工具入口。
- 在隔离的 Codex 0.177.3 app-server 上对照原有路径和应用上下文路径。默认配置下原请求的短提示只出现在工具组与工具描述，追加应用条目后，本地模型端点收到了独立的 developer 消息，用户输入保持原样。此实验只验证请求传递。

## Shioji 的可行接入点

以下是建议验证的范围，未实现。

1. **只在助手正文启用**。桌面 [assistantReply](../internal/ui/streaming.go#L475) 和移动端 [replyStream.draw](../cmd/shioji-mobile/reply_stream.go#L706) 都调用 MyGo Markdown。[CodeBlockView](../third_party/mygo/ui/markdown/code.go#L16-L53)已经能读取源码、是否仍在输入、起始行，可参考[桌面 Mermaid](../internal/ui/mermaid.go#L222)和[移动 Mermaid](../cmd/shioji-mobile/mermaid.go#L210)按语言注册。桌面 [cloneMarkdownOptions](../internal/ui/streaming.go#L630)直接复制了 Code 映射的引用，注册前应复制映射，避免让文件预览、工具输出、其他消息获得交互能力。
2. **先验证一种有用的界面**。例如按目录展示失败测试数，让用户筛选后把“只重新检查这几项”填入草稿。第一版可用版本明确的数据块、原生列表和条形图，保留一行可独立阅读的 Markdown 结论。仅在结构完整且校验通过时启用控件，截断、未知版本和无法解析时保留原文。若要支持任意计算，再评估表达式子集的成本。
3. **将显示状态和执行分开**。筛选和展开默认只留在当前客户端，按所属设备、会话、消息、块位置和内容版本隔离。正文发生替换、分叉、归档或重连时，复核作用域。复制、填入草稿由用户触发且保留已有草稿。发送、文件读取与执行继续走现有授权和所属 worker。模型输出的按钮不能充当审批或真实请求回执。
4. **保留原有协议语义**。[McpAppSurface](../internal/domain/model.go#L235) 只包含服务、工具、URI 和摘要。[Codex 解析](../internal/harness/codex/content.go#L302)及[桌面卡片](../internal/ui/conversation_cards.go#L603)和[移动卡片](../cmd/shioji-mobile/conversation_cards.go#L624)没有实现 T3 的 MCP Apps 宿主。需要用户作答的真实问题继续走 [Question / QuestionReply](../internal/domain/model.go#L284)。生成的展示块可随原消息保存，避免在共享层解释某个 harness 的协议。
5. **验证选择是否值得**。同一组普通提问分别测试纯解释、失败统计、并发估算与需要授权的真实操作。记录模型是否选对呈现形式、额外用量、首次可读时间、最终解析成功率和旧端可读性。原生端再核对窄屏、深浅色、滚动锚点、回放不重复执行、跨设备和历史替换不串状态。

## 实测与限制

在仓库外使用 Node 25.9.0，以各项目上文链接的提交为准。三组上游定向测试共 **78 项通过**。

| 范围 | 结果 | 能说明什么 |
| --- | ---: | --- |
| [Lody GenUI 核心](https://github.com/LodyAI/Lody/blob/81bac1a130a2639af20a085768228d6e4fd625b4/packages/genui/test/genui.test.ts) | 22/22 | 在独立 Vitest 工程加载原始源码和测试，覆盖部分编译、状态更新、表达式限制与回调 |
| [T3 HTML 共享层](https://github.com/pingdotgg/t3code/blob/8abd7af6948a15170f8af276f455cc9917122f54/packages/shared/src/htmlRender.test.ts) | 10/10 | 独立运行原测试，将 vite-plus/test 映射到 Vitest，contracts 映射到对应原始模块。覆盖高度、主题注入、链接与图片消息、工具结果解析 |
| [Open Intelligent UI 样例](https://github.com/thesysdev/open-intelligent-ui/blob/068982d3135664386641faab7f2c31feebb1969f/src/app/gallery/programs.test.ts) | 46/46 | 按 lockfile 安装并禁用安装脚本，运行原 gallery 测试，核对目录键集合和样例解析 |

另做了两个小实验。Lody 样例中调用滑杆回调，将并发数从 2 改成 4，表达式从 6 更新到 12。OpenUI 样例逐行解析时，未解析引用数依次为 2、2、1、0，最终得到 Slider 和 Text。另一个含未知组件的样例保留了有效文字，解析器报告 `unknown-component`。

这些结果只验证指定模块。没有启动三个完整应用、调用在线模型、验证真实设备上的渲染或测试跨端状态同步，也未评估哪一种生成方式更快或更省 token。
