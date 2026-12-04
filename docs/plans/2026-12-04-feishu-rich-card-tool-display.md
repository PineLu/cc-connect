# 飞书 Rich Card 工具与思考过程展示优化方案

- 日期：2026-12-04
- 状态：紧凑型 A 的 P1–P5 已在本地源码实现，自动验证已执行；尚未提交、部署及实机验收
- 基线：sync-upstream-1201 @ fe3f21e1
- 相关文档：[飞书使用说明](../feishu.md)、[Header 头像与 Tag 设计](feishu-card-header-avatar-tag.md)

## 1. 目标与边界

在现有 Card 2.0 rich/full 模式下增强工具及思考折叠面板。保持最小改动：不重构卡片生命周期、CardKit 流式正文、Agent 协议、Header、Footer、Summary、权限及停止机制；不增加服务、依赖、独立进度卡或周期计时刷新。counts_only、legacy 进度展示及其他平台保持兼容。

当前本地全局 language = "zh"，两个途家项目使用 rich/full、tool_messages=true、tool_max_len=30；思考面板仍遵循各项目已有 thinking_messages 开关，不因本方案自动开启。以下配置为设计，不是当前已生效配置。

## 2. 改造前的能力与差距

- 工具行目前使用图标和 notation 尺寸的单一 plain_text：展示名称、入参摘要、可选 status/exit、可选结果摘要。入参与结果共用 tool_max_len；入参可能在 JSON 解析之前被截断。
- Feishu toolDescriptors 有 22 种基础展示名称，另有 11 种细分名称。未知工具回退 humanizeToolName 和默认图标。
- ACP 通过 sessionId + toolCallId 关联状态，支持部分更新、重复调用去重；Claude 原生已有 is_error 映射的 ToolSuccess/0 或 1 退出码，但现有适配器未传工具调用 ID。无可靠 ID 的并行调用不得猜测归属。
- 工具/思考面板各显示最近 10 条，28,000 字节保护可能进一步压缩；极端压缩后标题计数目前可能缩小。
- ToolStep 已有 ToolCallID、ToolSessionID、Status、Success、ExitCode、Done，无独立开始/结束时间。
- 国际化集中在 core/i18n.go，支持 en、zh、zh-TW、ja、es 及 auto；部分面板提示、工具名称、状态仍硬编码英文。

## 3. 目标布局（用户确认方案 A）

默认折叠；主题自适应白底 bg-white、浅灰 grey-300 边框、8px 圆角、右侧 down-small-ccm_outlined 图标，展开旋转 180°。工具及思考共用样式。Header 现有状态颜色不变。

以下为示意，不是飞书真实截图：

```text
┌───────────────────────────────────────────────┐
│ [机器人头像] 已完成                  ⏱ 12.3秒 │
│ ┌───────────────────────────────────────────┐ │
│ │ 思考过程 · 3次                          ⌄ │ │
│ └───────────────────────────────────────────┘ │
│ ┌───────────────────────────────────────────┐ │
│ │ 执行过程 · 12 步                        ⌃ │ │
│ │ … 已隐藏 2 步                           │ │
│ │ ▤ 读取文件          +1s · 100ms    ✓    │ │
│ │   platform/feishu/feishu.go                │ │
│ │ ⌕ 搜索文本          +2s · 200ms    ✓    │ │
│ │   rg -n 'buildRichPanel'                   │ │
│ │ ▣ 执行测试          +4s · 2.1s     ✕    │ │
│ │   go test ./platform/feishu               │ │
│ │   FAIL: TestBuildRichCard                  │ │
│ │ …                                         │ │
│ └───────────────────────────────────────────┘ │
│ 回答正文                                      │
│ Model · Effort · ctx 6% · 12 步 · 3 思考       │
└───────────────────────────────────────────────┘
```

- 第一行：现有分类图标、名称、相对本轮开始的偏移（如 `+12s`）、完成耗时、状态图标；手机端窄屏允许自然换行，不为对齐裁掉关键状态。
- 第二行：简短入参摘要。普通成功结果默认隐藏，失败时第三行显示结果/错误摘要（无内容不伪造）。compact 不重复显示 status: ok / exit: 0；legacy 保留原详细文本布局。
- 状态区分成功（明确 completed 或成功）、失败（明确 failed/错误）、执行中（尚未收到终止）、未知（结束但缺少可靠结果）。停止/错误时未完成调用显示“?”（未知），不得标成功或失败。显式 pending/in_progress 优先于临时 success/exit 字段；只有明确终态才记录完成结果及时间。失败状态优先于冲突成功值；仅真实可用的退出码作为证据，Claude 的 0/1 映射不当作原始进程退出码。
- 未知时间或耗时省略；执行中不增加周期刷新。思考面板保持现有内容与默认折叠，仅本地化标题/提示及数量上限。

