# HANDOFF — cc-connect

## 2026-12-02：上游同步、生产部署与实测验收

- **隔离工作树**：`~/tujia_workspace/.webcodex-worktrees/cc-connect-ba289db5`，
  分支 `sync-upstream-1201`，基于 `8c5d4fe8`，合并
  `upstream/main@af4e75d9`；初始 16 个冲突全部解决。
- **保留本地功能**：通用 ACP、Hermes、CodeBuddy 模型预热和权限 Profile；
  飞书 Thread/ACK/Quote、长表格分片、counts_only 非阻塞异步刷新、
  工具/思考计数及 Stop 终态。
- **安全与稳定修复**：保留上游日志脱敏，补齐飞书 user:owner 解析、
  卡片 session key 形态及群/平台归属校验、Delete Mode 表单 key，
  拒绝跨用户私有会话写操作；Core orphan queue 纳入 turnWg。
- **最终自动化门禁**：最终代码 `go test ./... -p 1 -count=1 -timeout=210s`
  退出码 0（Core 44.571s、Feishu 96.580s）；build、vet、diff check 通过。
  Codex codex-auto-review 独立审查完成，最终 nil dedup receiver finding
  经源码和定向测试确认误报（IsDuplicate 支持 nil receiver）。
- **部署**：北京时间 2026-12-02 07:17:24，arm64 no_web 二进制已替换，
  SHA256 `b9a3b47adaeae727fd7c42b6aa56213acb90e005b5b8a677fe146be76f194aa6`。
  旧二进制备份 `~/tujia_workspace/cc-connect/cc-connect-arm64.bak-20261202_071719-pre-sync-1201`。
  PID 91338 → 4957，P1-06 重启后 PID 33110，五项目均 platform ready，API socket 正常。
  未修改生产配置；用户自行验证了模型切换。
- **飞书真实 E2E**：使用两个途家 Bot 双向 @ 触发，发送成功由 CLI 确认，
  回复和 UI 由用户确认（不回读群消息）。13 项完整通过、1 项部分通过、
  1 项主动跳过、0 项已确认失败；具体矩阵见 SYNC-GUIDE.md §9。
- **剩余边界**：普通文件附件未验证；P0-04 用户级卡片权限测试主动跳过，
  当前话题级共享会话不具备个人 owner 语义；五项目各自完整 E2E 未覆盖。
  非 ACP keep-alive CancelTurn 潜在旧事件循环竞争仍待独立回归；
  ACP 保留 RequiresRestartAfterCancel。
- **工作区边界**：先提交、推送隔离同步分支，再合入主工作区新增文档；
  不混入 Summary/Header 新功能，不覆盖主工作区未提交改动或 backups/。
  本次提交只补验收文档，业务代码仍与已经部署的候选一致。

## 2026-12-02：飞书卡片摘要（preview）取值链 — 实测结论

### 结论

飞书卡片在「会话列表 / 聊天栏预览 / 话题折叠卡片底部的最新回复预览」显示的文字，按以下优先级取值：

1. `config.summary.content` — 显式设置，最高优先级，通吃上述所有预览位
2. `header.title` — 卡片有标题组件时
3. body 中**第一个文本节点** — 包括 `column_set` 里第一个 `div` 的文本；只取一个、不拼接
4. 都没有 → 显示「卡片消息」

例外：**话题折叠卡片顶部那行蓝标题**只取根卡片的 `header.title`，`config.summary` 不接管该位置。

`config.summary` 只影响预览文字，不改变卡片内部的渲染结果。

### 实测证据（2026-12-02，群里 7 组对照，消息已全部撤回）

| 卡片形态 | 预览显示 |
|---|---|
| 有 header + summary | summary 内容 |
| 有 header、无 summary | header.title |
| 无 header，首元素 `column_set`（程小帮 / 用时 44 秒）+ 正文 | 仅「程小帮」——取第一个文本节点 |
| 无 header，正文为第一个文本 | 正文 |
| 话题内回复带 summary | summary 内容 |
| 话题内回复有 header | header.title |
| 无 header + summary（legacy 根消息与话题内回复） | summary 内容 |

### 与现有实现的关系

- `platform/feishu/feishu.go` 的 `marshalReplyCard` 与 `buildRichCardJSONBytes` 都**没有设置** `config.summary`。
- `buildRichCardJSONBytes` 在 `countsOnly` 模式下把正文摘要拼进 `header.title`（`headerTitle = "Done · " + richCardAnswerSummary(markdown)`），所以群聊摘要显示的是正文——那是 header 被改写的结果，不是 summary。
- **已知缺陷**：拼摘要仅有 `if countsOnly` 分支（`feishu.go:8838-8843`）。`rich_activity_mode = "full"` 时 Done 卡片的 `header.title` 只写 `Done`，群聊预览也就只有 `Done`，正文摘要完全丢失。legacy 走 body 首文本，反而正常。
- 官方字段：`config.summary.content`，见 https://open.feishu.cn/document/feishu-cards/card-json-v2-structure

### 卡片摘要与标题模板（2026-12-02）

**目标**：让卡片预览摘要可配置，不再依赖自动提取或被 `header.title` 改写。

**现状**：三处卡片构建都没有写 `config.summary`。

| 函数 | 位置 | 现有 config 字段 |
|---|---|---|
| `marshalReplyCard` | `platform/feishu/feishu.go:6061` | 仅 `width_mode` |
| `buildRichCardJSONBytes` | `platform/feishu/feishu.go:8763` | `streaming_mode` / `update_multi` / `enable_forward_interaction` |
| `buildProgressCardJSONFromPayload` | `platform/feishu/feishu.go:6541` | 仅 `wide_screen_mode` |

