# 飞书 (Feishu/Lark) 接入指南

本文档介绍如何将 **cc-connect** 接入飞书，让你可以通过飞书机器人远程调用 Claude Code。

## 前置要求

- 飞书账号（个人或企业均可）
- 一台可运行 cc-connect 的设备（无需公网 IP）
- Claude Code 已安装并配置完成

> 💡 **优势**：使用长连接模式，无需公网 IP、无需域名、无需反向代理（ngrok/frp）

---

## 快速配置（推荐）

如果你已经装好 `cc-connect`，可以直接用内置命令完成“新建机器人/关联已有机器人”，并自动写回 `config.toml`：

```bash
# 推荐：统一入口
cc-connect feishu setup --project my-project
cc-connect feishu setup --project my-project --app cli_xxx:sec_xxx

# 强制模式（一般不需要）
cc-connect feishu new --project my-project
cc-connect feishu bind --project my-project --app cli_xxx:sec_xxx
```

三者区别：

| 命令 | 作用 | 何时用 |
|------|------|--------|
| `setup` | 统一入口：无凭证走 `new`，有凭证走 `bind` | **默认就用这个** |
| `new` | 强制二维码新建（不接受 `--app`） | 明确要重走扫码新建 |
| `bind` | 强制关联已有凭证（必须 `app_id/app_secret`） | 明确只做凭证关联 |

补充：

- `setup --app ...` 与 `bind --app ...` 功能等价。

- `setup/new` 会在终端打印二维码和 URL，使用飞书/Lark 手机 App 扫码完成创建。
- `--project` 不存在时会自动创建该项目；若项目存在但没有 `feishu/lark` 平台，也会自动补一个。
- 写回配置时仅定点更新目标字段（`app_id`、`app_secret`、`allow_from` 等），尽量保留原有注释与排版。
- 该流程会回填凭证；通过扫码新建时，飞书通常会同时预配权限与事件订阅。
- 仍建议在开放平台核验：应用已发布、权限状态正常、可用范围符合预期。

---

## 第一步：创建飞书企业自建应用

### 1.1 进入飞书开放平台

