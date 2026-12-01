# CC-Connect Fork 同步与开发指南

> 本文档记录了如何从上游仓库同步更新到 fork 仓库，如何合并到本地开发分支，
> 以及当前开发分支的功能说明和运行方式。

> **2026-11-13 当前同步提示**：下文的 `sync-upstream-0913`、`sync-upstream-0827` 是历史验证记录，
> 不是今天的同步起点。本轮以 `refactor/acp-provider-extension-1022@b8c38dcd` 为维护基线，
> 在隔离分支 `sync-upstream-1113` 合并 `upstream/main@bedd04db`。
> 合并必须保留通用 ACP + Hermes 扩展、CodeBuddy 模型目录预热、飞书 Thread/ACK、
> 长回复安全分片与 `quiet` 模式分隔符去重。原维护分支和运行中二进制不变；
> 只有测试、审查和真实飞书验收完成后才决定是否提升维护基线。见本文件末尾的
> 「2026-11-13 同步记录」。

> **2026-12-01 新一轮同步（进行中）**：历史同步命令里的 `sync-upstream-0913`、
> `sync-upstream-1113` 已不是本轮起点。新的 `sync-upstream-1201` 分支
> 从 `feat/feishu-rich-counts-only@8c5d4fe8` 的隔离 Worktree 创建，目标为
> `upstream/main@af4e75d9`。原 checkout 的未提交 `CHANGELOG.md`、
> `HANDOFF.md` 和 `backups/` 保留；不执行生产部署。详见 §9。

---

## 目录