## 4. 配置契约（拟新增）

```toml
language = "zh"

[display]
card_mode = "rich"
rich_activity_mode = "full"
thinking_messages = true       # 示例；不自动改变生产配置
thinking_max_len = 300
thinking_max_steps = 10
tool_messages = true
tool_max_len = 30
tool_result_max_len = 30
tool_max_steps = 10
tool_display_language = "inherit"
tool_display_style = "compact"
```

| 字段 | 默认值 | 语义 |
| --- | --- | --- |
| tool_display_language | inherit | inherit 跟随当前系统语言；en/zh/zh-TW/ja/es 独立强制工具名称语言 |
| tool_display_style | compact | compact 方案 A；legacy 原详细布局用于快速回退；不实现方案 B |
| tool_max_steps | 10 | 最近 N 条工具明细，1–50 |
| thinking_max_steps | 10 | 最近 N 条思考明细，1–50 |
| tool_result_max_len | 继承最终 tool_max_len | 独立结果摘要长度，沿用现有长度截断语义 |

配置优先级：项目显式值 > 全局显式值 > 默认值；未设置结果长度时跟随最终生效的 tool_max_len。项目显式 inherit 可恢复跟随系统语言。非法枚举/越界值明确拒绝，不静默改变配置。新增字段走现有 DisplayConfig 解析、合并、保存、管理 API 与显式 reloadConfig 路径；不新增文件监听器。仅影响支持该展示能力的 Rich Card full，不改其他平台默认渲染。config.example.toml、使用说明需待实现后同步。

## 5. 国际化

先按原始工具名、参数及现有分类规则匹配，再根据工具展示语言翻译展示名称；不得以翻译后的字符串进行分类或影响详情提取/脱敏。所有预定义名称接入 core/i18n.go（五种语言）；未知工具名保持原有通用回退。工具参数、路径、URL、命令、真实结果和 Agent 回答不翻译。

| 英文名称 | 简体中文建议 |
| --- | --- |
| Load skill | 加载技能 |
| Read | 读取文件 |
| Edit | 编辑文件 |
| Search tools | 搜索工具 |
| Search web | 网页搜索 |
| Fetch web page | 读取网页 |
| Search text | 搜索文本 |
| Search files | 搜索文件 |
| Command I/O | 命令交互 |
| Run command | 执行命令 |
| Browser | 浏览器操作 |
| Run sub-agent | 委派 Agent |
| Run tools | 执行工具 |
| Update plan | 更新计划 |
| Check | 检查验证 |
| Analyze | 分析 |
| MCP tool | MCP 工具 |
| Permissions | 权限申请 |
| Computer use | 电脑操作 |
| Code interpreter | 代码执行 |
| Ask user | 询问用户 |
| LSP | 语言服务 |
| Skill Read | 读取技能 |
| Git | Git 操作 |
| GitHub | GitHub 操作 |
| cc-connect | cc-connect |
| Run tests | 执行测试 |
| Build | 编译构建 |
| Inspect process | 进程管理 |
| Inspect files | 查看文件 |
| Network | 网络请求 |
| File operation | 文件操作 |
| Wait | 等待 |

分类图标复用原映射。rg/grep 命令细分仍为 Search text，不重复计入 33 种。ACP 的 lookup 等无法匹配的类别保留回退，本轮不修改类别语义。

系统语言控制面板标题、状态标签及提示（不是 tool_display_language）：思考过程 · N次、执行过程 · N 步、… 已隐藏 N 步、思考中…、暂无执行步骤、截断/剩余行提示、legacy 状态及退出码标签等。英语保持原名称；繁体中文、日语、西班牙语提供对应翻译。避免改变其他现有文案语义。

## 6. 事件模型与数据正确性

```mermaid
flowchart TD
  A[Claude / ACP / 其他 Agent] --> B[统一 Event]
  B --> C[Core ToolStep]
  C --> D[Feishu Renderer]
  D --> E[Card 2.0 full]
```

在 ToolStep 补充 StartedAt time.Time、FinishedAt time.Time；复用现有身份和结果字段。开始/结束优先记录 cc-connect 接收对应事件的时间，展示相对本轮开始的偏移与观察耗时，可能含排队与通信延迟。必须保证结束不早于开始，缺失开始或结束不虚构时长。