访问 [飞书开放平台](https://open.feishu.cn/) 并登录你的飞书账号。

### 1.2 创建应用

1. 点击右上角「控制台」进入开发者后台
2. 点击「创建企业自建应用」

> 💡 **个人用户也可以创建**：飞书开放平台支持个人开发者创建应用，无需企业认证。

### 1.3 填写应用信息

| 字段 | 填写建议 |
|------|---------|
| 应用名称 | `cc-connect` 或你喜欢的名称 |
| 应用描述 | `Claude Code 远程助手` |
| 应用图标 | 上传一个喜欢的图标 |

---

## 第二步：获取凭证

### 2.1 进入凭据页面

在应用详情页，左侧导航栏点击 **「凭据与基础信息」**。

### 2.2 获取 App ID 和 App Secret

你会看到以下信息：

```
App ID:     cli_axxxxxxxxxxxx
App Secret: QhkMpxxxxxxxxxxxxxxxxxxxx
```

> ⚠️ **重要**：请妥善保存这两个凭证，后续配置 cc-connect 时需要用到。App Secret 只会显示一次，如果忘记了需要重置。

### 2.3 配置到 cc-connect

将凭证配置到 cc-connect 的 `config.toml` 中：

```toml
[[projects]]
name = "my-project"

[projects.agent]
type = "claudecode"

[projects.agent.options]
work_dir = "/path/to/your/project"
mode = "default"

[[projects.platforms]]
type = "feishu"

[projects.platforms.options]
app_id = "cli_axxxxxxxxxxxx"
app_secret = "QhkMpxxxxxxxxxxxxxxxxxxxx"
# domain = "https://open.feishu.cn" # 可选：覆盖运行时 API/WebSocket 域名
# enable_feishu_card = true  # 可选：关闭后统一回退纯文本回复
# knowledge_approval_root = "/absolute/path/to/AgentSync" # 可选：仅在指定飞书项目开启回合后确认卡
# knowledge_approval_node = "/absolute/path/to/node"      # 与上一项同时配置；节点需能运行 npm
# thread_isolation = true    # 可选：按飞书 thread/root 隔离群聊会话
# session_key_strategy = "hybrid" # 可选：群聊按 thread 隔离，私聊按用户隔离；首次 ack 会进入飞书话题
# ack_show_session_key = true   # 可选：ack「收到，正在处理中...」是否附带 [session: ..] 会话标识，默认 true；设为 false 可隐藏
# group_reply_all_chats = ["oc_group_a", "oc_group_b"] # 可选：仅指定群无需 @机器人
# group_chat_history_share = false  # 可选：共享未 @ 机器人的群消息作为下一次触发的上下文；消息本身不会触发回复
# solo_chat_reply_all = false  # 可选：群里只有一个人和这个机器人时无需 @；@ 了别人的消息仍不触发
# progress_style = "legacy"  # 可选：legacy | compact | card
# ack_emoji = "Get"           # 可选：消息被接受处理或入队时立即添加并保留的确认表情；默认禁用
# reaction_emoji = "OnIt"      # 可选：agent 处理期间的临时表情，结束后移除
# done_emoji = "none"          # 可选：agent 完成回复后添加的表情回复（如 "Done"）；设为 "none" 可禁用
# image_batch_window_ms = 500  # 可选：连续多图合批窗口（默认 500ms，详见下文）
# attachment_wait = "off"      # 可选：话题内未 @ 的附件如何处理，"off" | "mention"（详见下文）
# attachment_wait_secs = 1800  # 可选：attachment_wait = "mention" 时的暂存时长（秒）
```

> 如果应用没有交互卡片权限，或后台未配置卡片回调，可将 `enable_feishu_card = false`，让所有命令统一走纯文本回复，避免卡片发送失败后用户看不到内容。
> `group_reply_all_chats` 可使用逗号分隔字符串（如 `"oc_group_a,oc_group_b"`）或字符串数组。非空列表仅让指定群绕过 @ 过滤，并优先于全局 `group_reply_all` 和 `require_mention`；其他群保留原有提及、@all 和已参与话题的附件规则。未配置或为空时沿用原有默认行为。此设置不放宽 `allow_from`、`allow_chat` 或 `group_only`，私聊行为不变。
> 如果开启 `thread_isolation = true`，群聊里每个根消息 / reply thread 会对应一个独立 agent session；私聊行为保持原样。
> 如果设置 `session_key_strategy = "hybrid"`，群聊消息会优先使用飞书 thread/root 作为 session 边界；没有现成 thread 的群消息会以触发消息作为 thread 起点，ack 和后续回复都会 `reply_in_thread=true`，私聊仍按用户隔离。
> 定时任务投递、旧话题登记和迁移方法见[定时任务投递到原话题](#定时任务投递到原话题)。
> `group_chat_history_share = true` 时，cc-connect 只在内存中保留当前进程观察到的、允许访问的群聊 text/post 消息，并在下一次明确 @ 机器人且真正进入 agent turn 时注入；未 @ 的消息不会触发回复。`/status` 等由 cc-connect 处理的命令不会消费这段待处理上下文，`/new` 会清空对应主频道或话题的上下文。
> `ack_show_session_key = false` 时，ack（如「收到，正在处理中...」）不再附带 `[session: ..]` 会话标识，群里只看到纯提示；默认 `true` 显示，便于排查会话归属。该开关只影响展示，不影响会话隔离逻辑。
> `solo_chat_reply_all = true` 时，群成员恰好是一个人和这个机器人的群里，没有 @ 任何人的消息也会交给 agent；@ 了别人却没 @ 机器人的消息仍不触发。详见 [飞书单人群免 @](feishu-solo-chat.md)（[English](feishu-solo-chat.en.md) · [Русский](feishu-solo-chat.ru.md)）。
> 在 multi-workspace 模式下，`thread_isolation = true` 也会让每个话题独立绑定 workspace；在话题内执行 `/workspace bind <name>` 不会影响同群的其他话题。已有的群级 binding 会保留为默认值，由尚未显式绑定的话题继承，因此回退到旧版本时仍可使用。
> `progress_style = "compact"` 会把思考/工具进度合并到一条可更新消息里，减少刷屏；`legacy` 保持原有逐条发送；`card` 会使用结构化卡片（标题 + 进度块）持续更新同一条消息，观感比纯文本更清晰。
> `compact` / `card` 模式下，同一张进度卡片的更新最多每 1.5 秒一次；密集的工具事件只会刷新出一个较新的中间状态，短回合可能看不到全部步骤，最终回复不受该节流影响。
> 已创建的进度卡更新失败时，会保留原卡片并暂存最新进度；短暂退避后，在后续进度事件到来时重试更新同一张卡片，不会退化为逐条工具消息。结束时会忽略进度退避，尝试写入最终状态。飞书卡片 PATCH 返回 `2200` 内部错误时，会先进行最多 3 次退避重试；持续故障仍可能导致卡片暂时停留在旧状态，最终回复会独立发送。进度卡创建失败时，工具与思考进度不再退回逐条消息，聊天里只保留最终回复。
> `domain` 只影响运行时 API / WebSocket 请求地址；CLI `setup/new/bind` 的引导域名仍然使用内置默认值。

### 定时任务投递到原话题

**会话与投递是两件事。** `feishu:<chatID>:thread:<omt_...>` 指定原话题。创建任务时用 `--session-mode reuse` 复用该话题当前的 Agent 会话；`new-per-run` 每次新开 Agent 会话，但投递目标仍然是原话题。绑定群级 key（`feishu:<chatID>`）仍发到群主频道。

- cc-connect 收到带话题 ID 的入站消息，或发出确认消息创建话题后，会保存话题内的有效消息 ID（`om_...`）。它会随数据目录保存，重启不丢。飞书 Reply API 用的是消息 ID，不是 `omt_...`。
- 旧话题遇到 `no saved message ID`，在**原话题**里 @ 一次**负责该任务的机器人**，再手动验证。找不到锚点或关闭 `reply_to_trigger` 时，绑定真实话题 ID 的任务会明确报错，不转发到群主频道。
- 迁移已有任务时就地改目标，不需要重建任务、改频率或重启：

  ```bash
  cc-connect cron edit <任务ID> session_key 'feishu:<chatID>:thread:<omt_...>'
  cc-connect cron info <任务ID>
  ```

验收看实际飞书话题中的卡片，不只看 `job completed`。用带唯一标识的临时任务验证重启后仍能投递；若使用复用模式，同时检查结果是否进入原 Agent 会话。再测试无锚点任务不发到群，最后清理临时任务。

### 知识库回合后确认卡（可选）

在受信的飞书项目配置 `knowledge_approval_root` 和 `knowledge_approval_node`，并部署支持候选回执、`--inspect-candidate` 和 `--batch-json` 的 AgentSync。两项是绝对路径；未配置不启用。

- Agent 在最终回复前登记本轮已核实的新知识，候选只写临时目录。Claude Code 从工具的原始输出交接结构化回执，同一轮最多 8 条不同候选，无须在正文写 UUID。其他后端没有结构化回执接入；末行标记只为兼容旧版的单条独立卡。
- 主回复送达后，在原卡脚注上方展示短标题与一两句结论；无可选预览字段时摘取原文，不额外调用模型。`查看原文` 默认折叠，展示完整标题、结论及适用范围。原文区超预算时只保留短预览和提示，不显示写入按钮；连短预览放不下则保留原卡。不完整、拆分或无法锚定的批次不可批准。
- 仅原发起人可在原卡跳过或确认当前整批。「不写入」只刷新原卡；「写入全部」不唤醒 Agent，直接按绑定的候选与哈希调用批量脚本。先整批校验，再写完整原文、同步索引和入口，验证失败回滚。旧待确认卡不跨服务重启恢复。结果只更新原卡，不自动回传给 AI。

### 3.1 启用机器人能力

1. 左侧导航栏点击 **「应用能力」** → **「机器人」**
2. 点击「启用机器人」

### 3.2 配置机器人信息

| 配置项 | 建议值 |
|-------|--------|
| 机器人名称 | `cc-connect` |
| 机器人描述 | `Claude Code 远程助手` |
| 机器人头像 | 与应用图标一致 |

---

## 第四步：配置权限

### 4.1 进入权限管理

左侧导航栏点击 **「权限管理」**。

### 4.2 申请必要权限

在「权限配置」中搜索并添加以下权限：

| 权限名称 | 权限标识 | 用途 |
|---------|---------|------|
| 获取与更新用户基本信息 | `contact:user.base:readonly` | 获取用户信息 |
| 获取群组中用户@机器人消息 | `im:message.group_at_msg:readonly` | 接收群消息 |
| 获取群组中所有消息（敏感权限） | `im:message.group_msg` | 读取群消息内容 |
| 读取单聊消息 | `im:message.p2p_msg:readonly` | 读取私聊内容 |
| 以应用身份发送群消息 | `im:message:send_as_bot` | 发送消息回复用户 |

### 4.3 发布权限申请

配置完权限后，点击「申请发布」使权限生效。

如果启用了 `group_reply_all`、`group_reply_all_chats`、`group_chat_history_share` 或 `solo_chat_reply_all`，必须为应用申请并发布 `im:message.group_msg`，否则飞书只会向机器人推送被 @ 的群消息，免 @ 回复及未提及消息的共享上下文无法生效。本地配置不会自动授予权限或补齐飞书未推送的事件。群上下文共享不会回溯 cc-connect 启动前的历史，也不会持久化待处理消息。`solo_chat_reply_all` 还需要 `im:chat:readonly` 来读取群成员数。

---

## 第五步：配置事件与回调订阅（长连接模式）

### 5.1 进入事件与回调页面

左侧导航栏点击 **「事件与回调」**。

### 5.2 选择事件配置

在标签页中点击： **「事件配置」**。

在「订阅方式」中选择：

```
✅ 使用长连接接收事件
```

点击**保存**。

点击**添加事件**。

在事件配置中添加以下事件：

| 事件名称 | 事件标识 | 用途 |
|---------|---------|------|
| 接收消息 | `im.message.receive_v1` | 接收用户发送的消息 |

### 5.3 选择回调配置

在标签页中点击： **「回调配置」**。

在「订阅方式」中选择：

```
✅ 使用长连接接收事件
```

点击**保存**。

点击**添加回调**。

在回调配置中添加以下回调：

| 回调名称 | 回调标识 | 用途 |
|---------|---------|------|
| 卡片回调 | `card.action.trigger` | 响应交互卡片按钮点击（权限确认、provider 切换等） |

> ⚠️ **重要**：如果不订阅 `card.action.trigger` 回调，用户点击卡片上的按钮（如权限确认、provider 选择等）时将无法正常响应，飞书客户端可能会显示加载超时或错误提示。如果暂时无法添加该回调，可以在配置中设置 `enable_feishu_card = false` 关闭交互卡片功能，所有交互将回退到纯文本模式。

### 5.4 创建版本

点击 **「创建版本」** 发布新版本以应用事件与回调配置。

---

## 第六步：启动 cc-connect

### 6.1 启动服务

```bash
cc-connect
# 或指定配置文件
cc-connect -config /path/to/config.toml
```

### 6.2 验证连接

启动后，cc-connect 会自动与飞书建立 WebSocket 长连接。你会在日志中看到：

```
level=INFO msg="platform started" project=my-project platform=feishu
level=INFO msg="cc-connect is running" projects=1
[Info] connected to wss://msg-frontier.feishu.cn/ws/v2?...
```

---

## 第七步：发布应用

### 7.1 提交审核

1. 左侧导航栏点击 **「版本管理与发布」**
2. 点击「创建版本」
3. 填写版本号和更新说明
4. 点击「保存并发布」

### 7.2 可用性设置

- **企业版**：发布后需要管理员审批才能使用
- **个人版**：发布后立即可用

---

## 第八步：添加机器人到会话

### 8.1 单聊使用

在飞书中搜索你的机器人名称，直接发送消息即可开始对话。

### 8.2 群聊使用

1. 进入目标群聊
2. 点击群设置 → 「群机器人」
3. 添加你创建的机器人

---

## 使用示例

配置完成后，你可以在飞书中这样使用：

```
用户: 帮我分析一下当前项目的结构

cc-connect: 🤔 思考中...
cc-connect: 🔧 执行: Bash(ls -la)
cc-connect: ✅ 这是一个 Node.js 项目，包含以下目录...
```

### 群聊中的交互卡片

飞书投递的交互卡片带有对当前机器人的 @ 提及时，cc-connect 会把可读的卡片文字交给 Agent。若事件只带客户端升级提示，cc-connect 会尝试通过飞书消息 API 读取原卡片。群聊和发送者的访问规则同样适用。

---

## 架构图

```
┌─────────────────────────────────────────────────────────────┐
│                         飞书云                               │
│                                                              │
│   用户消息 ──→ 飞书开放平台 ──→ WebSocket Gateway            │
│                                      │                       │
└──────────────────────────────────────┼───────────────────────┘
                                       │
                                       │ WebSocket 长连接
                                       │ (无需公网IP)
                                       ▼
┌─────────────────────────────────────────────────────────────┐
│                      你的本地环境                            │
│                                                              │
│   cc-connect ◄──► Claude Code CLI ◄──► 你的项目代码         │
│                                                              │
└─────────────────────────────────────────────────────────────┘
```

---

## Card 2.0 流式卡片的打字效果

> 工具与思考面板的详细设计、实现及验证记录见[展示优化方案（2026-12-04）](plans/2026-12-04-feishu-rich-card-tool-display.md)。以下新增配置已在本地源码实现，尚未部署至生产服务。

### 工具与思考明细（Rich Card full）

两个面板使用白底、浅灰边框、右侧折叠箭头。简体中文标题为“思考过程 · N次”和“执行过程 · N 步”。工具默认采用紧凑布局：第一行展示原分类图标、名称、相对本轮开始的偏移（如 `+12s`）、已结束耗时及状态符号（✓ 成功、✕ 失败、… 执行中、? 未知），第二行展示入参摘要，失败时追加可用的错误摘要。普通成功输出默认隐藏；明确 pending/in_progress 不采信临时成功或退出码，停止后未完成调用显示“?”（结果未知）。未知事件、缺少可靠起止事件或缺少调用身份时不推断成功或精确耗时；时间为服务端观测时间，不等于 Agent 内部净执行时间。

全局 `[display]` 与项目级 `[projects.display]` 均支持如下设置（项目显式值优先），显式管理 API reload 可重新加载：

```toml
[display]
tool_display_language = "inherit"
tool_display_style = "compact"
tool_max_steps = 10
thinking_max_steps = 10
# tool_result_max_len = 30 # 省略时继承最终生效的 tool_max_len
```

| 配置项 | 默认及说明 |
| --- | --- |
| tool_display_language | inherit；工具名称跟随系统语言，可强制 en/zh/zh-TW/ja/es；不改变标题、提示、原始参数、结果或 Agent 回答语言 |
| tool_display_style | compact；legacy 恢复富卡片工具的旧详细文本排列，不切换 card_mode |
| tool_max_steps | 10；最近工具明细数量，1–50；窗口外最近失败优先占一条 |
| thinking_max_steps | 10；最近思考明细数量，1–50 |
| tool_result_max_len | 未设时继承最终 tool_max_len；独立限制结果摘要字符数，非正值沿用不截断语义，仍受适配器和卡片预算限制 |

工具名称覆盖 33 种既有预定义分类（含命令细分）；先识别分类、提取和脱敏，再截断可展示入参。未知工具保留通用回退名称。紧凑工具行采用两列：左侧图标与名称，右侧相对时间、耗时、状态以圆点分隔，不做字符填充。富卡片统一执行双预算（含 compact、legacy 工具布局和 counts_only）：整卡最多 28,000 字节及 180 个递归 tag 节点（保守内部计数），工具面板最多占各预算的 60%，工具与思考面板合计最多 70%。正文、标题和脚注优先；字节不足时压缩明细，组件不足时减少记录，优先裁减思考、保留最近失败。必要时实际展示少于配置上限，提示“已隐藏 N 步”反映实际省略明细，工具总次数不因面板截断而变化。超长正文分卡；明确容量拒绝时精简原卡重试，若仍失败则降级发送正文与状态脚注。思考标题统计面板记录数，不等同模型内部推理次数或 Footer 的思考段数。counts_only 和普通 legacy 路径不使用新布局。

ACP 工具明细按会话和调用 ID 关联。结构化的命令、路径和任务摘要优先于展示标题；后续只带标题的更新不会覆盖已知命令。执行命令预览保留脱敏后的首行，不再把引号中的参数当成整条命令。未知参数结构不直接回显，有可读标题就显示标题，否则省略明细。此规则不改变终态判断、布局或容量预算。

### 折叠过程输出（可选）

默认关闭。只给某个项目启用时，在该项目已有的 `[projects.display]` 块中加入：

```toml
[projects.display]
card_mode = "rich"
fold_reply_process = true
```

也可在全局 `[display]` 设置默认值，项目内设 `false` 可以覆盖。保存配置后，用现有本机管理 API `POST /api/v1/reload` 显式应用，核对项目出现在 `projects_updated`。对已发送的卡片不追溯修改。

- **执行中**：流式正文照常显示。**成功完成后**：只有最后一次工具调用前后都有可见正文、且能无损分段，才将前面的过程播报移入默认折叠的「过程输出 · N 段」。可用的折叠区按「思考过程 → 执行过程 → 过程输出 · N 段」连续排列，下方是可见的正式正文。不根据「初步判断」「结论」等标题猜测。
- 「过程输出 · N 段」收的是 Agent 已经发出的正文，不是思考，也不是「执行过程」中的工具步骤。N 按工具调用之间的非空可见正文段计数；同一段的流式片段合并统计，连续工具调用和最后的结论不计入。每段在折叠区里独立成块，段间留 8 px。留白只影响卡片布局，不往正文插入换行；降级时按原文拼回正文。工具事件到达时即保留段落边界，结束后各段与正文沿用相同的飞书 @ 提及转换和 Markdown 渲染规则，不靠渲染前后的文本差异识别段落。配置不改变原始会话历史。无工具、停止、出错、授权/提问分段或分界不明确时保留原布局。
- 折叠不节省卡片容量。当前本地限制是整卡 **28,000 字节 / 180 个组件**，折叠内容与思考、工具面板共用其中 **70%** 的活动预算。超预算不折叠；飞书明确按容量拒绝更新时，先还原正文再重试，必要时沿用原有分卡或文本兜底，不裁掉过程正文。主动跳过或容量回退时记录原因，日志不写入回复正文。
- CardKit 的组件 ID 最多 20 个字符；过程正文组件使用 `cc_reply_process`。

验证：CodeBuddy ACP 的真实回合已验证分段和原卡更新；独立段落与 8 px 留白由新版卡片回放验证，飞书已接收回放卡。容量回退由自动化测试覆盖。

### 只显示过程计数（可选）

默认 `rich_activity_mode = "full"` 继续使用可折叠的 Reasoning / Tools 明细。

```toml
# 放在目标 [[projects]] 项目下；不要为此新建第二个项目
[projects.display]
card_mode = "rich"
rich_activity_mode = "counts_only"
```

`counts_only` 在 Thinking / Working 阶段展示“思考事件 N · 工具调用 N”普通计数行，
**不会生成可展开的过程明细**；Done / Error 时移除计数行、保留回答正文与既有底部统计。
没有活动事件的简短回答不会显示空计数区。“思考事件”是非空 EventThinking 的数量，
不是模型真实推理轮数；工具数按 EventToolUse 计算，工具结果不重复计数。
新配置支持全局 `[display]` 和项目级 `[projects.display]`，以项目值优先；
它只影响 Card 2.0 富卡片展示，不修改 Agent 会话历史或最终答案。
在 `counts_only` 下，运行中的卡片标题附带“• 耗时 X秒/分”的计时，
随合并后的整卡更新同步刷新。计数由事件实时累计，但不再每条事件都向飞书发请求。
完成后的标题显示 `Done · 回答首句摘要`（从最终正文提取，移除常见 Markdown 标记并限制长度），
以便飞书会话列表不只显示 `Done`。无可用正文摘要时仅显示 `Done`，默认 `full` 标题不变。
思考事件计数不再依赖 `counts_only`：所有展示模式都会累计非空、非占位的 `EventThinking`，
不显示推理内容时也可供 Footer 使用。自定义 `footer_template` 可加入
`{{if .ThinkingEventsText}} · {{.ThinkingEventsText}}{{end}}`，或使用数字字段
`{{.ThinkingEvents}}`；计数为 0 时字段为空，避免无意义的“思考事件 0”。
可选脚注变量 `{{.ThinkingCount}}` 和 `{{.ThinkingCountText}}` 分别表示可观测思考段数和本地化标签（如“思考 3 次”），为零时为空。
连续有效思考事件合并计为一段；正文、工具事件、权限/用户输入请求、模型切换和被拒绝的草稿事件结束当前段。
它是基于可观测事件边界的估算，不是模型内部真实推理轮数。默认脚注及原思考事件口径不变。
ACP v1 工具展示优先使用协议 `kind` 归一化类型，命令/路径及描述性 `title` 进入详情，由 `tool_max_len` 截断；
同一会话中的 `toolCallId` 关联 rich card 工具行和增量结果，标题更新或同一调用 ID 的重复 tool_call 不会新增调用或重复工具行。
未知分类与缺失字段按通用名称/详情降级；Claude Code 原生适配器传递 tool_use.id 与 tool_result.tool_use_id，按会话与调用 ID 关联并行结果。缺少可靠终态时保持未知。
最终回答超过飞书单卡最多 5 个 Markdown 表格时，仍按原有逻辑拆成多张 Card 2.0，
保留后续表格的正常格式；兜底发送会将预构建的卡片 JSON 按交互卡片发送。

### 卡片预览摘要与标题模板（可选）

可在全局 `[display]` 或单项目 `[projects.display]` 设置：

```toml
[projects.display]
card_summary_template = "{{if .Agent}}{{.Agent}} · {{end}}{{.Summary}}"
card_header_template = "{{.StatusText}}{{if .Elapsed}} · {{.Elapsed}}{{end}}"
card_header_max_len = 32
```

项目模板逐字段继承全局配置；项目字段显式设为空字符串时会关闭继承。未配置模板时保持既有卡片行为。
摘要模板可用 `Agent`, `Model`, `Effort`, `Elapsed`, `FirstLine`, `Summary`, `Ctx`；标题模板可用
`Status`, `StatusText`, `Elapsed`, `Ctx`, `Tools`, `ToolCallsText`, `Thinking`, `ThinkingEventsText`,
`Model`, `Effort`, `Agent`。运行数据来自当前 turn 的 Core 快照（包括会话模型、推理强度、上下文和耗时）；底层 Agent 没有提供的数据以及非 Agent 回复中不适用的数据保持为空。`Summary` 复用
现有 `richCardAnswerSummary` 提取逻辑（FirstLine 为未截断的首个有效纯文本行，Summary 截断为 28 个 rune 并附省略号）。Elapsed 与 Footer 的本地化耗时格式一致；Ctx 为百分比数值字符串，不带 %；Tools/Thinking 为计数字符串，零时为空。模板解析发生于配置加载/重载，执行失败时保留原摘要或标题。
标题长度按 Unicode rune 截断，空白会折叠；`card_header_max_len` 默认 32，配置为 0 也使用 32。标题模板只替换标题文字，
状态颜色仍由卡片状态决定。普通 legacy 回复继续不创建 JSON header；progress card 保留正文中的原有状态标题，不套用 `card_header_template`，但可自定义会话预览摘要。

配置摘要成功生成时会写入 Feishu `config.summary.content`；Rich 卡片不会再把重复的正文摘要附加到
Done 标题。没有摘要配置或渲染失败时沿用旧行为；若仅启用 Header 模板导致旧标题改变，则将旧标题作为预览摘要兜底。模板覆盖普通卡片回复、Rich 卡片和 progress card；纯文本消息保持原样。progress card 使用现有增量更新同步摘要。
已通过 Hermes ACP 的 rich counts_only、rich full、legacy progress card 与 legacy 流式正文的飞书客户端验收；停止/错误、超限回退等边界目前以自动化测试覆盖为主。

#### 机器人头像与 Header Tag

```toml
[projects.display]
card_header_style = "avatar"
card_header_template = "{{.StatusText}}"
card_header_tag_template = "{{.Elapsed}}"
```

新增字段逐项继承全局 `[display]`。默认 `card_header_style = "legacy"`，不显示机器人头像；设为 `avatar` 后使用发送消息的机器人头像，无需配置图片 URL。Tag 模板独立启用，legacy 也可使用；空字符串关闭继承。Tag 复用现有 Header 模板变量，固定使用飞书原生灰色标签（neutral），按 Unicode rune 最多 20 个字符，空值或模板异常时省略。普通无 Header 卡片不新增 Header。完成态保持原有绿色，其余状态颜色不变。三个模板均可使用 `{{.BotName}}`（发送机器人的 app_name），复用已有 bot-info 内存缓存，无缓存时为空，不依赖头像开关；不增加专用 API 请求。

头像从已有 bot/v3/info 获取，按平台域名、app_id、bot open_id 隔离缓存，保存到 `data_dir/cache/feishu/bot-avatars.json`。同一机器人跨项目、重启可复用 image_key；后台成功检查后 24 小时内复用，超过该间隔异步检查内容 SHA-256，内容不变不重新上传。失败保留已知有效 Key 或降级无头像；明确的 Key 失效才清除并限频恢复。缓存损坏时不自动覆盖，避免重复上传，请备份后手动修复或移除损坏文件。不要依赖图片上传的幂等性。渲染不下载图片、不新增流式刷新请求。

#### 状态刷新与异常处理

- **运行态合并刷新**：`counts_only` 每个任务使用独立的后台卡片更新器，只保留最新状态。思考/工具计数的整卡更新约每 2 秒最多一次，未收到新事件时不会空刷新；CardKit 的正文文本更新仍尽量以约 200ms 间隔流式发送，且与整卡更新串行，不阻塞 ACP 事件消费。实际刷新速度取决于飞书接口；耗时标题是最近一次整卡更新的时间，不是持续计时器。短任务可能直接从首帧进入完成态，中间不显示全部计数，**最终 Footer 仍使用准确事件总数**。
- **终态优先与诊断**：收到 `EventResult.Done=true` 时，先取消并等待当前任务的后台刷新器退出，再更新原卡为 `Done`；`/stop` 和错误也先停止后台更新，避免旧运行态覆盖终态。后台接口请求设有 5 秒超时。Info 日志现在可区分 ACP 提示词请求完成、引擎收到终态、飞书最终卡片更新成功；最终卡片更新失败会以 Warn 记录并使用现有独立发送兜底。
- **`NO_REPLY`**：没有创建卡片的纯静默回复不发送任何消息；如果工具或思考事件已创建可见卡片，原地更新为 `Done`，避免飞书显示“撤回了一条消息”。计数不在完成卡片中继续显示。
- **`/stop` / 卡片停止按钮**：在 `counts_only` 已生成预览卡片后主动停止，原卡片更新为灰色 `Stopped · 已手动终止`（不再显示运行中的耗时标题和动态计数行）。保留已有正文，Footer 按停止时已接收的思考/工具事件和总耗时生成；新会话不会覆盖旧卡。停止前没有创建卡片时不补发空卡。独立的停止确认消息和 ACP 会话后续恢复机制保持不变。
- **错误**：`counts_only` 的 Error 卡片保留已输出正文并展示本地化错误；更新卡片成功时不额外发重复错误消息，更新失败时改由独立错误消息兜底。
- **多表格与 JSON**：最终回答每 5 个 Markdown 表格一组拆成多张卡片，按原文顺序发送。已有的 `Send` / `Reply` 入口会识别合法的预构建 Card 2.0 JSON，并以交互卡片发送；如果在飞书中看到以 `{"body":...}` 开头的整段 JSON，应排查该入口是否被当作普通文本处理，而不是关闭拆卡。
- **兼容性边界**：默认 `full` 模式继续保留 Reasoning / Tools 明细；`counts_only` 只改变飞书富卡片显示层，不代表 Agent 不生成思考事件或工具结果，也不更改 `/stop`、其他消息平台及原有 `tool_messages=false` 的最终聚合语义。

#### 2026-11-14 本地发布与验收记录

- 代码：`feat/feishu-rich-counts-only@f1297958`；含配置校验、Core 可选计数渲染接口、Card 2.0 渲染与回归测试。
- 当时的生效范围：仅 `tujia-feishu-agent-claude` 项目设置了 `card_mode="rich"`、`rich_activity_mode="counts_only"`；后续已单独将 `tujia-feishu-hermes` ACP 项目作为试点，并轮流验证 QoderCN、CodeBuddy 的常规链路，Hermes 模型路由/旧卡片明细问题仍须独立排查。
- 实际飞书验收：可见过程计数，运行标题显示耗时，最终卡片正常变为 Done；超过 5 个表格的回复按边界拆成多张正常交互卡片，不再显示原始 JSON。此项为本地 Fork 的验证结果，非上游正式发布。
- 验证：相关 Core / Feishu / Config 专项回归、Race 专项、`go vet`、arm64 构建均通过；一次全量串行测试在飞书平台阶段超时，不应记录为全仓 PASS。
- 运维：本地 launchd 服务 `com.cc-connect.service` 是多项目共享进程，替换二进制会短暂重启所有项目；上线前先备份当前二进制与 `~/.cc-connect/config.toml`，失败时恢复备份。2026-11-14 验收版备份目录为 `~/.cc-connect/backups/rich-counts-elapsed-split-20261114_000506/`；本轮未推送 Fork。

使用 Card 2.0 富卡片时，可以在飞书或 Lark 的平台选项中分别配置打字间隔、每次显示的字符数和刷新策略。三个选项都可省略，也可只设置其中一个；未设置的选项不写入卡片 JSON，由飞书使用其默认值。以下 `50 ms` 仅作调参示例，不表示 CC-Connect 设置了默认间隔；希望保留飞书默认效果时，无需填写这三项。

```toml
# 全局启用 Card 2.0 富卡片；也可在对应项目的 [projects.display] 中设置
[display]
card_mode = "rich"

# 将以下配置加入已有的飞书或 Lark 平台选项
[projects.platforms.options]
print_frequency_ms = 50
print_step = 2
print_strategy = "fast"
```

| 配置项 | 取值 | 作用 |
|---|---|---|
| `print_frequency_ms` | 整数，`20–1000` ms | 客户端文字上屏间隔，值越小，打字动画越快。 |
| `print_step` | 整数，`1–1000` | 每次上屏的字符数，值越大，每次显示越多。 |
| `print_strategy` | `"fast"` 或 `"delay"` | `fast` 在新文字到达时快速显示积压文字；`delay` 将文字排队按打字节奏显示。 |

策略字符串会去除首尾空格且不区分大小写；数字选项必须是整数，不接受字符串或小数。非法配置会在平台初始化时报错，并指出对应字段。这些选项控制客户端的显示动画，不改变模型生成速度或 CC-Connect 向飞书发送更新的频率；长连接与 Webhook 模式均适用。它们只在流式富卡片中生成 `streaming_config`，卡片完成后省略该字段，超大卡片压缩时仍保留配置。

---

## Mention 功能

开启 `resolve_mentions = true` 后，机器人发出的消息中 `@显示名` 会自动替换为飞书原生 at 标签。

### 配置

```toml
[projects.platforms.options]
resolve_mentions = true
```

### 语法

直接使用 `@显示名`，无需特殊标记：

```
@张三 请查看巡检报告
```

### 使用示例

**Cron 定时任务：**

```bash
cc-connect cron add \
  --cron "0 9 * * *" \
  --prompt "执行每日巡检报告，完成后通知 @张三 和 @李四 查看" \
  --desc "每日巡检"
```

**AI 对话中：**

AI 输出中包含 `@某人` 时，发送到飞书前会自动匹配并替换。

### 工作原理

1. 开启 `resolve_mentions` 后，发送消息前拉取群成员列表（懒加载，首次才拉）
2. 成员列表缓存 1 小时，减少 API 调用
3. 按名字长度从长到短匹配（`@张三丰` 优先于 `@张三`），避免部分匹配
4. 未匹配到的 `@xxx` 保留原文不处理
5. 根据消息类型自动选择正确的飞书 at 语法（文本消息 vs 卡片消息）

### 权限要求

需要以下飞书应用权限之一：

- `im:chat`（获取与更新群组信息）
- `im:chat:readonly`（获取群组信息）
- `im:chat.members:read`（查看群成员）

### 注意事项

- 名字匹配为精确匹配（`@张三` 只匹配显示名恰好是「张三」的成员）
- 同名成员取第一个匹配到的
- 被 at 的人必须是当前群的成员
- 未开启 `resolve_mentions` 时不会触发任何成员查询

---

## 机器人间 @ 通知（`mention_map`）

`resolve_mentions` 通过匹配**群成员显示名**来解析 `@name`，但当目标是**另一个机器人 / Agent**（而非真人成员）时，机器人不一定出现在群成员列表中，名字匹配会失败。

`mention_map` 选项用于这种场景：手动把「显示名」映射到机器人的 `open_id`，让 cc-connect 直接生成原生飞书 `<at user_id="...">` 标签，触发真正的 @ 通知。

### 配置

```toml
[projects.platforms.options]
resolve_mentions = true                       # mention_map 依赖 resolve_mentions = true
mention_map = { BOT-B = "ou_bot_b_open_id", BOT-A = "ou_bot_a_open_id" }
```

> `mention_map` 与 `resolve_mentions` 是叠加关系，并非二选一：
> - `resolve_mentions` 负责按群成员显示名匹配（覆盖普通用户）
> - `mention_map` 负责显式 open_id 映射（覆盖不在群成员列表里的机器人）
> - 当同一个 `@name` 两者都能匹配时，**`mention_map` 优先级更高**，确保显式配置不会被群成员匹配覆盖。

### 使用示例

Agent 输出 `@BOT-B 请复核巡检报告` 时，cc-connect 在发送到飞书前会把它替换为：

```
<at user_id="ou_bot_b_open_id">BOT-B</at> 请复核巡检报告
```

BOT-B 机器人会收到飞书 @ 事件并被触发。

典型场景：

- **多 Agent 协作**：BOT-A 巡检发现问题 → 在回复里 @BOT-B 触发修复 Agent。
- **跨 Agent 通知**：长任务（Cron）由一个 Agent 完成后，@另一个 Agent 接力。
- **@ 机器人触发 Hook**：飞书机器人收到 @ 事件可触发 cc-connect 的会话路由。

### 如何获取机器人 open_id

机器人的 `open_id`（`ou_` 开头）**不是** App ID（`cli_` 开头），两者在飞书里是完全不同的标识符。「凭证与基础信息」页只显示 App ID / App Secret，**不显示** bot 的 `open_id`。

获取方式（按推荐顺序）：

1. **读 cc-connect 启动日志（最简单，适用于自己控制的应用）**
   cc-connect 启动时会自动调用 `/open-apis/bot/v3/info` 拉取自身 `open_id`，并打印：
   ```
   feishu: bot identified open_id=ou_xxxxxxxxxxxxxxxx
   ```
   直接复制日志里的值即可。

2. **调用「获取机器人信息」API（`/open-apis/bot/v3/info`）**
   用任意有效 `tenant_access_token` 发起请求：
   ```bash
   curl -H "Authorization: Bearer t-xxxx" https://open.feishu.cn/open-apis/bot/v3/info
   # 响应：{ "code": 0, "bot": { "open_id": "ou_xxx", ... } }
   ```

### 注意事项

- `mention_map` 必须配合 `resolve_mentions = true` 才会生效；单独配置 `mention_map` 不会触发解析。
- `@name` 必须与 `mention_map` 的 key 完全一致（区分大小写）。
- 飞书机器人的 `open_id` 是**应用级别**的，与群聊无关；同一个机器人在不同群的 `open_id` 一致。
- 被 @ 的机器人需要在**目标群里**，且该群已开启机器人能力，否则飞书不会派发 @ 事件。

---

## 常见问题

### Q: 长连接和 Webhook 有什么区别？

| 对比项 | 长连接模式 | Webhook 模式 |
|-------|-----------|-------------|
| 公网 IP | ❌ 不需要 | ✅ 需要 |
| 域名 | ❌ 不需要 | ✅ 需要 |
| HTTPS 证书 | ❌ 不需要 | ✅ 需要 |
| 反向代理 | ❌ 不需要 | ✅ 需要（ngrok/frp） |
| 配置复杂度 | 简单 | 较复杂 |
| 适用场景 | 本地开发、内网 | 生产环境 |

### Q: 长连接断开怎么办？

cc-connect 内置了自动重连机制，断开后会自动尝试重新连接。

如果临时网络故障耗尽了飞书 SDK 的重连次数，cc-connect 会重新创建连接客户端，按 1、2、4 秒逐步退避，最长间隔 30 秒，避免服务进程仍在运行但永久停止接收消息。主动停止服务会取消重试；SDK 判定为凭证或配置错误的故障仍需修正配置后重启。此恢复机制不会补发断线期间未投递的历史消息。

### Q: 消息发送后没有响应？

检查以下项目：
1. cc-connect 服务是否正常运行
2. 长连接是否建立成功（查看日志）
3. 事件订阅是否配置了 `im.message.receive_v1`

### Q: 点击卡片按钮没有反应或报错？

cc-connect 默认使用交互卡片显示权限确认、provider 选择等操作。如果点击按钮后无响应、显示加载超时或报错，请检查：

1. **事件订阅**：确认已在飞书开放平台订阅了 `card.action.trigger` 事件（详见第五步）
2. **应用发布**：修改事件订阅后需要重新发布应用版本
3. **权限配置**：确保应用有 `im:message:send_as_bot` 权限

**快速解决方案**：如果暂时无法配置卡片回调，可以在 `config.toml` 中关闭交互卡片：

```toml
[projects.platforms.options]
enable_feishu_card = false
```

关闭后，所有交互将回退为纯文本模式，权限确认等操作通过直接回复文字完成。

### Q: 提示权限不足？

确保已在「权限管理」中申请并获得了所有必要权限，并发布了新版本。

### Q: 扫码页显示 OpenClaw 文案，是不是配置错了？

通常是飞书注册模板侧的展示文案，不影响返回 `app_id/app_secret` 和接入 cc-connect。

### Q: 如何调试消息？

在飞书开放平台「开发调试」→「调试工具」中可以模拟发送消息进行测试。

---

## 参考链接

- [飞书开放平台](https://open.feishu.cn/)
- [飞书开放平台文档](https://open.feishu.cn/document/)
- [机器人开发指南](https://open.feishu.cn/document/ukTMukTMukTM/uYjNwUjL2YDM14iN2ATN)
- [事件订阅文档](https://open.feishu.cn/document/ukTMukTMukTM/uUTNz4SN1MjL1UzM)
- [权限列表](https://open.feishu.cn/document/server-docs/application-scope/scope-list)
- [OpenClaw 飞书接入教程](https://bytedance.larkoffice.com/docx/MFK7dDFLFoVlOGxWCv5cTXKmnMh)
- [飞书 WebSocket 长连接模式](https://m.blog.csdn.net/u014177256/article/details/158267848)

---

## 下一步

- [接入钉钉](./dingtalk.md)
- [接入微博](./weibo.md)
- [接入 Telegram](./telegram.md)
- [接入 Slack](./slack.md)
- [接入 Discord](./discord.md)
- [返回首页](../README.md)