唯一的间接控制是 `richCardAnswerSummary()` 把正文摘要拼进 `header.title`（仅 counts_only 模式），不是 summary。

**方案选型**（推荐 B）

| 方案 | 做法 | 影响面 |
|---|---|---|
| A | 改 `BuildRichCard` 签名加 summary 参数 | 改接口契约，3 个调用点 + 1 个实现 |
| B（推荐） | 新增可选接口 `CardSummarySetter`，core 注入渲染闭包 | 与 `RichCardCountsRenderer` / `RichCardTextStreamer` 同模式，零破坏 |
| C | 配置直接交给 platform 渲染 | platform 拿不到 Model/Elapsed 等 core 侧数据，不可行 |

**配置项**（`[display]` 与 `[projects.display]` 均支持）

```toml
card_summary_template = "{{.Agent}} · {{.Summary}}"
```

- 变量：`{{.Agent}} {{.Model}} {{.Effort}} {{.Elapsed}} {{.FirstLine}} {{.Summary}} {{.Ctx}}`
- `{{.Summary}}` 复用 `richCardAnswerSummary()`（跳过代码块/表格，截 28 字）
- 不配置或空串 → 保持现状，不写 `config.summary`

**注入点**

```go
// core/streaming.go 新增可选接口
type CardSummarySetter interface {
    SetCardSummaryRenderer(fn func(markdown string, streaming bool) string)
}
```

core 在 `setDisplay` 之后解析模板并注入；feishu 在三个构建函数里统一调用，把结果写进 `config.summary.content`。

注入范围**与 `card_mode` 解耦**，三个入口全覆盖：

| 入口 | 覆盖的模式 |
|---|---|
| `marshalReplyCard` | legacy（默认） |
| `buildRichCardJSONBytes` | rich（full / counts_only） |
| `buildProgressCardJSONFromPayload` | 进度卡 |

legacy 本身没有 header，预览原本只能取正文首段（经常是无意义的开场白），配置模板后可替换为规整文案，价值更明显。注意：**只有配置了模板才会改变预览**，未配置时 legacy 行为保持原样。

**与现有 header 拼摘要的关系（职责拆分）**

`buildRichCardJSONBytes` 现在把正文摘要拼进 `header.title`（`headerTitle = "Done · " + richCardAnswerSummary(markdown)`），注释写明目的是 "The title is also used as the Feishu conversation-list preview"——这是在 `config.summary` 缺失时的绕路方案。

引入 summary 后职责拆分：

| 位置 | 之前 | 之后 |
|---|---|---|
| `config.summary.content` | 不存在 | 预览文案，由 `card_summary_template` 控制 |
| `header.title` | 状态 + 正文摘要（兼职预览） | 状态 + 简短标识（专职卡片内展示） |

联动规则：**配置了 `card_summary_template` 时不再往 header 拼摘要**，避免同一段文案在预览和标题中重复；未配置时行为与现在完全一致，保证向后兼容。

`richCardAnswerSummary()` 保留，供 `{{.Summary}}` 变量复用，仅调整调用位置。

header 拼摘要仍有独立价值，不要直接删除：用户点开卡片或浏览话题时，顶部标题是唯一能表达"这条是什么结论"的入口；卡片被截图转发后，summary 不随转发消息走，header 里的文字可能是唯一留存的结论。

**header 模板化：摘要换元信息（必须与 summary 同批实施）**

不把 `Done · 摘要` 硬编码改成一两种固定格式，而是给 header 一个配置模板，与 `footer_template` 对称。用户可自行决定信息分布：header 放状态和耗时，footer 放 model/ctx/tools，或两边都放做强化。

```toml
[projects.display]
card_header_template = "{{.StatusText}} · {{.Elapsed}}"
footer_template      = "{{.Model}}{{if .Effort}} · {{.Effort}}{{end}} · ctx {{.Ctx}}%"
```

变量白名单（与 footer 共用 `footerTemplateData`，额外暴露两个）：

| 变量 | 说明 |
|---|---|
| `{{.Status}}` | 状态枚举：done / error / stopped / working |
| `{{.StatusText}}` | 已 i18n 的状态文案：Done / Error / 思考中… |
| `{{.Elapsed}}` | 本轮耗时 |
| `{{.Ctx}}` | 上下文占用百分比 |
| `{{.Tools}}` / `{{.ToolCallsText}}` | 工具调用数 |
| `{{.Thinking}}` / `{{.ThinkingEventsText}}` | 思考事件数 |
| `{{.Model}}` / `{{.Effort}}` / `{{.Agent}}` | 模型与 Agent 信息 |

**不做「只支持数值型变量」的裁剪版**：footer 已使用 Go `text/template`，解析、缓存、fail-open 都是现成的；阉割成 `{{.Elapsed}}` 硬替换反而要另写一套替换逻辑，还失去 `{{if}}` 条件能力（比如「有 ctx 才显示」）。正确的收敛方式是「完整模板 + 受控变量集」。

三条硬约束：

1. **长度限制**：渲染后按 rune 截断到 32（新增 `card_header_max_len`，默认 32）。手机端 header 宽度有限，把 model/ctx/tools 全塞进去会被截断得很难看。
2. **状态色不受模板影响**：header 的 `template`（green/red/blue/grey）继续按 `CardStatus` 计算，模板只换文字，避免把红色错误卡写成绿色。
3. **fail-open**：模板解析或渲染失败时回退到现有 `headerTitle`，不能让卡片发不出去。

默认空串 = 完全走现有逻辑（`Done · 正文摘要` / `Done`），配置后才接管。

`richCardAnswerSummary()` 在配置模板后没有调用点，保留供 `{{.Summary}}` 变量复用。