- ACP：sessionId + toolCallId，区分 pending/in_progress 与 completed/failed；开始事件已是终态、仅收到终态、重复终态、乱序更新时不推断实际时长；重复或迟到事件不得重置已确认起止时间。
- Claude：补充 tool_use.id 与 tool_result.tool_use_id 在 Event 的传递，使用同一调用标识关联，并测试并行、乱序结果及缺 ID。成功标志复用明确错误字段；不能把合成退出码冒充真实退出码。
- Codex/OpenCode/其他：核实适配器事件能力；没有可证明身份或终态时保守降级，不能为追求完整展示而误配工具。
- 只记录现有可见工具相关元数据；counts_only 保持计数路径，不为计时而积累无界明细。确保各 turn/session 隔离、停止和异常结束时的状态正确。
- 在保留 tool_max_len 和脱敏行为前提下，尽量先提取结构化关键入参再截断，避免短长度破坏 JSON。结果独立截断，不新增原始敏感数据持久化。

## 7. 展示上限与字节预算

总计数与保留记录分离。默认 10 条、紧凑双行保持不变。优先保留最近的记录；若最近一条已确认失败在窗口之外，用它替换窗口中最早的一条普通记录，不超过配置上限，并保持调用记录顺序。剩余显示本地化“已隐藏 N 步”（不再限定为前 N 步）。标题及 Footer 总统计不能因数量限制或 28,000 字节二次压缩而缩水；思考面板继续使用原有可见 lane 记录计数，不将事件数冒充模型真实思考次数，也不擅自改为 Footer 的 ThinkingCount 口径。

先在配置窗口内缩短普通参数/结果（180、80 rune 两级），错误结果保留更大预算（450、240 rune，不超过原有摘要）；仍超预算才减少明细窗口（至多 10、6、3、1 条），始终保留最近失败。隐藏条数为原始 lane 数减最终保留数。极端超限时在原正文之外尝试附加独立活动摘要（总步数、隐藏数量、最近失败），仅在整体 JSON 仍不超过 28KB 时附加；必要时只保留计数，若正文自身占满预算则沿用原正文兜底，不截断答案，不声称正文自身一定符合活动预算。新增布局实际客户端约束待验证。

## 8. 实施顺序与验收

| 阶段 | 工作 | 状态 |
| --- | --- | --- |
| P1 | 白底、浅灰边框、展开箭头；思考标题本地化 | 已实现，专项测试通过 |
| P2 | 33 种名称、提示国际化、独立语言配置 | 已实现，专项测试通过 |
| P3 | 工具/思考数量配置、正确隐藏数及压缩计数 | 已实现，专项测试通过 |
| P4 | 调用 ID、时间、耗时、明确状态 | 已实现，专项测试通过 |
| P5 | Compact 布局、独立结果长度、legacy 回退 | 已实现，专项测试通过 |
| P6 | 回归、部署验收、使用文档及知识维护 | 自动回归与仓库文档已完成；生产部署、视觉验收及中央知识库待确认 |

实施检查：
- 先覆盖配置缺省、全局/项目覆盖、显式 inherit、边界校验与热重载；确保旧配置读取兼容。
- 覆盖 33 种分类/图标映射、所有语言字典、未知名称、中文系统+英文工具和英文系统+中文工具；入参原文、脱敏和截断不受翻译影响。
- 覆盖成功、失败、运行中、未知、并行、乱序、重复事件、无 ID、停止、异常、权限等待、跨会话隔离；禁止伪造成功/时长。
- 覆盖长命令、长结果、1/10/20/50 条、两 lane、28KB 压缩与 fallback，总数、隐藏数正确。
- 覆盖 rich/full、counts_only、legacy、Footer、Header、Summary、流式正文及原有权限/停止/静默行为。
- 自动验证：定向 Core/Feishu/Config/Agent 测试，相关 race，go test ./...、go build ./...、go vet ./...；如全量测试受环境限制，记录准确范围及原因，不声明未通过的检查通过。
- 实际验收（部署门禁）：Claude 与 Hermes 各执行一轮两个可区分 ID 的同名工具并行，第二个先明确失败，第一个仍执行中时 /stop；核对结果不串行、失败行保留、未完成行未知且无耗时、总步数 2、停止终态不被迟到更新覆盖。另用长中文输出和超过 10 条普通记录夹一条早期失败压测 28KB，验证先缩短内容、再隐藏明细、总数不缩水、隐藏数准确且最近失败尽量保留。若 Agent 不支持并行，记录限制，不用串行测试代替。飞书手机/电脑、浅色/深色、语言切换、显式 reload；真实事件及客户端视觉不可由模拟测试代替。
- 部署前备份运行二进制及配置，按既有共享 launchd 服务部署/回滚流程，先获用户部署授权；新配置项仅在代码完成后写生产配置。提交/推送另行确认，不提交本机 backups/。