1. [仓库关系](#1-仓库关系)
2. [同步上游仓库到 Fork](#2-同步上游仓库到-fork)
3. [合并上游更新到维护分支](#3-合并上游更新到维护分支)
4. [修复合并冲突](#4-修复合并冲突)
5. [编译与运行](#5-编译与运行)
6. [当前维护分支功能说明](#6-当前维护分支功能说明)
7. [常用命令速查](#7-常用命令速查)

---

## 1. 仓库关系

```
上游仓库 (upstream)     你的 Fork (origin)          当前维护分支
chenhg5/cc-connect  →  PineLu/cc-connect     →  sync-upstream-0913
     ↑                      ↑                          ↑
   官方代码              个人 Fork                 魔改 + 上游同步验证
```

**远程仓库配置：**

```bash
origin    git@github.com:PineLu/cc-connect.git        # 你的 fork
upstream  git@github.com:chenhg5/cc-connect.git       # 上游官方
```

---

## 2. 同步上游仓库到 Fork

### 2.1 添加 upstream 远程仓库（首次）

```bash
cd ~/tujia_workspace/cc-connect
git remote add upstream git@github.com:chenhg5/cc-connect.git
```

### 2.2 拉取上游最新代码

```bash
# 拉取上游所有分支和标签
git fetch upstream

# 切到 main 分支并合并上游
git checkout main
git merge upstream/main
```

### 2.3 推送到你的 Fork

```bash
git push origin main
```

> **注意：** 每次上游有更新时，重复以上步骤即可。

---

## 3. 合并上游更新到维护分支

当前已验证并部署的同步分支为：

```text
sync-upstream-0913
```

后续同步建议不要直接在已部署分支上继续堆叠，而是每次创建新的日期分支，例如 `sync-upstream-0918`。

### 3.1 更新 main

```bash
git fetch upstream
git checkout main
git merge upstream/main
git push origin main
```

### 3.2 从当前维护分支创建新的同步分支

```bash
git checkout sync-upstream-0913
git pull origin sync-upstream-0913

# 示例：2026-09-18 同步
git checkout -b sync-upstream-0918
```

> 如果后续已有更新的已验证同步分支，应从“最新已验证分支”创建，而不是固定从 `sync-upstream-0913` 创建。

### 3.3 合并最新 main

```bash
git merge main
```

如果出现冲突，需要手动解决（见第 4 节）。

### 3.4 完整验证

```bash
gofmt -w <本次修改的 Go 文件>
go build ./...
go vet ./...
go test ./core/... -count=1
go test ./platform/feishu/... -count=1
```

### 3.5 推送新的同步分支

```bash
git push -u origin sync-upstream-0918
```

确认编译、测试、飞书实测均通过后，再把该分支作为新的维护基线。

---

## 4. 修复合并冲突

本次合并（v1.4.0 → v1.5.0）产生了一个冲突文件：

### 4.1 冲突文件：`platform/feishu/feishu.go`

**冲突 1 — 结构体字段（约第 190 行）：**

```go
<<<<<<< HEAD
	// 你的分支新增：ack 节流 + thread ID 别名
	ackThrottle    sync.Map
	threadIDAliases sync.Map
=======
	// 上游新增：图片批量合并
	imageBatchMu     sync.Mutex
	imageBatch       map[string]*imageBatchEntry
	imageBatchWindow time.Duration
>>>>>>> upstream/main
```

**解决：** 两边都保留，合并为：

```go
	ackThrottle     sync.Map
	threadIDAliases sync.Map
	imageBatchMu     sync.Mutex
	imageBatch       map[string]*imageBatchEntry
	imageBatchWindow time.Duration
```

**冲突 2 — 函数定义（约第 1170 行）：**

你的分支新增了 `shouldSendAck`、`sendAckMessage`、`sendAckAndGetThreadID` 等 ack 相关函数，
上游新增了 `bufferImage`、`flushImageBatchByRef` 等图片批量合并函数。

**解决：** 两组函数都保留。

### 4.2 测试文件适配

上游修改了 `dispatchMessage` 函数签名，新增了 `threadID` 参数：

```go
// 上游签名（12 个参数）
func (p *Platform) dispatchMessage(ctx, msgType, content string, mentions,
    messageID, sessionKey, userID, chatID string, rctx replyContext,
    parentID, threadID string, createTimeMs int64)
```

需要在所有测试调用中补上 `""` 作为 `threadID` 参数。

### 4.3 测试兼容修复

合并后发现 5 个测试失败，原因是你的分支在 `dispatchCoreMessage` 中加入了 ack 自动回复逻辑，
而上游的测试 mock 没有处理 reply API 调用：

| 测试 | 问题 | 修复 |
|------|------|------|
| `TestDispatchMessageIncludesQuotedImage` | ack reply 触发未 mock 的 API | mock 增加 reply 路径 |
| `TestFeishu_ThreadIsolation...` | dedup 字段未初始化 | 添加 `dedup: &core.MessageDedup{}` |
| `TestFeishu_HybridGroupStart...` | dedup 字段未初始化 | 添加 `dedup: &core.MessageDedup{}` |
| `TestLark_GroupReplyAll...` | ack 打到真实 API | 新增完整 mock server |
| `TestAllowChat_FiltersGroupMessages` | 同上 | 新增完整 mock server |

### 4.4 第二次合并（v1.5.0 → 2026-08-27，38 commits）

**分支：** `sync-upstream-0827`（基于 `sync-upstream-0805`）

**冲突文件：** `platform/feishu/feishu.go`（6 处冲突）

| # | 冲突位置 | 我们的分支 | 上游 | 解决方式 |
|---|---------|-----------|------|---------|
| 1 | `replyContext`/`replyResult` 结构体 | `threadID`+`replyInThread`+`replyResult` | `bootstrapThread` | 合并两者，保留全部字段 |
| 2 | quote 注入条件 | `threadID == ""` 简单判断 | `bootstrapThread` 精细控制 | 采用上游 |
| 3 | `quotedParent` 结构体 | 基础字段 | +`senderID`/`files`/`parentID`/`quotedFileMeta` | 采用上游 |
| 4 | `fetchQuotedMessage` 注释 | 只取直接父消息 | 多级 reply chain | 采用上游 |
| 5 | `fetchQuotedMessage` 返回值 | 简单格式化 | chain 格式化+文件收集 | 采用上游 |
| 6 | `formatQuotedParent` vs chain 函数 | 单消息格式化 | 多级 chain 函数集 | 采用上游 |

**额外修复：**

| 问题 | 修复 |
|------|------|
| `daemon/check_linger_other.go` 与 `launchd.go` 重复声明 `CheckLinger` | build tag 改为 `!linux && !darwin` |
| `chainMessage` 类型和 `maxReplyChainDepth` 常量缺失 | 添加类型别名和常量 |
| `fetchSingleMessage` 响应结构体缺少 `ParentID` | 添加字段 |
| 3 个测试因 ack reply 未 mock 失败 | mock server 添加 `/reply` 路径 |
| `TestDispatchMessageKeepsMentionOnlyQuotedText` 期望单级 parent | mock 改为 `parent_id: ""` |

**上游新增功能：**
- Google Chat 平台适配器
- Kimi Code CLI 原生支持
- Antigravity Agent 工具权限桥接
- admin_from 权限控制（/commands addexec, /cron addexec）
- 飞书引用文件按需下载（issue #1560）
- 多级 reply chain quote 注入
- sonnet[1m] 回退模型
- i18n 本地化（cron/timer/send/relay）

**对我们自定义功能的影响：** 无破坏性冲突。Thread 隔离、ACK、allow_p2p_from、threadIDAliases 均不受影响。Quote 注入从单级变为多级 reply chain（功能增强）。

---

## 5. 编译与运行

### 5.1 编译

```bash
cd ~/tujia_workspace/cc-connect

# 编译 arm64 版本（macOS Apple Silicon）
GOOS=darwin GOARCH=arm64 go build -o cc-connect-arm64 ./cmd/cc-connect
```

### 5.2 运行方式

本地通过 **macOS launchd** 服务管理：

```bash
# 服务配置文件
~/Library/LaunchAgents/com.cc-connect.service.plist
```

**plist 关键配置：**

```xml
<key>ProgramArguments</key>
<array>
    <string>/Users/qitmac001720/tujia_workspace/cc-connect/cc-connect-arm64</string>
</array>
<key>WorkingDirectory</key>
<string>/Users/qitmac001720/.cc-connect</string>
<key>RunAtLoad</key>
<true/>
<key>KeepAlive</key>
<dict>
    <key>SuccessfulExit</key>
    <true/>
</dict>
```

- **RunAtLoad** = true → 登录后自动启动
- **KeepAlive** → 进程退出后自动重启
- **配置文件** → `~/.cc-connect/config.toml`
- **日志** → `~/.cc-connect/logs/cc-connect.log`

### 5.3 重启服务

```bash
# 编译后重启
GOOS=darwin GOARCH=arm64 go build -o cc-connect-arm64 ./cmd/cc-connect
launchctl stop com.cc-connect.service
# launchd 会自动重新启动，无需手动 start
```

### 5.4 服务管理命令

```bash
# 查看状态
launchctl list com.cc-connect.service

# 停止
launchctl stop com.cc-connect.service

# 卸载（彻底停止）
launchctl unload ~/Library/LaunchAgents/com.cc-connect.service.plist

# 重新加载（修改 plist 后）
launchctl load ~/Library/LaunchAgents/com.cc-connect.service.plist
```

---

## 6. 当前维护分支功能说明

**当前维护分支：** `sync-upstream-0913`

**当前状态：** 已推送、已编译、已部署，飞书回执 reaction 已实测通过。

**基线：** upstream/main（同步至 2026-09-13）+ 自定义魔改

### 6.1 核心功能

#### 🧵 Thread 会话隔离

在飞书群聊中，使用 **reply in thread** 策略实现会话隔离：

- 每个用户在群聊中的消息通过 thread 隔离，不同 thread 对应不同会话
- 首条消息：发送 ack → 获取 real thread_id → 用 thread_id 作为 session key
- 后续消息：直接使用 thread_id 作为 session key
- 避免了之前用 msg_id 作为临时 thread ID 导致的多会话问题

#### 💬 ACK 自动回复

收到消息后自动发送确认回复，告知用户消息已收到：

- 基于消息内容的智能 ack（报警 → "收到报警，正在排查中..."，订单 → "收到，正在查询中..."）
- 30 秒节流，避免短时间内重复 ack
- thread 策略下空消息也发 ack（用于创建 thread）
- ack 消息附带 sessionKey，方便追踪

#### 🏷️ Thread ID 别名

维护 threadIDAliases 映射表，记录 Feishu 消息 ID 与真实 thread_id 的对应关系：

- 首条消息的 msg_id → real thread_id
- ack 消息的 message_id → real thread_id
- 用于 session 路由，不用于 quote 展开

#### 📎 Quote 上下文注入

- thread 内一律跳过 quote（避免重复上下文）
- 显式 @bot 回复时即使在 thread 内也获取 quote 上下文
- 修复了 quote 注入检查使用实际 thread_id 而非 sessionKey 格式

#### 👤 allow_p2p_from 配置

支持 `group_only` 模式下白名单用户可以单聊：

```toml
[projects.platforms.options]
allow_from = "group_only"
allow_p2p_from = "user_id_1,user_id_2"
```

### 6.2 修改的文件

| 文件 | 修改内容 |
|------|----------|
| `platform/feishu/feishu.go` | ack 逻辑、thread session 流程、threadIDAliases、allow_p2p_from |
| `platform/feishu/feishu_test.go` | 适配 dispatchMessage 新签名 |
| `platform/feishu/platform_test.go` | 新增 thread 隔离相关测试 |
| `config.example.toml` | 新增 allow_p2p_from 配置说明 |
| `docs/feishu.md` | 文档更新 |

### 6.3 配置示例

```toml
[[projects]]
  name = "workspace"

  [projects.agent]
    type = "claudecode"
    [projects.agent.options]
      allowed_tools = ["Read", "Grep", "Glob", "Bash", "Edit", "Write"]
      mode = "auto"
      work_dir = "/path/to/workspace"

  [[projects.platforms]]
    type = "feishu"
    [projects.platforms.options]
      allow_from = "*"
      app_id = "cli_xxx"
      app_secret = "xxx"
      enable_feishu_card = true
      session_key_strategy = "thread"    # 使用 thread 隔离
      thread_isolation = true            # 启用 thread 会话隔离
```

---

### 6.4 sync-upstream-0913 已验证内容

- 合并上游飞书回执 reaction、Codex stdio、cron 睡眠恢复相关更新
- 保留现有 Thread 隔离、ACK、allow_p2p_from、threadIDAliases 等自定义逻辑
- `go build ./...`、`go vet ./...`、`go test ./core/...`、`go test ./platform/feishu/...` 已通过
- macOS arm64 二进制已重新编译并通过 launchd 部署
- 飞书 ACK/reaction 已在线验证

> 历史同步分支 `sync-upstream-0805`、`sync-upstream-0827`、`sync-upstream-0905` 保留用于追溯，不再作为新的同步起点。

---

## 7. 常用命令速查

```bash
# ========== 同步上游 ==========
git fetch upstream
git checkout main && git merge upstream/main && git push origin main

# ========== 创建新的同步分支（示例：2026-09-18） ==========
git checkout sync-upstream-0913
git pull origin sync-upstream-0913
git checkout -b sync-upstream-0918
git merge main

# 解决冲突后：
git add -A
git commit -m "merge: upstream/main 2026-09-18"
git push -u origin sync-upstream-0918

# ========== 编译 ==========
cd ~/tujia_workspace/cc-connect
GOOS=darwin GOARCH=arm64 go build -o cc-connect-arm64 ./cmd/cc-connect

# ========== 重启服务 ==========
launchctl stop com.cc-connect.service

# ========== 运行测试 ==========
go test ./platform/feishu/... -count=1
go build ./...
go vet ./...
```


---

## 8. 2026-11-13 同步记录

- **来源基线**：`refactor/acp-provider-extension-1022@b8c38dcd`，含本地 ACP 泛化、
  CodeBuddy 握手模型预热以及 `b48f01dc` quiet 过滤补丁。
- **目标上游**：`upstream/main@bedd04db`（2026-11-13），采用隔离分支
  `sync-upstream-1113`，不直接修改正在运行的维护分支。
- **冲突**：12 个文件（ACP、Claude Code、Codex、Core、飞书及 CHANGELOG），
  对接标准 `configOptions`、后台事件、会话恢复、Card 2.0 等能力，
  同时保留本地旧式 `session/set_model`、Thread/ACK 和长文本功能。
- **集成修复**：ACP 无默认 /compact，按 session 广告发现命令；
  模型切换依能力选用 `session/set_model` 或 `session/set_config_option`；
  仅实际握手期间过滤 replay 通知；飞书卡片同时解析结构化正文及旧式 URL，
  `group_only` 无明确私聊白名单时拒绝私聊，同名用户 @ 不可被二次过滤。
- **门禁**：`go test ./agent/acp`、`go test ./core`、
  `go test ./platform/feishu`、`go test ./core -run '^TestCUJ_'`、
  `go build ./...`、`go vet ./...` 已分别通过；全仓库串行回归 `go test ./... -p 1 -count=1 -timeout=210s`、
  `git diff --cached --check` 已通过。Cron 的一次并行运行超时未能在独立及
  Core 全包回归中复现，后续仍应关注。
- **发布边界**：本轮不修改生产配置、不替换二进制、不重启 launchd，
  不推送 Fork，不自动提升稳定维护基线。真实飞书端到端验收需要另行安排。


## 9. 2026-12-01 上游同步（历史过程与最终验收）

- **目标**：以 `feat/feishu-rich-counts-only@8c5d4fe8` 为基础，在独立
  `sync-upstream-1201` Worktree 中合并 `upstream/main@af4e75d9`。
  该基础继承 `sync-upstream-1113`，并包含五个富卡片 `counts_only` 提交。
- **差异**：共同基线 `bedd04db`；上游新增 436 个提交，本地独有 132 个；
  双方有 37 个修改重叠文件；执行 `git merge --no-ff --no-commit` 后
  初始产生 16 个冲突文件。合并保持未提交状态。
- **本地保留门禁**：ACP 泛化/Hermes 扩展、CodeBuddy 握手模型预热/模型与权限
  模式/cc-acp Profile、Feishu Thread/ACK/Quote、富卡片 `counts_only` 的异步
  事件刷新、Stop 终态、工具/思考统计、quiet 分隔符去重以及长表格分片。
- **上游吸收门禁**：ACP 工具输入日志脱敏、飞书权限卡片请求人校验、CardKit
  更新与重复回复修复、Core 队列/旧会话投递及多表格渲染。
- **回归门禁**：`go build ./...`、`go vet ./...`、
  `go test ./agent/acp/... ./core/... ./platform/feishu/... -count=1`、
  `go test ./... -p 1 -count=1 -timeout=210s` 和富卡片/权限定向回归。
  测试必须以实际输出为证；未跑不得视为通过。
- **实际验证结果（2026-12-02）**：
  - 16 个冲突全部清除，合并保留在隔离分支，未执行 merge commit；
  - 已完成 Web 静态资源构建（忽略产物，不纳入 Git），
    `go build ./...`、`go vet ./...` 均通过；
  - `go test ./... -p 1 -count=1 -timeout=210s` 曾完整通过，
    此后又修改飞书权限校验和 orphan queue 追踪；
    最新飞书全包 `go test ./platform/feishu -count=1 -timeout=210s`
    （98.701s）和 Core 全包分别通过，相关安全定向回归通过；
  - Code review 按用户要求完全改用 Codex `codex-auto-review`，
    没有再由 CodeBuddy 审查。发现并修复跨用户卡片会话操作、
    `user:` 键解析遗漏、异常会话键放行及 orphan queue 等问题。
    最后一轮 Codex 飞书安全复审 **NO FINDINGS**。
- **仍待验证/已知风险**：真实飞书端到端、共享服务五项目验收、
  ACP `/stop` + 立即新消息的完整事件循环并发 CUJ 尚未完成。
  ACP 后端保留原先“取消后重启”兼容性策略，避免未经验证删除
  `RequiresRestartAfterCancel`；通用 keep-alive 取消路径仍需专门
  核查旧事件循环与新 turn 的事件竞争。不能以测试通过代替生产 E2E。
- **边界**：本轮只合并、回归、审查、文档；不提交、不推送、不部署、不改生产
  二进制或配置、不重启共享服务。服务部署必须另行安排飞书 E2E、五项目空闲
  检查及回滚备份。
- **指南旧示例**：第 2/3/6/7 节是历史命令/分支记录，尤其不照搬
  `git push origin main`、`launchctl stop`；本轮以隔离 Worktree 和固定
  上游 SHA 为准。

### 2026-12-02 续跑核验与安全审查

- 隔离 Worktree：sync-upstream-1201；16 个 Git 合并冲突已解决，
  但 MERGE_HEAD 仍在，尚未执行合并提交、push 或部署。
- 旧的整合基线已完成 go test ./... -p 1 -count=1 -timeout=210s、
  go build ./... 和 go vet ./...。最初 cmd/cc-connect 的测试失败是
  Web 静态产物 web/dist/index.html 未生成；通过 npm Web build 解决，
  不是生产功能回归。
- 依 Codex 独立审查修复飞书的 requesterFromSessionKey 显式 user:owner
  解析、非本人卡片禁止会话修改及权限/问答确认、严格 SessionKey 格式
  与 callback 群聊和平台归属检查。跨用户仅开放安全的只读帮助导航及
  经真实点击人权限校验的 Provider/Dir 导航；跨用户 act:/ 修改一律拒绝。
- 特殊的 Delete Mode checker 原先绕过普通按钮渲染，未附带 session_key；
  已为提交/取消/翻页注入真实来源 key，并拒绝没有 key 的历史表单回调。
  相关定向角色/安全/回调测试通过，最新完整飞书复测 go test ./platform/feishu -count=1 -timeout=210s 已通过（约 97 秒）。
- Core orphan queue 异步启动与定时恢复已经纳入 turnWg；Core 全包和
  定向 race 检查通过。
- 尚未清零的独立风险：Core 非 ACP CancelTurn keep-alive 在旧事件循环
  彻底退出前 ForceUnlock，潜在新旧轮次抢占 Events；仍需专门并发回归
  或调整锁与事件处理生命周期。ACP 原有 RequiresRestartAfterCancel 是
  历史兼容策略，当前不移除。
- 独立代码审查必须使用 Codex/codex-auto-review，不能使用 CodeBuddy；
  真实飞书 E2E、生产准入、五项目空闲检查及上线回滚准备均未执行。


### 2026-12-02 最终验收与发布

以下为最终结果，覆盖本节前述历史阶段的“尚未部署/未执行 E2E”状态。

- 最终全仓库串行回归 `go test ./... -p 1 -count=1 -timeout=210s` 退出码 0。
  Core 44.571s、Feishu 96.580s。此前 build、vet 与定向安全回归通过。
- Codex codex-auto-review 最终报告 nil dedup receiver 风险，独立源码复核
  确认 `IsDuplicate` 有 nil receiver guard，5 个 dedup 定向测试通过，
  因此该 finding 不成立。
- 已部署 arm64 no_web 二进制，SHA256
  `b9a3b47adaeae727fd7c42b6aa56213acb90e005b5b8a677fe146be76f194aa6`；
  北京时间 07:17:24 五项目启动成功（PID 4957），07:38:59 重启
  后 PID 33110，五项目 platform ready，API socket 正常。
  旧二进制保留在主工作区 `cc-connect-arm64.bak-20261202_071719-pre-sync-1201`。
- 双向 Bot 发送方式：独立 CLI profile 的 Bot 身份发送原生 @ 标签；
  反向通过 cc-connect 原生 send 命令在指定会话发送。
  不改变 lark-cli 默认身份/strict-mode，不修改生产配置。
  消息实际发送由 CLI 确认，回复和卡片表现由用户人工确认。

| Case | 内容 | 最终结果 |
|---|---|---|
| P0-01 | 两个途家 Bot 双向 @ 通信 | PASS（两个方向） |
| P0-02 | ACP Stop 后立即新消息 | PASS |
| P0-03 | 跨话题并行任务 Stop 隔离 | PASS |
| P0-04 | 用户级会话跨用户卡片权限 | SKIP（用户确认跳过；话题共享不适用） |
| P1-01 | 富卡片实时进度 | PASS |
| P1-02 | 卡片终态与统计隔离 | PASS |
| P1-03 | 长正文与两个 Markdown 表格 | PASS |
| P1-04 | 同会话 A/B/C 消息队列 | PASS |
| P1-05 | ACP 模型管理与切换 | PASS（用户自行切换） |
| P1-06 | 重启后原话题上下文恢复 | PASS |
| P1-07 | @、引用、话题隔离 | PASS |
| P1-08 | 统计脚注 | PASS |
| P2-01 | 短回复、流式更新 | PASS |
| P2-02 | 图片及普通文件附件 | PARTIAL（图片用户确认通过，普通文件未验证） |
| P2-03 | 常用命令 | PASS（用户确认） |

合计 13 项完整通过、1 项部分通过、1 项跳过；0 项已确认失败。
本轮未覆盖全部五项目独立 E2E，非 ACP keep-alive 并发风险仍独立跟踪，
不将其误记为已修复。用户已批准先提交并推送同步分支，再合入主工作区新增文档。