**依赖关系（重要）**：header 模板化与 summary 注入**必须同批上线**。只改 header 不改 summary，群聊预览会从「正文摘要」退化成「Done · 44 秒」，信息量反而比现在更少。只有 summary 先保证预览有结论，header 才能安全地退化为元信息。

**实施顺序**

1. 上游同步已在 `sync-upstream-1201` 完成部署验收与提交（`5da10b7a`）；后续基于本次合并后的分支开发。
2. 落地 `card_summary_template` 注入（三入口全覆盖）
3. 落地 `card_header_template`：变量注入、32 字截断、fail-open；撤掉 Done 分支的 `richCardAnswerSummary` 硬编码
4. 验证矩阵：rich(full) / rich(counts_only) / legacy / 话题内回复，四种形态分别确认「预览显示 summary」且「header 按模板渲染」
5. 回归 `go test ./platform/feishu ./core`

**必须实测**：飞书流式模式下 summary 默认变为「生成中」，显式设置 content 是否被覆盖、结束后是否需补一次更新——只能真发卡片验证。

**测试**：模板渲染单测（含渲染失败 fail-open 回退）、三种卡片 JSON 断言、`go test ./platform/feishu` 全包回归。

**工作量**：约 200–300 行。

**前置依赖已解除（2026-12-02）**：上游同步已完成提交并推送 `5da10b7a`，本规划合入同步分支，主工作区本身暂未切换。具体代码行号以当前隔离分支为准。

**实现记录（本隔离工作树）**：新增 `[display]` / `[projects.display]` 的 `card_summary_template`、
`card_header_template` 与 `card_header_max_len`，项目字段逐项覆盖全局，空字符串可显式关闭继承，默认标题
上限 32 rune。启动和配置 reload 都将配置下发给可选 Feishu 能力；Feishu 在配置时解析模板，单卡渲染失败
保留默认摘要/标题。摘要写入 `config.summary.content`，覆盖 legacy 回复、progress preview 与 rich card，
Done 标题仅在摘要模板渲染成功时移除重复正文摘要。标题颜色仍由 status 决定，headerless legacy 不创建标题。

**审查修复（CARD_TEMPLATE_REVIEW.md）**：Core 使用每轮值快照传递 Agent（优先实际 CLI 显示名）、Model、
Effort、Ctx、Elapsed 与工具/思考事件计数；Rich full/counts_only 直接传入渲染调用，legacy preview 以
受锁保护的 context 快照更新，普通回复和 outbox 通过复制 reply context 持久化数据。无真实数据的字段保留空值。
Feishu 的 PATCH/PUT 终态 Footer 路径、状态更新及超限回退保留 Summary；仅启用 Header 时以旧标题保留预览。
Progress card 原有增量 partial_update_setting 同步 Summary，不强制替换整卡。FirstLine 与 Summary 共用
纯文本提取逻辑。标题文本本地化，颜色保持状态控制；0 长度使用默认 32，headerless 卡片不新增标题。

**当前验证**：Core/Feishu/Config 定向回归通过，覆盖真实 turn 数据、两种 rich 模式、四种状态、legacy
PATCH/PUT 终态、并发隔离、progress 增量更新、fallback、outbox 数据序列化与配置继承；go build ./... 通过。
全仓库串行回归首轮受 300 秒 Runner 执行预算限制而超时，已返回的包全部通过（含 Core 45.942s、Feishu 99.284s、Config、CLI）；Slack 后的剩余包单独补跑，退出码 0（Telegram 150.255s），两批覆盖全部 Go 包，未报告测试失败。二次 Codex 只读审查未报告明确正确性问题。最终 N-1 文档修正与 O-2 单一去重缓存合并后，Feishu 全包测试（98.535s）、Go Vet、diff check 均通过。

**生产部署与实测（2026-12-02，北京时间）**：
- 08:51 部署 arm64 no_web 二进制，SHA256 `061d5bddadbe45e9cd72b9f958cccd27fb4f38fc0c2c5feefb430eee0ecec278`，PID 33110 → 26826；五项目 platform ready，API socket 正常。
- 回滚备份：主工作区 `cc-connect-arm64.bak-20261202_085142-pre-card-template`，配置 `~/.cc-connect/config.toml.bak-20261202_085142-pre-card-template`。
- T01 默认兼容性：09:24:24 复测发送，用户确认通过。
- T02 Summary/Header 独立展示：09:29:55 Hermes 热重载，09:30:08 发送，09:30:27 rich counts_only 终态更新成功，用户确认通过。
- T03 会话元数据：09:31:41 热重载，09:31:56 发送，09:32:12 终态更新成功（tools=4、thinking_events=15），用户确认通过。底层未提供的元数据允许为空；未逐字段记录客户端值。
- 09:33:28 移除仅用于 T02/T03 的三个项目级临时模板配置并热重载成功，生产配置与部署前备份逐字节一致；PID 仍为 26826。
- T04 rich full：09:35:18 发送，09:36:11 终态更新成功（tools=2、thinking_events=131），用户确认完整活动面板及预览/标题展示通过。
- T05 legacy + progress_style=card：09:37:15 发送，09:37:28 turn complete（tools=2、thinking_events=61），用户确认独立进度卡、最终回复及摘要通过。
- T06 legacy stream：09:37:28 发送，09:37:39 turn complete（tools=0），用户确认流式正文与最终摘要/Footer 通过；INFO 日志未单独记录实际流式更新调用。
- 09:38:15 恢复原 counts_only 配置并热重载成功，生产配置与部署前备份逐字节一致，PID 仍为 26826。
- 09:39 用户确认 T04～T06 均通过。T01～T06 全部通过，覆盖 Hermes ACP 的 rich counts_only、rich full、legacy progress 与 legacy stream 客户端展示。停止/错误、超限回退等边界有自动化覆盖，未单独进行本轮客户端 E2E。
- 正式配置：09:42～09:52 为 `tujia-feishu-hermes` 与 `tujia-feishu-agent-claude` 启用正文摘要和「状态 · 步数 · 耗时」标题，切换为 rich/full，thinking_messages=false、tool_messages=true；保留原 Footer 和各项目截断配置。耗时沿用原本地化秒/分/小时格式，模板仅去掉中文「用时」前缀；零工具调用显示 0 步。两项目热重载成功，用户于 10:08 确认无问题。空 Thinking 占位及 Footer 思考计数仍属现有行为。
- 生产继续运行已验收二进制，正式配置仅保存在本地 ~/.cc-connect/config.toml，不纳入 Git。源码交付分支为 sync-upstream-1201，主工作区源码尚未合并。

