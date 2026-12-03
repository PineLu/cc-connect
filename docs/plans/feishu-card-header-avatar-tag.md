# 飞书回复卡片 Header：机器人头像与 Tag 模板（V4）

状态：V6 已部署；用户已批准提交推送。目标分支：sync-upstream-1201。以下 V4/V5 记录保留历史设计，最终以 V6 为准。

## 范围与验收依据

- 复用发送消息的机器人头像，不按项目配图，不新增自定义头像地址。
- 新增独立 Tag 模板，复用现有 Header 模板变量、数据快照及 Go text/template。
- **本轮不修改任何状态颜色**：Done 仍 green，Thinking/Working blue，Stopped grey，Error red，WaitingPermission yellow；白底调整明确推迟。
- 只影响回复卡片既有 Header；不为权限表单或无 Header 卡片强加 Header。摘要、脚注、工具、Agent 执行、流式正文及 element_id 保持原样。
- 真实试验：Hermes bot/v3/info 返回 avatar_url；同 bot 上传图片获取 Key，原生 header.icon/custom_icon/img_key 与 text_tag_list/color=neutral 可用。Codex 流式正文更新及模拟 Done/Stopped 整卡更新成功。相同 PNG 80171 字节连续上传三次生成三个不同 Key；不能假设服务端幂等。真实 Stop 及手机/电脑端最终实现需后续验证。

## 配置

```toml
[display]
card_header_style = "avatar"
card_header_template = "{{.StatusText}}{{if .Tools}} · {{.Tools}} 步{{end}}"
card_header_tag_template = "{{if .Elapsed}}⏱ {{.Elapsed}}{{end}}"
```

新增 style（legacy 默认；avatar 启用头像；未知值校验失败）、tag_template（默认空，不显示）；全局及项目级覆盖，显式空 Tag 可关闭。Tag 与头像独立，legacy 也支持 Tag。原有标题模板及长度限制、摘要模板不变。复用原有状态语义：Status 为内部状态，StatusText 为本地化状态文本。Tag 固定 neutral；使用单个原生 text_tag，规范化空白，空结果/非法模板省略；长度采用 20 rune 保守上限避免 API 拒绝，不新增长度配置。现有颜色一律不改变。

## 头像缓存

- 复用 bot/v3/info 的 open_id、avatar_url；安全远程图片下载及同机器人上传。不得因头像失败改变机器人身份发现结果。
- 基于实际 data_dir，cache/feishu/bot-avatars.json，版本化记录，以平台域名+app_id+bot open_id 为身份（现有自建应用单租户；不得跨租户复用），内容 SHA-256、image_key、checked_at。只保留当前记录；不存图片、签名 URL、token 或 secret。
- 进程共享内存状态，同身份并发去重；持久化使用文件锁（跨进程）及原子替换，锁内重新读取/比较，避免丢失其他机器人记录。缓存未命中时后台下载/上传；有记录后台加载后复用；距上次成功检查不足 24h 则跳过下载，过期后异步校验；失败按 1h 退避。内容相同不上传；签名 URL 变化不触发上传。卡片渲染纯内存，不等待网络。
- 若旧 Key 明确失效，精确失效并异步恢复；明确的图标字段错误可去除图标重试，普通网络超时不盲目重发。上传本身无幂等保证，超时/崩溃无法保证严格 exactly-once，避免自动高频重试。头像失败不得阻断回复。
- 使用现有平台生命周期管理后台任务；关闭时取消，避免泄漏。不启用头像时不做头像下载/上传。

## 实施与验收

1. 配置解析/覆盖与可选平台能力；不改变其他平台契约。
2. 共享头像缓存、下载上传、失败降级、并发及持久化测试（不调用真实接口的默认测试）。
3. 复用模板数据与统一 Header 装饰逻辑，覆盖富卡片构建、全量更新、终态与降级；正文增量 API 不变，不新增独立耗时刷新请求。
4. 测试默认配置完全兼容、Tag 独立开启/关闭、模板异常、颜色不变、头像/Tag 在 Done/Stopped 保留、100 次渲染无上传、重启复用、并发、头像变化及错误降级。清理临时试验代码。
5. 运行定向测试及尽可能完整的 Go 回归，记录未验证项。真实生产 Agent/手机端最终 E2E 未执行，需另行授权，不能以模拟终态代替。

初始开发阶段约束（后续部署、提交已获用户授权）：不改生产 config.toml，不启动第二个生产 bot websocket，不重启或部署，不 commit/push，不覆盖现有 backups/。


## 实现与验证记录

- 新增 `card_header_style` / `card_header_tag_template`，保留原颜色与旧配置默认行为；头像和 Tag 独立。
- 默认测试使用临时 data_dir、模拟下载上传及 CardKit stub，不产生真实飞书 Key；正式代码仅启用配置后后台初始化。缓存损坏不自动覆盖，避免未知旧 Key 时重复上传；缺少已确认机器人身份时不读取其他机器人的缓存。
- 文件锁覆盖读/比较/上传/原子写；同一进程成功上传但持久化失败时尽量继续复用内存 Key。网络结果不确定、进程崩溃或持久化失败的跨进程场景无法承诺 exactly-once。
- 新增定向测试通过：跨缓存实例复用、头像内容变化、独立实例并发写、失效限频、下载/上传失败、损坏缓存、100 次渲染、状态色、Tag 模板及 Done/Stopped 模拟整卡更新、拒绝字段识别、项目配置覆盖。
- 删除已完成使命的临时 live 试验测试；未再产生真实 image_key。

## V5 增量（用户要求试验白底）

- 在 avatar 模式下，完成态使用 native default 白底；legacy 及其他状态颜色不变。富卡片、超限回退和状态补丁统一处理。
- Header、Tag、Summary 增加 BotName，复用 bot/v3/info 的 app_name 内存缓存；名称缺失时保留同一机器人的旧名称，不跨机器人复用。头像刷新成功同步更新名称。Webhook 未执行机器人信息查询时允许名称为空，不增加专用查询。
- 保留当前 Hermes 步数与耗时合并为一个 Tag 的配置；不主动将 BotName 写进标题。

## V6 最终布局（用户确认偏好）

- 撤销 V5 白底试验，恢复完成态 green，保留其他状态颜色。
- Hermes 标题仅 StatusText；单个 neutral Tag 仅耗时，去除 ⏱ 前缀，保留本地化“用时”及时间单位。步数留在正文工具区。
- 保留 BotName 通用变量能力，不默认展示名称。

### V6 部署验收（2026-12-04，北京时间）

- 01:12:23 完成 arm64/no_web 部署，五个项目 Feishu Ready，管理 API 正常，PID 40750。仅 Hermes 项目启用 compact Header（绿底、头像、状态与纯耗时 Tag）。
- 二进制 SHA-256：`69b00b4b2e10e554bb0e483ec63510577486bcfc10ad974d211c56e253cdd701`；旧二进制及配置备份后缀 `.bak-20261204_011212-pre-compact-green`。
- 缓存 1 条记录，跨多次重启及热重载文件摘要不变，无重复头像上传；01:13:03 实际富卡片终态更新成功。
- 定向配置、头像、模板、CardKit 更新测试及 Race 检测通过。此前全量拆分回归中 Telegram 的断线发送测试触及网络超时，其余包通过；真实 Stop 视觉验收尚未确认。
- 生产配置、二进制及本地 backups/ 不纳入提交。