## 9. 实施证据（2026-12-04）

- P1–P5：共享面板样式、思考标题、33 种名称及提示的五语言字典、独立工具语言/布局/数量/结果长度配置、调用关联及观测时间、紧凑型渲染及容量压缩已实现。使用现有 Card 2.0 column_set + div 渲染；状态使用彩色文本符号 ✓/✕/…/?，保留原生分类图标，不引入未经验证的新状态 icon token。
- config/config.go、config/document_settings.go、cmd/cc-connect/main.go 接入配置解析校验、全局与项目覆盖、全局设置 API 保存、启动及显式 reloadConfig；未修改生产 config.toml。config.example.toml、docs/feishu.md、CHANGELOG.md 已同步。
- Core 记录事件接收时间，ACP 复用 sessionId/toolCallId，Claude 透传 id/tool_use_id；仅可靠终态关联耗时。入参先经平台现有详情提取和脱敏再限制展示长度。旧布局可通过 tool_display_style=legacy 回退；实际适配器字段缺失时保持未知。
- 新增回归：platform/feishu/rich_tool_display_test.go、core/rich_tool_timing_test.go、config/rich_tool_display_test.go，以及 Claude ID 测试。覆盖 33 种名称、语言覆盖、成功失败与未知、命令提取再截断、55 条记录的容量压缩、配置继承和非法值、并行调用及迟到结果。
- 定向 Feishu/Core/Config/Claude 测试通过。首次全仓 go test ./...：除 Claude 进程清理 TestForceKillCmd_KillsGrandchild 报 operation not permitted 外，其余包通过（含 Feishu/Core/Config/ACP）；该单测隔离复跑通过。日志 /tmp/cc-connect-rich-tool-display-full-20261204.log。不能将首次全量结果标为通过。
- 定向 go test -race：Feishu/Core/Config/Claude 通过；ACP 包命令无匹配测试，不计为 ACP race 验证。go build ./...、go vet ./...、git diff --check 通过。
- 官方 Card JSON 2.0 版本说明支持折叠面板嵌套分栏；实际飞书客户端的卡片 API 接收、窄屏样式、深色模式、热重载、真实 Claude/Hermes 调用和权限/停止端到端验收仍待部署后完成。未修改现有生产配置、未重启、未部署、未提交、未推送，保留 backups/。

主要源码位置：core/message.go、core/streaming.go、core/engine.go（appendRichToolUse、mergeRichToolResult）、core/i18n.go、agent/claudecode/session.go、platform/feishu/rich_tool_display.go、platform/feishu/feishu.go、config/config.go、config/document_settings.go、cmd/cc-connect/main.go。

## 10. 方案审查补强（2026-12-04）

- 已采纳三条审查约束；不新增配置，不调整默认 10 条或紧凑双行。
- 状态：拒绝 pending/in_progress 携带的临时 success/exit 值作为终态；同会话 ID 对齐，终态未确认显示未知；保留原始起止时间，不补造时长。旧布局也不把未完成的临时退出码显示为结果。
- 预算：优先保留最近一条已确认失败；先压内容再减记录，失败摘要有更大压缩预算。五语言隐藏提示均去掉“前”。在正文有剩余预算时保留独立兜底活动摘要，正文无剩余预算则原样保留答案。
- 新增自动化测试：早期失败固定窗口及 1 条边界、长中文文本先压缩后减少记录、最终 JSON 字节数/隐藏数、极端兜底正文不变、临时成功字段不完成工具、停止终态未知、Claude/ACP 事件模拟并行乱序失败后停止、ACP 原始消息映射。专项测试已通过。
- 本轮验证：Core/Feishu/ACP/Claude 专项与定向 race 均通过；go build ./...、go vet ./...、git diff --check 通过。全仓复跑中 Claude、ACP、Core、Config、Feishu（98.310s）等包通过；OpenCode 的 TestAvailableModels_BackgroundRefreshUpdatesDiskCache 因临时目录清理 directory not empty 首次失败，隔离复跑通过。全仓命令达到 120 秒执行上限，未获得剩余平台的完整结果，不能认定全仓通过。日志 /tmp/cc-connect-rich-tool-review-20261204.log。
- 真机 Claude/Hermes 组合场景、飞书显示、实际 API 和热重载仍待授权部署后验收；未将模拟测试称为实机通过。