## 2026-11-19：CodeBuddy ACP 权限模式切换（历史交接）

### 当时运行状态（2026-11-19，不代表当前后端）

- **项目**：tujia-feishu-hermes，通过共享 cc-connect 服务运行 CodeBuddy ACP。
- **当前后端**：codebuddy。
- **当前权限模式**：bypassPermissions。
- **CodeBuddy 启动参数**：["--acp", "--permission-mode", "bypassPermissions"]。
- **ACP 初始会话模式**：bypassPermissions（由 mode 字段在 session/new 后通过 session/set_mode 应用）。
- **配置已持久化到两个位置**，两处必须保持一致：
  1. ~/.cc-connect/config.toml：tujia-feishu-hermes 项目的 [projects.agent.options]。
  2. ~/.cc-connect/acp-switch/tujia-feishu-hermes/state.json：profiles.codebuddy。
- **备份**：~/.cc-connect/backups/codebuddy-bypass-permissions-20261119_104800/（切换前的 config.toml 与 codebuddy-state.json）。
- **运行验证（2026-11-19 10:48）**：共享服务重启后 PID=33062；五个项目全部 platform ready；启动后 ERROR=0；cc-acp check codebuddy 的 ACP initialize PASS；cc-acp use qodercn --dry-run 能正确生成切换计划，未实际切换。
- 本次只改了上述两份本机配置和本交接文档；未改 tools/cc-acp-switch.py，未修改其他项目、未提交、未 Push。

### 两种模式的持久配置

cc-acp 的 tools/cc-acp-switch.py 将 mode 纳入 Profile 字段（FIELDS），切换 Agent 时按 state.json 中目标 Profile 的值生成项目配置。因此，**只改 config.toml 或只改 state.json 都不正确**：两处不一致时，cc-acp 会以 ACP configuration modified outside switcher 拒绝继续切换。

| 模式 | args | mode |
|---|---|---|
| bypassPermissions | ["--acp", "--permission-mode", "bypassPermissions"] | "bypassPermissions" |
| 默认授权 | ["--acp"] | 删除该字段（不要写 "default"） |

对应位置：

- config.toml：在目标项目 [projects.agent.options] 中设置 args；bypassPermissions 时增加 mode = "bypassPermissions"，恢复默认时删除 mode。
- state.json：在 profiles.codebuddy 中同步设置 args 和 mode；恢复默认时将 args 设为 ["--acp"] 并删除 mode。
- 修改前必须备份两份文件；用临时文件 + 原子替换写入；修改后分别解析 TOML/JSON，并逐项确认两个 Profile 一致。保留 work_dir、reset_on_idle_mins 等不属于 Profile 的项目配置。

### 如何在两种权限模式之间切换

#### A. 只切换 CodeBuddy 权限，不更换 Agent

当前 CodeBuddy 已经是活动后端。权限配置改变后，当前进程不会自动重读 config.toml，需要重启共享服务才能让新进程及新 ACP 会话使用新设置。

1. 备份 config.toml 和 state.json。
2. 按上表同步修改两个文件。
3. 验证 TOML/JSON 可解析，且 profiles.codebuddy 的 cmd、args、extension、display_name、mode 与活动项目配置字段一致。
4. 运行 ~/.local/bin/cc-acp check codebuddy。这只做 ACP initialize 探测，不创建聊天会话，也不单独证明权限行为。
5. **确认全部五个项目都没有活动任务或 Cron 后**，再重启共享服务：

   ~~~bash
   launchctl kickstart -k "gui/$(id -u)/com.cc-connect.service"
   ~~~

6. 验证 cc-acp status、服务 PID、五个项目全部 platform ready，且启动后没有 ERROR；再检查配置仍一致。

注意：当活动后端已经是 CodeBuddy 时，cc-acp use codebuddy --yes 会因 already using codebuddy 直接返回，不会应用权限配置变化，也不会重启；不要把它当作权限切换命令。

#### B. 在 CodeBuddy 与 QoderCN 之间切换 Agent

cc-acp 会从 Profile 读取目标 Agent 的启动参数和模式，并更新活动项目配置、保存/隔离 ACP 会话快照，再重启整个共享服务。CodeBuddy 的 bypassPermissions 保存在自己的 Profile 中，所以切到 QoderCN 再切回来会恢复该模式。

~~~bash
# 先查看状态和目标 Profile
cc-acp status
cc-acp list

# CodeBuddy -> QoderCN：先预演，再确认执行
cc-acp use qodercn --dry-run
cc-acp use qodercn --yes

# QoderCN -> CodeBuddy：先预演，再确认执行
cc-acp use codebuddy --dry-run
cc-acp use codebuddy --yes
~~~

--yes 只是确认“将重启整个 cc-connect 服务”，**不是活动任务安全检查，也不会自动等待任务完成**。每次真正切换前都必须自行检查全局空闲。切换器会创建事务备份并隔离会话快照；如切换失败，按它输出的事务目录和 cc-acp recover 流程处理，不要手动删除 pending.json。

#### C. 仅临时切换当前 ACP 会话

可以在飞书当前会话使用 /mode default 或 /mode bypassPermissions（以 CodeBuddy ACP 实际公布的模式列表为准）。这是当前 cc-connect 进程中的会话/Agent 模式选择，不等同于修改持久 Profile；服务重启后会按上述配置重新应用启动模式。

### 共享服务重启安全门禁

cc-connect 是五个项目共用的 LaunchAgent。重启会同时影响：

- opencode-workspace
- workspace
- tujia-feishu-agent-claude
- my-feishu-hermes-codex
- tujia-feishu-hermes

重启前必须确认：

- 所有项目没有正在执行或排队的消息；每个已开始的 turn 都有对应的 turn complete 或明确取消终态。
- 没有正在执行的 Cron（cron: executing job 与 cron: job completed 数量/任务对应）。
- 最近一次完成之后没有新消息到达。
- 五个项目当前均已 Ready。

**cc-acp use ... --yes 本身不会做上述全局活跃任务保护。** 如果无法确认全局空闲，只能先保存配置和文档，不要重启；等任务完成后再执行。

### 安全边界与回滚

- CodeBuddy 本机 2.184.0 的 CLI Help 将 bypassPermissions 列为支持的权限模式；同时说明 HIGH/CRITICAL 风险操作仍可能要求确认。
- 不要为了追求完全无人值守而额外设置 CODEBUDDY_IS_SANDBOX=1。该变量启用的是 isolated-sandbox full pass，风险边界不同，本次没有设置。
- 恢复默认授权：将两处 args 改为 ["--acp"]，并从两处删除 mode 字段；备份后重启服务。不要只删除 CLI 参数或只改 mode。
- 恢复 bypassPermissions：将两处 args 和 mode 按上表设置，然后在全局空闲门禁通过后重启。
- cc-acp 的 CodeBuddy 内置默认预设仍是 ["--acp"]。这是有意保留的安全默认；当前 bypassPermissions 是本机 state.json 的持久 Profile 覆盖。**不要删除或重建 state.json**，否则可能回落到内置默认预设。
- 已验证历史日志出现 acp: live mode applied mode=bypassPermissions，说明 ACP mode 字段曾被当前 CodeBuddy ACP 接受；CLI 参数则负责进程启动时的默认权限模式。

## 2026-11-13：当前上游同步（优先阅读）

- **分支**：`sync-upstream-1113`，基于本地稳定定制分支
  `refactor/acp-provider-extension-1022@b8c38dcd`，合并
  `upstream/main@bedd04db`；下方 2026-09-30 起的叙述是历史记录。
- **代码整合**：12 个冲突文件已完成合并；保留 ACP 泛化、Hermes、
  CodeBuddy 模型预热、quiet 分隔符去重与飞书 ACK/Thread。
- **测试门禁**：ACP、Core、飞书全包，CUJ，Go build/vet 分别通过。
  全仓库串行 `go test ./... -p 1 -count=1 -timeout=210s`、
  `go build ./...` 和 `go vet ./...` 均已通过；真实飞书 E2E 仍未验证。
- **已知注意**：Core Cron 并行回归曾出现一次 10 分钟停滞，随后单项与
  Core 全包重跑通过；继续保留观察记录。
- **部署**：未构建用于部署的 arm64 二进制，未重启或改动运行中服务；
  未推送远端，也未将同步分支提升为稳定基线。
- **详细同步策略与冲突记录**：见 `SYNC-GUIDE.md` §8。


更新时间：2026-09-30。仓库：origin=kleinlsl/cc-connect（fork，已迁往 PineLu/cc-connect，push 有重定向提醒但可用），upstream=chenhg5/cc-connect（主仓库）。

## 2026-09-30 本地魔改：飞书长 Markdown 最终回复安全分片
- **现象 / 根因已用真实消息复现**：17:26 的一条最终回复共 `5475 rune`，历史全平台阈值 `4000` 会按换行切成 `3931 + 1543`；切点正好落在 Markdown 表格 body 中间，第二条没有 header / separator，飞书因此把剩余 `| ... |` 行当普通文本显示。根因是旧 `SplitMessageCodeFenceAware` 只保护 fenced code，不理解 Markdown table。
- **平台级最终回复预算**：`core.FinalReplyLengthProvider` 允许平台覆盖 completed/final reply 的 rune budget；飞书实现 `MaxFinalReplyRunes() = 6000`。其他平台继续走全局 `4000`，thinking/tool/progress 等 side-channel 限制也不随之放大。
- **Markdown-aware splitter**：跨 chunk 的表格按完整行切分，续块自动重复 `header + separator`；fenced code 原有关闭/重开语义保留。若表头或任一单行长到无法在预算内维持合法表格，则整张表降级为 fenced text，再由 code-fence splitter 安全拆分，优先保证内容完整和 Markdown 有效。
- **footer 长度预算**：final body 通常仍按平台完整预算切；只有“最后一块 + inline footer”会超预算时才扣除 footer 开销重新切分，避免名义上 6000 但最终 payload 超预算。
- **outbox 升级兼容**：`OutboxItem` 持久化 `SplitVersion` / `SplitMaxRunes`，首次发送前必须先把 split plan 落盘；重放沿用原 chunk 边界。旧的 zero-version outbox item 明确按历史 `4000 + code-fence-only` 算法重放，避免升级后 `SentChunks` 指向不同边界造成漏发/重复。
- **与实时预览的关系**：`stream_preview=true` 时正文通常在同一条飞书消息中持续 `UpdateMessage` 并原地 finalize，因此未必触发 final splitter；`progress_style=card|legacy` 控制的是 thinking/tool 进度展示，是另一套机制。splitter 主要覆盖 preview 不可用/降级/fallback 以及普通 final-send 路径。
- **真实 E2E（2026-09-30 19:09）**：临时设置 `progress_style="legacy"` 且 `[stream_preview] enabled=false` 强制命中 final-send；Agent 实际生成 `7953 rune / 100` 行表格，部署代码拆为 `5952 + 2028` 两块，两块均从 `| idx | payload |` + `|---|---|` 开始，用户在飞书确认实际看到两条正常表格消息。测试后已恢复生产配置 `progress_style="card"`、`stream_preview=true`。
- **部署 / 回滚**：本轮实测二进制 SHA256=`44080591d4855e240504e31147a76eb644242f80bdd141ee2b44401edaa81677`；部署前备份 `cc-connect-arm64.bak-20260930_183450-feishu-table-split`。正常重启仍使用 `launchctl unload` → `sleep 2` → `launchctl load`。
- **验证**：定向 splitter/footer/outbox/Feishu 测试通过；开发阶段完整门禁 `go test ./... -count=1`、`go build ./...`、`go vet ./...`、`git diff --check` 均通过，独立 Codex 多轮只读 review 最终无阻断/中等级问题。提交前复跑时全量测试仅在未改动的 `agent/claudecode TestForceKillCmd_KillsGrandchild` 偶发一次 `operation not permitted`；该用例随后 `-count=5` 全过、整个 `agent/claudecode` 包复跑也通过，build/vet/diff-check 继续通过，按既有 Unix 进程测试抖动记录。
- **维护原则**：后续同步上游时不要只保留“6000”而丢掉 table-aware split 与 outbox split-plan 兼容；三者共同构成这次修复。业务 Markdown 样式仍属于 Skill/Builder，cc-connect 这里只负责协议兼容和传输可靠性。

## 当前目标
1. **【已提交·未验证未部署】`/models` 内置命令**（提交 `d96e5972`，10 文件 +969/−14）：
   `core/interfaces.go` 新增 `ModelLister`/`ModelDetail`；`core/engine.go` 内置 `/models`
   （卡片下拉选中直切，无卡片平台降级文本）；`agent/acp/model_list.go` 读 Hermes
   profile 配置+缓存（离线可用）；`agent/claudecode` 包 `AvailableModels()`；footer
   切后即时刷新（`acpSession.SetModel`）；`runForwardedCommand` 改返回 `(string,error)`。
   回归测试 3 项全绿。**二进制尚未编译部署**（当前运行仍是 16:13 版），已 push（2026-09-13）。
   详见知识库 `cc-connect-knowledge.md` §十二。
2. **【已修复并上线】问题 A**：Hermes(ACP) 长任务结束后「最终回复在飞书发两遍」。三层修复 + 回归测试完成，已上线（提交 `6157c133`）。
3. **【已部署·待实测】问题 B**（已提交 `aba8824c`）：ACP 状态行 `in` 显示会话累计值（in 21.1M 超 1M 窗口）。
   修复方式：`ContextUsage` 加 `CumulativeInputTokens` 标记，ACP 置位，footer 的 `in` 改用 `UsedTokens`、`cw/cr` 省略。
   **已编译 arm64 并重启部署（PID 7830，2026-09-10 23:14:02 启动）**，待飞书给 hermes-tujia 发长任务消息实测。
4. **【已部署·已提交】`stripModelFillerLines` 过滤**（`53fc21ea` + 注释修复 `d7adf66a`，与问题 B 同一次部署）：
   部分模型（实测 muse-spark / provider=opencode-free，低频偶发）在 tool call 间吐 U+25FC "◼" 进度符号，污染飞书可见消息。
   过滤纯 ◼ 行（入口 `buildReplyContent`、`buildCardJSON`），日志/存档保留原始内容。
   **注意**：当前日志里能查到的 6 个 ◼ 均为用户自己发的飞书消息原文（2026-09-09 讨论本问题时的发言），不是模型输出残留；
   新二进制上线后再出现泄漏才算真触发。
5. 工作区干净。**【已上线】sync-upstream-0913**（提交 `3de24d79`，12 文件 +1426/−70，已推远端，已编译部署）：
   上游 3 commit（`3a6534d5` 飞书回执 reaction + `312144c2` codex stdio + `757b4df0` cron 睡眠钳制）。
   `feishu.go` 1 文件冲突（replyContext 结构体 + dispatch 入口），解法：字段全保留，dispatch 经新增
   `dispatchWithReceiptAck` 让文本 ack 与 reaction 共存；`sendAckAndGetThreadID` 加 `client nil` 保护。
   上游 receipt 测试 13 FAIL + 1 hang：根因是分支文本 ack 同步发 reply，抢了 mock 的一次性 `close(started)`；
   修法是 mock 加 reply 路径放行（5 处，`receipt_ack_test.go`），产品逻辑不动。全量 `go test ./platform/feishu/...` 绿（65s）。
   线上 hermes-tujia 已配 `ack_emoji = "Get"`，回执 reaction 飞书实测生效。

## 当前分支
`sync-upstream-0913`（本次 sync 分支，HEAD=`3de24d79`，已 push）。`feat/strip-model-filler`、`sync-upstream-0905`、`main` 均已 push（2026-09-13）。

## 当前 commit
- HEAD=`3de24d79`（`sync-upstream-0913`）。本波新增：
  - `1603e948` docs: HANDOFF push 状态同步（`feat/strip-model-filler` 上）
  - `3de24d79` merge: upstream/main 2026-09-13（12 文件，receipt reaction + codex stdio + cron sleep）
- 之前：HEAD=`96d2a0ee`。本波 4 个提交：
  - `aba8824c` fix(acp): 状态行 in 改用上下文占用（问题 B，6 文件 +213/−18）
  - `d7adf66a` docs(feishu): stripModelFillerLines 注释断句笔误修复
  - `53fc21ea` feat(feishu): 过滤模型进度符号 ◼ 纯符号行（feishu.go +37 / feishu_test.go +30）
  - `96d2a0ee` docs: 交接文档同步
- 更早：`4df07e5e` footer_template ctxPct 修复；`6157c133` Hermes-over-ACP 支持 + outbox 重复发送根治（问题 A）；`9212f834` 上游 merge（v1.5.1-beta.1）。
- 二进制 `cc-connect-arm64` 现为 47.7M（`-s -w` 剥离后）；旧版 69.1M 备份两份
  （`.bak-20260909-174919` / `.bak-20260910_231332`），确认稳定后可清理。

## 已完成
1. **上游同步**（9212f834，33 文件）：feishu.go 我方 ack/thread 隔离/allow_p2p/卡片超链接/话题回显与上游群聊历史、大资源 Range 下载均保留。
2. **ack 开关** `ack_show_session_key`（默认 true；hermes-tujia 配 false 隐藏 `[session:..]`），含回归测试，已上线。
3. **ACP Hermes 回复状态行**（已上线）：`agent/acp/session.go` 报 usage/model；`core/engine.go` 方法版 `buildClaudeStatusLineFooter`（无 cw/cr 时省略该段，Claude 零变化）；文档 4.12/4.13。
4. **问题 A：outbox 重复发送根治（三层，已上线）**
   - **根因**：即时发送（sendFinalWithOutbox）与后台 replayer（sweep）是两个并发 goroutine，对同一回复无互斥、无幂等，只靠 Add 时 `NextAt=now+30s` 初始 grace 时间窗防撞；Hermes 长 turn + 本机慢发送跨过该窗，sweep 用独立路径再发一次，飞书无幂等去重 → 两条。样本 ob id `ob-8bd5b95834567ce1`。
   - **第 1 层 进程内互斥（`core/outbox.go`）**：OutboxItem 加 `immediateHeld bool json:"-"`；Add 即由即时路径持有，`dueLocked` 跳过 held 项（与发送耗时解耦，不再赌时间窗）；即时路径可重试失败 `Fail` 才释放交接 replayer，成功 `Complete` 删除；held **不持久化**，进程崩溃重启自动释放、恢复补发不受影响。
   - **第 2 层 平台幂等（飞书 uuid）**：OutboxItem 加持久化 `UUID`（Add 时 `uuid.NewString()`）；新增 `core/outbox_ctx.go`（`WithOutboxUUID`/`OutboxUUIDFromContext`）；engine 即时路径与 replay 路径都把同一 uuid 注入 ctx；`platform/feishu/feishu.go` 在 `replyMessage`/`createMessage` 底层出口把 uuid 设进请求体 `body.Uuid`（飞书相同 uuid 1h 内至多成功一次）。非 outbox 发送 ctx 无 uuid，行为不变。
   - **第 3 层 日志 + 回归测试**：Add 补 `outbox: final reply parked for immediate send`（id/uuid/platform/session）；新增单测见下。
5. **顺带根治测试关停竞态（被 outbox 放大暴露）**：`Engine.Stop` 原先 cancel 后不等待后台 goroutine，测试 `t.TempDir` 清理时仍有写盘 → 偶发 `TempDir RemoveAll: directory not empty`（功能断言从不受影响、生产无此场景）。三处治理：
   - `core/outbox.go` 新增 `Stop()`（内部 runCtx/runDone，停 replayer 并等其退出；stopped 后 persist/remove 跳过磁盘 I/O）。
   - `core/engine.go` 加 `turnWg sync.WaitGroup`，3 处 `go processInteractiveMessageWith` 全部纳入；`Stop` 顺序=cancel→`sessions.StopPersistence()`→停 platform→关 agent session→`turnWg.Wait()`→…→最后 `outbox.Stop()`。
   - `core/session.go` 加 `StopPersistence()`（stopped 后 `saveLocked` 直接 no-op，任何后台 goroutine 都无法在关停后写 sessions.json）。
   - `core/cuj_test.go`：13 处 `NewEngine` 统一补 `t.Cleanup(func(){ x.Stop() })`（**注意：在 newCUJEnv 这类 helper 里必须用 t.Cleanup 而非 defer，defer 会在 helper 返回时就 Stop，导致 engine 当场报废、所有用例收不到回复——已踩过并修正**）。
6. **问题 B：ACP 状态行 `in` 累计虚高（已提交 `aba8824c`，待实测）**
   - **结论（已核实上游源码）**：不是 bug，是 ACP 协议口径。`acp/schema.py::Usage` 明确写
     `inputTokens` = "Total input tokens **across all turns**"；Hermes `turn_finalizer.py` 取
     `agent.session_prompt_tokens`，该计数器在 `turn_usage.py` 只 `+=`、`agent_init.py` 初始化后
     **整个会话从不重置**。长 turn 累加破窗是必然。`cachedReadTokens/WriteTokens` 同源累计，且是 prompt 的子集。
   - **为何 ctx% 正常**：占用走另一条通道 `usage_update.used`（`server.py::_build_usage_update` 用
     `_estimate_tokens(history)` 估算当前上下文），与 prompt usage 互不覆盖。
   - **采用方案 A（不改 ~/.hermes 第三方源码）**：cc-connect 侧标记 + 换口径。
     - `core/interfaces.go`：`ContextUsage` 新增 `CumulativeInputTokens bool`。
     - `agent/acp/session.go::absorbPromptUsage`：吸收 prompt usage 时置位。
     - `core/engine.go` 两处渲染：`in` 改用 `UsedTokens`；`cw/cr` 整段省略；累计且无 `UsedTokens`
       时 `in`/`ctx%` 均不渲染（fallback 求和会凭空编造占用，故限定 `!CumulativeInputTokens`）；
       `out` 保留（输出是真实新增，非重复计数）。
     - 单测 3 个：`_CumulativeInputUsesContextSize` / `_WithoutInputTokensSkipsIn` / `_SkipsCacheTierGrouping`；文档 §4.13.1。
   - **验证**：`go build ./...` OK；`gofmt` 干净；`go test ./core/ ./agent/acp/ -count=1` 全绿；已编译部署。
   - 已明确「不改」的相邻项：压缩边界 7%↔47% 瞬时错位（用户拍板不改），与本题无关。

## 未完成
### 1. 端到端实测（需用户在飞书手动触发）
- 给 **hermes-tujia** 项目发一条**长任务**（5 分钟以上）消息，确认：
  - 问题 B：状态行 `in` 不再破窗（原 `in 21.1M`，应变为当前上下文量级，如 `in 471.0k`）；
  - 问题 A：最终回复**只回一条**（可 grep `~/.cc-connect/logs/cc-connect.log` 的 `outbox:` 与 uuid）；
  - ◼ 过滤：回复中不再出现纯 ◼ 行。
- 短消息可能触发不到累计虚高，需真实长 turn。

### 2. 推送 / 仓库卫生（2026-09-13 已 push）
- 本地提交均已推远端（`sync-upstream-0913` + `feat/strip-model-filler` + `sync-upstream-0905` + `main`）。
- GitHub 提醒 origin 已迁移 `kleinlsl/cc-connect` → `PineLu/cc-connect`，当前 remote 仍可用（重定向），空闲时可改 remote URL。
- **切勿 `git add cc-connect-arm64*`**（二进制不入库，已在 .gitignore）。
- 清理二进制备份 `cc-connect-arm64.bak-*`（确认新版稳定后）。

## 验证命令
```bash
go build ./... && go vet ./core/ ./platform/feishu/
go test ./... -p 1
go test ./core/ -run TestCUJ -count=2
# 本波实际使用的交叉编译（no_web 标签 + 剥离符号）
CGO_ENABLED=0 GOARCH=arm64 go build -trimpath -tags 'no_web' -ldflags="-s -w" -o cc-connect-arm64.new ./cmd/cc-connect
# 部署：cp -p 备份 → mv .new 原子替换 → xattr -c，然后：
launchctl unload ~/Library/LaunchAgents/com.cc-connect.service.plist && sleep 2 && launchctl load ~/Library/LaunchAgents/com.cc-connect.service.plist
grep "is running" ~/.cc-connect/logs/cc-connect.log   # projects=3
```

## 验证结果
- **2026-09-13（sync-upstream-0913，已上线）**：main fast-forward 同步上游 3 commit 无冲突；
  `feishu.go` 冲突解完 `go build ./...` + `go vet` + `gofmt` 全干净；`go test ./core/...` 绿（19.7s）；
  `go test ./platform/feishu/...` 全绿（65s，含上游新增 receipt 7 用例）；交叉编译 arm64（50.3M）
  原子替换后重启，16:24:39 `cc-connect is running`，projects=3；hermes-tujia 配 `ack_emoji="Get"` 后飞书回执 reaction 实测生效。
- **2026-09-10（本波）**：`go build ./...` OK；`gofmt` 仅动过文件干净；`go test ./core/ ./agent/acp/ -count=1` 全绿；
  `go test ./platform/feishu/ -run TestStripModelFillerLines` 通过。交叉编译 arm64 成功（47.7M，Mach-O arm64），
  原子替换后重启，PID 7830，23:14:02 `cc-connect is running`，飞书消息正常接收处理。
- **2026-09-06（历史，问题 A 波次）**：`go test ./... -p 1` EXIT=0，45 包全 ok；CUJ count=2 全过；
  交叉编译后 PID 5849 上线。

## 风险 / 注意事项
- outbox 原则：「不丢」优先于「不重」；问题 A 是在保留 at-least-once 落盘补发骨架的前提下补全互斥+幂等，不是推翻。
- `Engine.Stop` 现在会 `turnWg.Wait()` 等待在途消息处理收敛（由 cancel + 关 agent session 驱动退出）；若未来新增不响应 ctx 的处理 goroutine，需一并纳入 turnWg，否则 Stop 可能变慢。
- 重启会 kill 在跑 hermes/claude 子进程，挑群里无在跑会话时。
- **不改 `~/.hermes` 第三方源码**（用户明确）。
- 日志盲区：cc 运行期看不到 Hermes 逐行 API call；Hermes 侧看 `~/.hermes/profiles/tujia/logs/agent.log` 与只读 `state.db`。
- **当前 3 个 project**（以 `~/.cc-connect/config.toml` 为准）：`workspace`=claudecode、`tujia-feishu-agent-claude`=claudecode、`hermes-tujia`=acp。
  （旧记录写的 `opencode-workspace`=acp 已不在配置中，本波启动日志 `projects=3` 与此一致。）
- 关键路径：plist `~/Library/LaunchAgents/com.cc-connect.service.plist`；运行配置 `~/.cc-connect/config.toml`（含 secret，不入库）；socket `~/.cc-connect/run/api.sock`；outbox 目录 `~/.cc-connect/outbox/`（正常应为空）。
- 遗留运维：飞书 Hermes 应用 cli_aaf783e8d5b99d1d 需补 `im:message.group_msg` 并发版（否则收不到不 @ 群消息，API 230027）；本机 :3003 网关 prefill 慢/偶发缓存不命中 cc 侧无解；1M 长上下文需网关侧加 [1M] 渠道。
- 任何文档/提交不得写入 app_secret 等凭证明文。
